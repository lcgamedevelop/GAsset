package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"testing"
)

type testICOFrame struct {
	width, height int
	payload       []byte
}

func testICO(frames ...testICOFrame) []byte {
	out := make([]byte, 6+16*len(frames))
	copy(out, icoSignature)
	binary.LittleEndian.PutUint16(out[4:], uint16(len(frames)))
	for i, frame := range frames {
		entry := out[6+i*16:]
		entry[0], entry[1] = byte(frame.width), byte(frame.height)
		binary.LittleEndian.PutUint32(entry[8:], uint32(len(frame.payload)))
		binary.LittleEndian.PutUint32(entry[12:], uint32(len(out)))
		out = append(out, frame.payload...)
	}
	return out
}

func testICOPNG(t *testing.T, width int, pixel color.NRGBA) []byte {
	t.Helper()
	picture := image.NewNRGBA(image.Rect(0, 0, width, width))
	picture.SetNRGBA(0, 0, pixel)
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestICOSelectsClosestValidFrameWithinBudget(t *testing.T) {
	small := testICOFrame{4, 4, testICOPNG(t, 4, color.NRGBA{R: 255, A: 255})}
	large := testICOFrame{256, 256, testICOPNG(t, 256, color.NRGBA{B: 240, A: 128})}
	oversized := testICOFrame{64, 64, large.payload}
	body := testICO(small, large, oversized)
	config, format, err := Dimensions(bytes.NewReader(body))
	if err != nil || format != "ico" || config.Width != 256 {
		t.Fatalf("ICO metadata: %s %+v %v", format, config, err)
	}
	for _, tt := range []struct {
		bounds int
		budget int64
		width  int
		pixel  color.NRGBA
	}{
		{256, 65536, 256, color.NRGBA{B: 240, A: 128}},
		{64, 65536, 4, color.NRGBA{R: 255, A: 255}},
		{256, 64, 4, color.NRGBA{R: 255, A: 255}},
	} {
		got, err := ThumbnailWithin(body, tt.bounds, tt.budget)
		if err != nil {
			t.Fatal(err)
		}
		out, err := png.Decode(bytes.NewReader(got))
		if err != nil {
			t.Fatal(err)
		}
		if pixel := color.NRGBAModel.Convert(out.At(0, 0)); out.Bounds().Dx() != tt.width || pixel != tt.pixel {
			t.Fatalf("image %v pixel %#v, want %d %#v", out.Bounds(), pixel, tt.width, tt.pixel)
		}
	}
	if _, err := ThumbnailWithin(body, 256, 4); err == nil {
		t.Fatal("a frame larger than the decode budget was accepted")
	}
}

func TestICODIBColorsAndTransparency(t *testing.T) {
	for _, kind := range []string{"alpha32", "mask32", "mask24", "mask8", "mask4", "mask1", "mask16"} {
		t.Run(kind, func(t *testing.T) {
			depth := map[string]int{"alpha32": 32, "mask32": 32, "mask24": 24, "mask8": 8, "mask4": 4, "mask1": 1, "mask16": 16}[kind]
			palette := []byte{}
			if depth <= 8 {
				palette = make([]byte, 8)
				palette[4], palette[5], palette[6] = 218, 40, 170
			}
			stride := (2*depth + 31) / 32 * 4
			frame := make([]byte, 40+len(palette)+2*stride+8)
			binary.LittleEndian.PutUint32(frame, 40)
			binary.LittleEndian.PutUint32(frame[4:], 2)
			binary.LittleEndian.PutUint32(frame[8:], 4)
			binary.LittleEndian.PutUint16(frame[12:], 1)
			binary.LittleEndian.PutUint16(frame[14:], uint16(depth))
			if len(palette) > 0 {
				binary.LittleEndian.PutUint32(frame[32:], 2)
				copy(frame[40:], palette)
			}
			row := frame[40+len(palette)+stride:]
			want := color.NRGBA{R: 170, G: 40, B: 218, A: 255}
			switch depth {
			case 1:
				row[0] = 0b11000000
			case 4:
				row[0] = 0x11
			case 8:
				row[0], row[1] = 1, 1
			case 16:
				want = color.NRGBA{R: 255, G: 0, B: 255, A: 255}
				binary.LittleEndian.PutUint16(row, 0x7c1f)
				binary.LittleEndian.PutUint16(row[2:], 0x7c1f)
			case 24:
				copy(row, []byte{218, 40, 170, 218, 40, 170})
			case 32:
				copy(row, []byte{218, 40, 170, 0, 218, 40, 170, 0})
				if kind == "alpha32" {
					row[3] = 192
					want.A = 192
				}
			}
			frame[len(frame)-4] = 0x40
			body := testICO(testICOFrame{2, 2, frame})
			data, err := Thumbnail(body, 128)
			if err != nil {
				t.Fatal(err)
			}
			got, err := png.Decode(bytes.NewReader(data))
			if err != nil {
				t.Fatal(err)
			}
			if pixel := color.NRGBAModel.Convert(got.At(0, 0)); pixel != want {
				t.Fatalf("DIB color %#v want %#v", pixel, want)
			}
			if _, _, _, alpha := got.At(1, 0).RGBA(); alpha != 0 {
				t.Fatalf("DIB transparency %d", alpha)
			}
			if _, err := Thumbnail(body[:len(body)-1], 128); err == nil {
				t.Fatal("accepted a truncated frame")
			}
		})
	}
}
