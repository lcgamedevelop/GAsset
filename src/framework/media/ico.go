package media

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"sort"
)

const icoSideLimit = 256
const icoFrameLimit = 256

var icoSignature = []byte{0, 0, 1, 0}
var pngSignature = []byte("\x89PNG\r\n\x1a\n")
var errInvalidICO = errors.New("invalid or unsupported ICO image")

type icoFrame struct {
	width, height int
	offset, size  uint64
}

func icoDirectory(reader io.Reader) ([]icoFrame, error) {
	var header [6]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil || !bytes.HasPrefix(header[:], icoSignature) {
		return nil, errInvalidICO
	}
	count := int(binary.LittleEndian.Uint16(header[4:]))
	if count == 0 || count > icoFrameLimit {
		return nil, errInvalidICO
	}
	directoryEnd := uint64(len(header) + count*16)
	frames := make([]icoFrame, 0, count)
	var entry [16]byte
	for range count {
		if _, err := io.ReadFull(reader, entry[:]); err != nil {
			return nil, errInvalidICO
		}
		offset := uint64(binary.LittleEndian.Uint32(entry[12:]))
		size := uint64(binary.LittleEndian.Uint32(entry[8:]))
		if entry[3] != 0 || offset < directoryEnd || size < 12 {
			continue
		}
		frames = append(frames, icoFrame{icoDimension(entry[0]), icoDimension(entry[1]), offset, size})
	}
	if len(frames) == 0 {
		return nil, errInvalidICO
	}
	return frames, nil
}

func icoDimension(value byte) int {
	if value == 0 {
		return icoSideLimit
	}
	return int(value)
}

func icoConfig(reader io.Reader) (image.Config, error) {
	frames, err := icoDirectory(reader)
	if err != nil {
		return image.Config{}, err
	}
	largest := frames[0]
	for _, frame := range frames[1:] {
		if max(frame.width, frame.height) > max(largest.width, largest.height) {
			largest = frame
		}
	}
	return image.Config{ColorModel: color.NRGBAModel, Width: largest.width, Height: largest.height}, nil
}

