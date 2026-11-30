package media

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"

	_ "golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const PixelLimit = 64_000_000

func Dimensions(source io.Reader) (image.Config, string, error) {
	reader := bufio.NewReader(source)
	if header, _ := reader.Peek(len(icoSignature)); bytes.Equal(header, icoSignature) {
		config, err := icoConfig(reader)
		return config, "ico", err
	}
	config, format, err := image.DecodeConfig(reader)
	if err == nil && (config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > PixelLimit) {
		err = errors.New("image exceeds the 64 megapixel decode budget")
	}
	return config, format, err
}

func DataURL(data []byte) (string, error) {
	_, format, err := Dimensions(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	if format == "bmp" || format == "tiff" || format == "ico" {
		var decoded image.Image
		if format == "ico" {
			decoded, err = decodeICO(data, icoSideLimit, PixelLimit)
		} else {
			decoded, _, err = image.Decode(bytes.NewReader(data))
		}
		if err != nil {
			return "", err
		}
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, decoded); err != nil {
			return "", err
		}
		data, format = encoded.Bytes(), "png"
	}
	return "data:image/" + format + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

func Thumbnail(data []byte, bounds int) ([]byte, error) {
	return ThumbnailWithin(data, bounds, PixelLimit)
}

func ThumbnailWithin(data []byte, bounds int, maxPixels int64) ([]byte, error) {
	if bytes.HasPrefix(data, icoSignature) {
		if maxPixels <= 0 {
			maxPixels = PixelLimit
		}
		icon, err := decodeICO(data, bounds, maxPixels)
		if err != nil {
			return nil, err
		}
		return encodeThumbnail(icon, bounds)
	}
	config, _, err := Dimensions(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if maxPixels > 0 && int64(config.Width)*int64(config.Height) > maxPixels {
		return nil, errors.New("image exceeds the configured decode limit")
	}
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return encodeThumbnail(source, bounds)
}

func encodeThumbnail(source image.Image, bounds int) ([]byte, error) {
	width, height := source.Bounds().Dx(), source.Bounds().Dy()
	scale := min(1, float64(bounds)/float64(max(width, height)))
	pixels := image.NewNRGBA(image.Rect(0, 0, max(1, int(float64(width)*scale)), max(1, int(float64(height)*scale))))
	draw.BiLinear.Scale(pixels, pixels.Bounds(), source, source.Bounds(), draw.Src, nil)
	var encoded bytes.Buffer
	err := png.Encode(&encoded, pixels)
	return encoded.Bytes(), err
}
