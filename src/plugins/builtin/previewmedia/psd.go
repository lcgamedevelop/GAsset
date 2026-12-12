package previewmedia

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"io"
	"os"

	"github.com/lcgamedevelop/GAsset/src/framework/media"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

var errPSD = errors.New("PSD has no usable composite or supported flat RGB layers")

func photoshop(ctx context.Context, request sdk.ThumbnailRequest) ([]byte, error) {
	data, err := os.ReadFile(request.Input)
	if err != nil {
		return nil, err
	}
	if len(data) < 26 || string(data[:4]) != "8BPS" || word(data[4:]) != 1 {
		return nil, errors.New("invalid Photoshop document")
	}
	width, height := int(dword(data[18:])), int(dword(data[14:]))
	if !withinPixels(int64(width), int64(height), request.MaxPixels) {
		return nil, errors.New("PSD exceeds the configured decode pixel limit")
	}
	if pixels, err := decodeMedia(ctx, request); err == nil {
		return pixels, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if word(data[22:]) != 8 || word(data[24:]) != 3 {
		return nil, errPSD
	}
	content := section(data[26:])
	resources := section(content.rest)
	mask := section(resources.rest)
	records := section(mask.body).body
	if len(records) < 2 {
		return nil, errPSD
	}
	count := int(int16(word(records)))
	if count < 0 {
		count = -count
	}
	records = records[2:]
	if count < 1 || count > 512 {
		return nil, errPSD
	}
	layers := make([]psdLayer, count)
	for i := range layers {
		if len(records) < 18 {
			return nil, errPSD
		}
		rect := image.Rectangle{Min: image.Pt(position(records[4:]), position(records)),
			Max: image.Pt(position(records[12:]), position(records[8:]))}
		channels := int(word(records[16:]))
		fields := 18 + 6*channels
		if channels > 8 || len(records) < fields+16 {
			return nil, errPSD
		}
		layer := &layers[i]
		layer.rect, layer.opacity, layer.visible = rect, records[fields+8], records[fields+10]&2 == 0
		if layer.visible && (records[fields+9] != 0 || string(records[fields:fields+8]) != "8BIMnorm") {
			return nil, errPSD
		}
		layer.channels = records[18:fields]
		extra := section(records[fields+12:])
		if !extra.ok || len(section(extra.body).body) != 0 {
			return nil, errPSD
		}
		records = extra.rest
	}
	var work int64
	for i := range layers {
		layer := &layers[i]
		for offset := 0; offset < len(layer.channels); offset += 6 {
			id := int(int16(word(layer.channels[offset:])))
			size := int(dword(layer.channels[offset+2:]))
			if size < 2 || size > len(records) {
				return nil, errPSD
			}
			if layer.visible && !layer.rect.Empty() && id >= -1 && id < 3 {
				w, h := int64(layer.rect.Dx()), int64(layer.rect.Dy())
				if !withinPixels(w, h, request.MaxPixels) {
					return nil, errPSD
				}
				work += w * h
				if work > 4*request.MaxPixels {
					return nil, errors.New("PSD layer decode budget exceeded")
				}
				layer.planes[id+1] = records[:size]
			}
			records = records[size:]
		}
	}
	result := image.NewNRGBA(image.Rect(0, 0, width, height))
	var visible int
	for i := len(layers) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		layer := layers[i]
		if !layer.visible || layer.rect.Empty() {
			continue
		}
		if err := layer.paint(result); err != nil {
			return nil, err
		}
		visible++
	}
	if visible == 0 {
		return nil, errPSD
	}
	return media.EncodeThumbnail(result, request.Bounds)
}

type psdLayer struct {
	rect     image.Rectangle
	opacity  uint8
	visible  bool
	channels []byte
	planes   [4][]byte
}

func (layer psdLayer) paint(result *image.NRGBA) error {
	w, h := layer.rect.Dx(), layer.rect.Dy()
	channels := [4][]byte{}
	for i, plane := range layer.planes {
		if i == 0 && plane == nil {
			continue
		}
		channel, err := unpackPlane(plane, w, h)
		if err != nil {
			return err
		}
		channels[i] = channel
	}
	pixels := image.NewNRGBA(layer.rect)
	for i := 0; i < w*h; i++ {
		alpha := uint8(255)
		if channels[0] != nil {
			alpha = channels[0][i]
		}
		pixels.Pix[i*4], pixels.Pix[i*4+1], pixels.Pix[i*4+2], pixels.Pix[i*4+3] =
			channels[1][i], channels[2][i], channels[3][i], alpha
	}
	draw.DrawMask(result, layer.rect, pixels, layer.rect.Min, image.NewUniform(color.Alpha{A: layer.opacity}), image.Point{}, draw.Over)
	return nil
}

func unpackPlane(plane []byte, width, height int) ([]byte, error) {
	if len(plane) < 2 {
		return nil, errPSD
	}
	method := word(plane)
	data := plane[2:]
	size := width * height
	switch method {
	case 0:
		if len(data) != size {
			return nil, errPSD
		}
		return data, nil
	case 1:
		if len(data) < 2*height {
			return nil, errPSD
		}
		lengths, packed := data[:2*height], data[2*height:]
		pixels := make([]byte, size)
		for row := range height {
			length := int(word(lengths[row*2:]))
			if length > len(packed) || !unpackRow(pixels[row*width:(row+1)*width], packed[:length]) {
				return nil, errPSD
			}
			packed = packed[length:]
		}
		return pixels, nil
	case 2, 3:
		reader, err := zlib.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		pixels, err := io.ReadAll(io.LimitReader(reader, int64(size)+1))
		if err != nil || len(pixels) != size {
			return nil, errPSD
		}
		if method == 3 {
			for row := range height {
				line := pixels[row*width : (row+1)*width]
				for col := 1; col < width; col++ {
					line[col] += line[col-1]
				}
			}
		}
		return pixels, nil
	default:
		return nil, errPSD
	}
}

func unpackRow(output, packed []byte) bool {
	for len(packed) > 0 {
		op := int(int8(packed[0]))
		packed = packed[1:]
		switch {
		case op >= 0:
			n := op + 1
			if n > len(output) || n > len(packed) {
				return false
			}
			copy(output, packed[:n])
			output, packed = output[n:], packed[n:]
		case op != -128:
			n := 1 - op
			if n > len(output) || len(packed) == 0 {
				return false
			}
			for i := range n {
				output[i] = packed[0]
			}
			output, packed = output[n:], packed[1:]
		}
	}
	return len(output) == 0
}

type psdSection struct {
	body, rest []byte
	ok         bool
}

func section(data []byte) psdSection {
	if len(data) < 4 {
		return psdSection{}
	}
	n := int(dword(data))
	if n > len(data)-4 {
		return psdSection{}
	}
	return psdSection{data[4 : 4+n], data[4+n:], true}
}

func word(data []byte) uint16  { return binary.BigEndian.Uint16(data) }
func dword(data []byte) uint32 { return binary.BigEndian.Uint32(data) }
func position(data []byte) int { return int(int32(dword(data))) }