func decodeICO(data []byte, target int, maxPixels int64) (image.Image, error) {
	frames, err := icoDirectory(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	distance := func(frame icoFrame) int {
		return max(frame.width-target, target-frame.width)
	}
	sort.SliceStable(frames, func(i, j int) bool { return distance(frames[i]) < distance(frames[j]) })
	var attempts int
	var remaining uint64 = uint64(len(data)) * 2
	seen := make(map[icoFrame]struct{})
	for _, frame := range frames {
		if frame.offset+frame.size > uint64(len(data)) || int64(frame.width*frame.height) > maxPixels ||
			frame.size > remaining || attempts >= 16 {
			continue
		}
		if _, repeated := seen[frame]; repeated {
			continue
		}
		seen[frame] = struct{}{}
		payload := data[frame.offset : frame.offset+frame.size]
		if !bytes.HasPrefix(payload, pngSignature) {
			if decoded, ok := decodeICOBitmap(payload, frame); ok {
				return decoded, nil
			}
			continue
		}
		// A PNG header contains the dimensions before any compressed data.
		if len(payload) < 33 || binary.BigEndian.Uint32(payload[8:12]) != 13 ||
			string(payload[12:16]) != "IHDR" ||
			binary.BigEndian.Uint32(payload[16:20]) != uint32(frame.width) ||
			binary.BigEndian.Uint32(payload[20:24]) != uint32(frame.height) {
			continue
		}
		attempts++
		remaining -= frame.size
		if decoded, err := png.Decode(bytes.NewReader(payload)); err == nil {
			return decoded, nil
		}
	}
	return nil, errInvalidICO
}

type icoBitmap struct {
	depth, stride int
	palette       []byte
	paletteStride int
}

func decodeICOBitmap(data []byte, frame icoFrame) (*image.NRGBA, bool) {
	headerSize := int64(binary.LittleEndian.Uint32(data))
	if headerSize > int64(len(data)) {
		return nil, false
	}
	var depth, paletteStride int
	var colorCount uint32
	var width, height int64
	var topDown bool
	switch {
	case headerSize == 12:
		width = int64(binary.LittleEndian.Uint16(data[4:]))
		height = int64(binary.LittleEndian.Uint16(data[6:]))
		if binary.LittleEndian.Uint16(data[8:]) != 1 {
			return nil, false
		}
		depth, paletteStride = int(binary.LittleEndian.Uint16(data[10:])), 3
	case headerSize >= 40:
		width = int64(int32(binary.LittleEndian.Uint32(data[4:])))
		height = int64(int32(binary.LittleEndian.Uint32(data[8:])))
		if binary.LittleEndian.Uint16(data[12:]) != 1 || binary.LittleEndian.Uint32(data[16:]) != 0 {
			return nil, false
		}
		if height < 0 {
			height, topDown = -height, true
		}
		depth, paletteStride = int(binary.LittleEndian.Uint16(data[14:])), 4
		colorCount = binary.LittleEndian.Uint32(data[32:])
	default:
		return nil, false
	}
	if width != int64(frame.width) || height != int64(frame.height)*2 {
		return nil, false
	}
	switch depth {
	case 1, 4, 8:
		if colorCount == 0 {
			colorCount = 1 << depth
		}
		if colorCount > 1<<depth {
			return nil, false
		}
	case 16, 24, 32:
	default:
		return nil, false
	}
	pixelOffset := headerSize + int64(colorCount)*int64(paletteStride)
	stride := ((frame.width*depth + 31) / 32) * 4
	pixelEnd := pixelOffset + int64(stride*frame.height)
	maskStride := ((frame.width + 31) / 32) * 4
	if pixelEnd > int64(len(data)) {
		return nil, false
	}
	maskSize := int64(maskStride * frame.height)
	mask := data[pixelEnd:]
	// Modern 32-bit layers may omit the mask when they carry their own alpha.
	if len(mask) > 0 && int64(len(mask)) < maskSize {
		return nil, false
	}
	pixels := data[pixelOffset:pixelEnd]
	alpha := false
	if depth == 32 {
		for i := 3; i < len(pixels); i += 4 {
			if pixels[i] != 0 {
				alpha = true
				break
			}
		}
	}
	if len(mask) == 0 && depth != 32 {
		return nil, false
	}
	bitmap := icoBitmap{depth, stride, data[headerSize:pixelOffset], paletteStride}
	image := image.NewNRGBA(image.Rect(0, 0, frame.width, frame.height))
	for y := range frame.height {
		sourceRow := frame.height - y - 1
		if topDown {
			sourceRow = y
		}
		row := pixels[sourceRow*bitmap.stride:]
		for x := range frame.width {
			pixel, ok := bitmap.colorAt(row, x)
			if !ok {
				return nil, false
			}
			if !alpha {
				pixel.A = 255
				if len(mask) != 0 && mask[sourceRow*maskStride+x/8]&(0x80>>(x%8)) != 0 {
					pixel.A = 0
				}
			}
			image.SetNRGBA(x, y, pixel)
		}
	}
	return image, true
}

func (bitmap icoBitmap) colorAt(row []byte, x int) (color.NRGBA, bool) {
	var index int
	switch bitmap.depth {
	case 1:
		index = int(row[x/8] >> (7 - x%8) & 1)
	case 4:
		index = int(row[x/2] >> (4 * (1 - x%2)) & 15)
	case 8:
		index = int(row[x])
	case 16:
		word := binary.LittleEndian.Uint16(row[x*2:])
		expand := func(value uint16) byte { return byte((value << 3) | (value >> 2)) }
		return color.NRGBA{R: expand((word >> 10) & 31), G: expand((word >> 5) & 31), B: expand(word & 31), A: 255}, true
	case 24, 32:
		start := x * (bitmap.depth / 8)
		pixel := color.NRGBA{R: row[start+2], G: row[start+1], B: row[start], A: 255}
		if bitmap.depth == 32 {
			pixel.A = row[start+3]
		}
		return pixel, true
	}
	start := index * bitmap.paletteStride
	if start+3 > len(bitmap.palette) {
		return color.NRGBA{}, false
	}
	return color.NRGBA{R: bitmap.palette[start+2], G: bitmap.palette[start+1], B: bitmap.palette[start], A: 255}, true
}
