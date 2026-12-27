package windowcapture

import (
	"bytes"
	"encoding/binary"
	"image"
	"math"
	"testing"
)

func TestMappedLength(t *testing.T) {
	for _, tt := range []struct {
		name   string
		size   image.Point
		pitch  int
		format uint32
		want   int
	}{
		{"padded BGRA8", image.Pt(2, 2), 12, dxgiBGRA8, 20},
		{"padded scRGB", image.Pt(2, 2), 24, dxgiRGBA16F, 40},
		{"single row", image.Pt(1, 1), math.MaxInt, dxgiBGRA8, 4},
		{"packed limit", image.Pt(maxFrameBytes/4, 1), maxFrameBytes, dxgiBGRA8, maxFrameBytes},
		{"mapped limit", image.Pt(1, 2), maxMappedBytes - 8, dxgiRGBA16F, maxMappedBytes},
		{"zero width", image.Pt(0, 1), 4, dxgiBGRA8, 0},
		{"negative height", image.Pt(1, -1), 4, dxgiBGRA8, 0},
		{"short pitch", image.Pt(1, 1), 7, dxgiRGBA16F, 0},
		{"negative pitch", image.Pt(1, 1), -1, dxgiBGRA8, 0},
		{"unsupported format", image.Pt(1, 1), 4, 1, 0},
		{"packed oversize", image.Pt(maxFrameBytes/4+1, 1), math.MaxInt, dxgiBGRA8, 0},
		{"huge dimensions", image.Pt(math.MaxInt, math.MaxInt), math.MaxInt, dxgiRGBA16F, 0},
		{"mapped oversize", image.Pt(1, 2), maxMappedBytes - 7, dxgiRGBA16F, 0},
		{"huge pitch", image.Pt(1, 3), math.MaxInt, dxgiBGRA8, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := mappedLength(tt.size, tt.pitch, tt.format)
			if tt.want == 0 {
				if err == nil {
					t.Fatalf("mappedLength accepted invalid layout, returned %d", got)
				}
			} else if err != nil || got != tt.want {
				t.Fatalf("mappedLength = %d, %v, want %d", got, err, tt.want)
			}
		})
	}
}

func TestDecodeMappedBGRA8(t *testing.T) {
	size := image.Pt(2, 2)
	src := []byte{30, 20, 10, 0, 232, 175, 55, 17, 99, 99, 99, 99, 4, 5, 6, 7, 0, 1, 255, 0}
	want := []byte{10, 20, 30, 255, 55, 175, 232, 255, 6, 5, 4, 255, 255, 1, 0, 255}
	if _, err := decodeMapped(src[:len(src)-1], size, 12, dxgiBGRA8, nil); err == nil {
		t.Fatal("decodeMapped accepted a truncated BGRA8 row")
	}
	got, err := decodeMapped(src, size, 12, dxgiBGRA8, nil)
	if err != nil {
		t.Fatal(err)
	}
	clear(src)
	if got.Rect != (image.Rectangle{Max: size}) || got.Stride != size.X*4 || !bytes.Equal(got.Pix, want) {
		t.Fatalf("decodeMapped got bounds %v, stride %d, pixels %v, want packed RGBA %v", got.Rect, got.Stride, got.Pix, want)
	}
}

func TestDecodeMappedScRGB(t *testing.T) {
	size := image.Pt(3, 2)
	const pitch = 32
	transfer := newScRGBTransfer(1)
	src := make([]byte, pitch+size.X*8)
	for i, channels := range [][4]uint16{
		{0x3c00, 0x3800, 0x3400, 0},      // 1, 1/2, 1/4
		{0x1400, 0x2c00, 0x0001, 0x3c00}, // 1/1024, 1/16, subnormal
		{0x7c00, 0x7e00, 0xbc00, 0},      // Inf, NaN, -1
		{0x4900, 0x4500, 0x4100, 0},      // 10, 5, 2.5
		{0xfc00, 0x4000, 0x3c00, 0x7e00}, // -Inf, 2, 1
		{0x8000, 0x3800, 0x3800, 0x3c00}, // -0, 1/2, 1/2
	} {
		offset := (i/size.X)*pitch + (i%size.X)*8
		for c, bits := range channels {
			binary.LittleEndian.PutUint16(src[offset+c*2:], bits)
		}
	}
	if _, err := decodeMapped(src[:len(src)-1], size, pitch, dxgiRGBA16F, transfer); err == nil {
		t.Fatal("decodeMapped accepted a truncated scRGB row")
	}
	got, err := decodeMapped(src, size, pitch, dxgiRGBA16F, transfer)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{
		255, 188, 137, 255, 3, 71, 0, 255, 0, 0, 0, 255,
		255, 188, 137, 255, 0, 255, 188, 255, 0, 188, 188, 255,
	}
	if !bytes.Equal(got.Pix, want) {
		t.Fatalf("decodeMapped got pixels %v, want %v", got.Pix, want)
	}
}

func TestHDRDesktopSDRWhite(t *testing.T) {
	// (1.25, .625, .3125) falls below 200-nit white but above 80-nit
	// white. The 10:5:2.5 highlight is above both and keeps its ratios.
	src := []byte{0, 0x3d, 0, 0x39, 0, 0x35, 0, 0, 0, 0x49, 0, 0x45, 0, 0x41, 0, 0}
	for _, tc := range []struct {
		white float64
		want  []byte
	}{
		{1, []byte{255, 188, 137, 255, 255, 188, 137, 255}},
		{2.5, []byte{188, 137, 99, 255, 255, 188, 137, 255}},
	} {
		img, err := decodeMapped(src, image.Pt(2, 1), 16, dxgiRGBA16F, newScRGBTransfer(tc.white))
		if err != nil || !bytes.Equal(img.Pix, tc.want) {
			t.Fatalf("incorrect SDR white %v or peak mapping: %v, %v", tc.white, img, err)
		}
	}
}

func TestSRGBTransfer(t *testing.T) {
	for i := range 1 << 16 {
		linear := float64(i) / ((1 << 16) - 1)
		want := 12.92 * linear
		if linear > 0.0031308 {
			want = 1.055*math.Pow(linear, 1.0/2.4) - 0.055
		}
		if got := encodeSRGB(linear); got != byte(math.Round(want*255)) {
			t.Fatalf("encodeSRGB(%g) = %d, want %.0f", linear, got, math.Round(want*255))
		}
	}
}

func BenchmarkDecodeMapped1080p(b *testing.B) {
	size := image.Pt(1920, 1080)
	for _, tt := range []struct {
		name   string
		format uint32
		pixel  []byte
	}{
		{"BGRA8", dxgiBGRA8, []byte{55, 175, 232, 0}},
		{"scRGB-SDR", dxgiRGBA16F, []byte{0, 0x34, 0, 0x38, 0, 0x3c, 0, 0}},
		{"scRGB-HDR", dxgiRGBA16F, []byte{0, 0x41, 0, 0x45, 0, 0x49, 0, 0}},
	} {
		b.Run(tt.name, func(b *testing.B) {
			src := bytes.Repeat(tt.pixel, size.X*size.Y)
			pitch := size.X * len(tt.pixel)
			b.SetBytes(int64(len(src)))
			transfer := newScRGBTransfer(1)
			b.ReportAllocs()
			for b.Loop() {
				if _, err := decodeMapped(src, size, pitch, tt.format, transfer); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
