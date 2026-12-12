package previewmedia

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/media"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type hdrImage struct {
	width, height int
	half, alpha   bool
}

var errHDR = errors.New("unsupported or corrupt HDR image")

func hdrPreview(ctx context.Context, request sdk.ThumbnailRequest) ([]byte, error) {
	source, err := os.Open(request.Input)
	if err != nil {
		return nil, err
	}
	header, err := hdrHeader(io.LimitReader(source, 1<<20), request.Format)
	_ = source.Close()
	if err != nil {
		return nil, err
	}
	if header.width > 32768 || header.height > 32768 ||
		!withinPixels(int64(header.width), int64(header.height), request.MaxPixels) {
		return nil, errors.New("HDR image exceeds the configured decode limit")
	}
	executable, err := decoder()
	if err != nil {
		return nil, err
	}
	// Keep FFmpeg's native float depth. Converting or scaling through an
	// integer intermediate clips scene-linear highlights above 1.0.
	format := "gbrp"
	if header.alpha {
		format = "gbrap"
	}
	if header.half {
		format += "f16le"
	} else {
		format += "f32le"
	}
	args := decoderInput(request, formats[request.Format])
	args = append(args, "-map", "0:v:0", "-frames:v", "1", "-threads", "1",
		"-c:v", "rawvideo", "-pix_fmt", format, "-f", "rawvideo", "pipe:1")
	command := exec.CommandContext(ctx, executable, args...)
	configureProcess(command)
	command.Dir = filepath.Dir(request.Input)
	command.WaitDelay = 2 * time.Second
	stream, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	command.Stderr = io.Discard
	if err := command.Start(); err != nil {
		return nil, err
	}
	pixels, scanErr := thumbnailHDR(stream, header, request.Bounds)
	_ = stream.Close()
	waitErr := command.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if scanErr != nil || waitErr != nil {
		return nil, errHDR
	}
	return media.EncodeThumbnail(pixels, request.Bounds)
}

func hdrHeader(source io.Reader, format string) (hdrImage, error) {
	reader := bufio.NewReader(source)
	if format == "hdr" {
		first, err := reader.ReadString('\n')
		if err != nil || (strings.TrimSpace(first) != "#?RADIANCE" && strings.TrimSpace(first) != "#?RGBE") {
			return hdrImage{}, errHDR
		}
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return hdrImage{}, errHDR
			}
			if strings.TrimSpace(line) == "" {
				break
			}
		}
		line, err := reader.ReadString('\n')
		fields := strings.Fields(line)
		if err != nil || len(fields) != 4 || (fields[0] != "-Y" && fields[0] != "+Y") ||
			(fields[2] != "+X" && fields[2] != "-X") {
			return hdrImage{}, errHDR
		}
		h, _ := strconv.Atoi(fields[1])
		w, _ := strconv.Atoi(fields[3])
		return hdrImage{width: w, height: h}, nil
	}
	var prefix [8]byte
	if _, err := io.ReadFull(reader, prefix[:]); err != nil || binary.LittleEndian.Uint32(prefix[:]) != 20000630 {
		return hdrImage{}, errHDR
	}
	// Multipart, deep samples and tiled images have different output roles.
	if prefix[5]&0x1a != 0 {
		return hdrImage{}, errors.New("unsupported EXR preview; expected a flat scanline image")
	}
	var dimensions hdrImage
	var rgb uint8
	for {
		name, err := reader.ReadString(0)
		if err != nil {
			return hdrImage{}, errHDR
		}
		if name == "\x00" {
			break
		}
		_, err = reader.ReadString(0)
		var size uint32
		if err != nil || binary.Read(reader, binary.LittleEndian, &size) != nil || size > 1<<20 {
			return hdrImage{}, errHDR
		}
		field := make([]byte, int(size))
		if _, err := io.ReadFull(reader, field); err != nil {
			return hdrImage{}, errHDR
		}
		switch name {
		case "displayWindow\x00":
			if len(field) != 16 {
				return hdrImage{}, errHDR
			}
			x0, y0 := int(int32(le32(field))), int(int32(le32(field[4:])))
			x1, y1 := int(int32(le32(field[8:]))), int(int32(le32(field[12:])))
			dimensions.width, dimensions.height = x1-x0+1, y1-y0+1
		case "channels\x00":
			dimensions.half = true
			for len(field) > 1 {
				i := bytes.IndexByte(field, 0)
				if i < 1 || len(field) < i+17 {
					return hdrImage{}, errHDR
				}
				channel, metadata := string(field[:i]), field[i+1:i+17]
				field = field[i+17:]
				switch channel {
				case "R":
					rgb |= 1
				case "G":
					rgb |= 2
				case "B":
					rgb |= 4
				case "A":
					dimensions.alpha = true
				default:
					continue
				}
				pixelType := le32(metadata)
				if pixelType != 1 && pixelType != 2 {
					return hdrImage{}, errHDR
				}
				dimensions.half = dimensions.half && pixelType == 1
			}
		}
	}
	if rgb != 7 {
		return hdrImage{}, errors.New("unsupported EXR preview; expected RGB or RGBA channels")
	}
	return dimensions, nil
}

func le32(data []byte) uint32 { return binary.LittleEndian.Uint32(data) }

func thumbnailHDR(reader io.Reader, source hdrImage, bound int) (*image.NRGBA, error) {
	w, h := source.width, source.height
	ratio := min(1, float64(bound)/float64(max(w, h)))
	width, height := max(1, int(float64(w)*ratio)), max(1, int(float64(h)*ratio))
	channels := 3
	if source.alpha {
		channels = 4
	}
	size := 4
	if source.half {
		size = 2
	}
	sums := make([][4]float64, width*height)
	count := make([]int, width*height)
	pending := make([]byte, w*size)
	// Native planar order is G, B, R, A. Sum into the output pixel's
	// footprint while reading so a large float frame stays out of Go memory.
	for plane := range channels {
		channel := (plane + 1) % 3
		if plane == 3 {
			channel = 3
		}
		for y := range h {
			if _, err := io.ReadFull(reader, pending); err != nil {
				return nil, err
			}
			target := y * height / h * width
			for x := range w {
				position := target + x*width/w
				offset := x * size
				var value float64
				if source.half {
					value = halfFloat(binary.LittleEndian.Uint16(pending[offset:]))
				} else {
					value = float64(math.Float32frombits(le32(pending[offset:])))
				}
				if math.IsNaN(value) || math.IsInf(value, 0) {
					value = 0
				}
				sums[position][channel] += max(0, value)
				if plane == 0 {
					count[position]++
				}
			}
		}
	}
	var extra [1]byte
	if n, err := reader.Read(extra[:]); n != 0 || err != io.EOF {
		return nil, errHDR
	}
	out := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i, rgba := range sums {
		n := float64(count[i])
		peak := max(rgba[0], rgba[1], rgba[2]) / n
		for c := range 3 {
			mapped := rgba[c] / n / (1 + peak)
			out.Pix[i*4+c] = uint8(math.Round(255 * math.Pow(mapped, 1.0/2.2)))
		}
		alpha := uint8(255)
		if source.alpha {
			alpha = uint8(math.Round(255 * min(1, rgba[3]/n)))
		}
		out.Pix[i*4+3] = alpha
	}
	return out, nil
}

func halfFloat(value uint16) float64 {
	if value&0x8000 != 0 {
		return 0
	}
	exp, frac := (value>>10)&31, value&0x3ff
	switch exp {
	case 0:
		return math.Ldexp(float64(frac), -24)
	case 31:
		return 0
	default:
		return math.Ldexp(float64(frac+1024), int(exp)-25)
	}
}
