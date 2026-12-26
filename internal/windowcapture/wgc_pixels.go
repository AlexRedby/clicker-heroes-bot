package windowcapture

import (
	"encoding/binary"
	"fmt"
	"image"
	"math"
)

const (
	dxgiBGRA8   = 87 // DXGI_FORMAT_B8G8R8A8_UNORM
	dxgiRGBA16F = 10 // DXGI_FORMAT_R16G16B16A16_FLOAT

	maxMappedBytes = 512 << 20
)

// mappedLength bounds the mapped slice and excludes padding after the final row.
func mappedLength(size image.Point, pitch int, format uint32) (int, error) {
	if size.X <= 0 || size.Y <= 0 || size.X > maxFrameBytes/4/size.Y {
		return 0, fmt.Errorf("invalid capture dimensions %v", size)
	}
	rowBytes := size.X * 4
	switch format {
	case dxgiBGRA8:
	case dxgiRGBA16F:
		rowBytes *= 2
	default:
		return 0, fmt.Errorf("unsupported DXGI format %d", format)
	}
	if pitch < rowBytes || size.Y-1 > (maxMappedBytes-rowBytes)/pitch {
		return 0, fmt.Errorf("invalid mapped RowPitch %d for %v", pitch, size)
	}
	return (size.Y-1)*pitch + rowBytes, nil
}

func decodeMapped(src []byte, size image.Point, pitch int, format uint32, transfer *scRGBTransfer) (*image.RGBA, error) {
	length, err := mappedLength(size, pitch, format)
	if err != nil {
		return nil, err
	}
	if format == dxgiRGBA16F && transfer == nil {
		return nil, fmt.Errorf("missing scRGB transfer table")
	}
	if len(src) < length || len(src) > maxMappedBytes {
		return nil, fmt.Errorf("invalid mapped buffer length %d for %v", len(src), size)
	}
	frame := image.NewRGBA(image.Rectangle{Max: size})
	for y := range size.Y {
		dst := frame.Pix[y*frame.Stride:][:frame.Stride]
		row := src[y*pitch:]
		if format == dxgiBGRA8 {
			decodeBGRARow(dst, row[:frame.Stride])
		} else {
			transfer.decodeRow(dst, row[:frame.Stride*2])
		}
	}
	return frame, nil
}

func decodeBGRARow(dst, src []byte) {
	for i := 0; i < len(dst); i += 4 {
		b := binary.LittleEndian.Uint32(src[i:])
		// Reverse the encoded RGB components and supply opaque alpha.
		rgba := (b>>16)&0xff | b&0xff00 | (b&0xff)<<16 | 0xff000000
		binary.LittleEndian.PutUint32(dst[i:], rgba)
	}
}

const (
	halfInfinity  = 0x7c00
	srgbGridScale = 1 << 12
	hdrChannel    = 1 << 8
)

var srgbCutoffs = func() [256]float64 {
	var cutoffs [256]float64
	for i := range len(cutoffs) - 1 {
		srgb := (float64(i) + 0.5) / 255
		if srgb <= 0.04045 {
			cutoffs[i] = srgb / 12.92
		} else {
			cutoffs[i] = math.Pow((srgb+0.055)/1.055, 2.4)
		}
	}
	cutoffs[255] = 2 // Sentinel above the normalized range.
	return cutoffs
}()

var srgbGrid = func() [srgbGridScale + 1]byte {
	var grid [srgbGridScale + 1]byte
	var level byte
	for i := range grid {
		if float64(i)/srgbGridScale >= srgbCutoffs[level] {
			level++
		}
		grid[i] = level
	}
	return grid
}()

// A monitor's SDR white in scRGB units can exceed 1 on an HDR desktop.
// Precompute the transfer only for FP16 streams and when that level changes.
type scRGBTransfer struct {
	white float64
	half  [1 << 16]uint16
}

func newScRGBTransfer(white float64) *scRGBTransfer {
	r := &scRGBTransfer{white: white}
	// Negative and nonfinite channels use the default value zero.
	for i := range halfInfinity {
		v := positiveHalf(uint16(i))
		if v > white {
			r.half[i] = hdrChannel
		} else {
			r.half[i] = uint16(encodeSRGB(v / white))
		}
	}
	return r
}

func encodeSRGB(linear float64) byte {
	// Each grid cell is narrower than the closest adjacent quantization cutoffs.
	level := srgbGrid[int(linear*srgbGridScale)]
	if linear >= srgbCutoffs[level] {
		level++
	}
	return level
}

// positiveHalf decodes finite, nonnegative binary16 values.
func positiveHalf(bits uint16) float64 {
	if bits < 0x0400 {
		return float64(bits) / (1 << 24)
	}
	return float64(math.Float32frombits(uint32(bits)<<13 + (127-15)<<23))
}

func (t *scRGBTransfer) decodeRow(dst, src []byte) {
	for i := 0; i < len(dst); i += 4 {
		pixel := binary.LittleEndian.Uint64(src[i*2:])
		r, g, b := uint16(pixel), uint16(pixel>>16), uint16(pixel>>32)
		red, green, blue := t.half[r], t.half[g], t.half[b]
		if red|green|blue >= hdrChannel {
			red, green, blue = fitHDR(r, g, b)
		}
		binary.LittleEndian.PutUint32(dst[i:], uint32(red)|uint32(green)<<8|uint32(blue)<<16|0xff000000)
	}
}

func fitHDR(r, g, b uint16) (red, green, blue uint16) {
	if r >= halfInfinity {
		r = 0
	}
	if g >= halfInfinity {
		g = 0
	}
	if b >= halfInfinity {
		b = 0
	}
	// Fit HDR peaks into SDR while preserving linear RGB ratios.
	scale := 1 / positiveHalf(max(r, g, b))
	return uint16(encodeSRGB(positiveHalf(r) * scale)),
		uint16(encodeSRGB(positiveHalf(g) * scale)),
		uint16(encodeSRGB(positiveHalf(b) * scale))
}
