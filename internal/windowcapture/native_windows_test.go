//go:build windows && (amd64 || arm64)

package windowcapture

import (
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWindowsCaptureABI(t *testing.T) {
	if unsafe.Sizeof(textureDesc{}) != 44 || unsafe.Sizeof(textureBox{}) != 24 || unsafe.Sizeof(mappedResource{}) != 16 ||
		unsafe.Sizeof(outputDesc{}) != 152 || unsafe.Offsetof(outputDesc{}.monitor) != 88 || unsafe.Offsetof(outputDesc{}.space) != 100 ||
		unsafe.Sizeof(sizeInt32{}) != 8 || (sizeInt32{640, 480}).packed() != 0x1e000000280 {
		t.Fatal("D3D11, DXGI or WinRT data layout mismatch")
	}
	if checkHR("S_FALSE", 1) != nil || checkHR("E_FAIL", 0x80004005) == nil {
		t.Fatal("wrong signed HRESULT check")
	}
	// The WinRT factories can be queried without reading the desktop.
	if err := enterWinRT(); err != nil {
		t.Fatal(err)
	}
	defer leaveWinRT()
	for name, id := range map[string]*windows.GUID{
		"GraphicsCaptureItem":        &iidItemInterop,
		"Direct3D11CaptureFramePool": &iidPoolStatics2,
		"GraphicsCaptureSession":     &iidSessionStatics,
	} {
		f, err := factory(name, id)
		if err != nil {
			t.Error(err)
			continue
		}
		f.release()
	}
}

func TestWindowsCaptureInvalidTarget(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	rect := image.Rect(0, 0, 320, 240)
	if _, err := OpenDisplay(ctx, 1, rect, rect.Size()); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled display: %v", err)
	}
	if _, err := OpenWindow(t.Context(), 42, 1, rect, rect.Size().Mul(2)); !errors.Is(err, errTargetChanged) {
		t.Fatalf("accepted virtualized client pixels: %v", err)
	}
	if _, err := OpenWindow(t.Context(), 0, 1, rect, rect.Size()); err == nil {
		t.Fatal("accepted an unidentified process")
	}
}

const readbackWidth, readbackHeight = 6, 4

func TestD3D11Readback(t *testing.T) {
	crop := image.Rect(2, 1, 5, 3)
	var src [readbackWidth * readbackHeight * 4]byte
	for y := range readbackHeight {
		for x := range readbackWidth {
			i := (y*readbackWidth + x) * 4
			src[i], src[i+1], src[i+2] = byte(x), byte(y), 157
		}
	}
	img := readTestTexture(t, crop, dxgiBGRA8, src[:])
	for y := range crop.Dy() {
		for x := range crop.Dx() {
			want := color.RGBA{R: 157, G: byte(y + crop.Min.Y), B: byte(x + crop.Min.X), A: 255}
			if got := img.RGBAAt(x, y); got != want {
				t.Fatalf("pixel [%d,%d]=%v, want %v", x, y, got, want)
			}
		}
	}
}

func TestD3D11ReadbackFP16(t *testing.T) {
	crop := image.Rect(2, 1, 4, 3)
	var src [readbackWidth * readbackHeight * 8]byte
	for i, pixel := range [][8]byte{
		{0, 0x3d, 0, 0x39, 0, 0x35}, // 1.25, .625, .3125
		{0, 0x49, 0, 0x45, 0, 0x41}, // 10, 5, 2.5
		{0, 0x39, 0, 0x41, 0, 0x3d}, // .625, 2.5, 1.25
		{0, 0x35, 0, 0x3d, 0, 0x41}, // .3125, 1.25, 2.5
	} {
		x, y := crop.Min.X+i%crop.Dx(), crop.Min.Y+i/crop.Dx()
		copy(src[(y*readbackWidth+x)*8:], pixel[:])
	}
	img := readTestTexture(t, crop, dxgiRGBA16F, src[:])
	for i, want := range []color.RGBA{
		{188, 137, 99, 255}, {255, 188, 137, 255},
		{137, 255, 188, 255}, {99, 188, 255, 255},
	} {
		if got := img.RGBAAt(i%crop.Dx(), i/crop.Dx()); got != want {
			t.Fatalf("FP16 pixel %d = %v, want %v", i, got, want)
		}
	}
}

// Exercise the real D3D11 copy, crop, map and release path without reading
// the desktop or requiring a physical HDR monitor.
func readTestTexture(t *testing.T, crop image.Rectangle, format uint32, src []byte) *image.RGBA {
	t.Helper()
	if err := enterWinRT(); err != nil {
		t.Fatal(err)
	}
	defer leaveWinRT()
	var gpu readback
	defer gpu.close()
	if err := gpu.init(nil, crop, format); err != nil {
		t.Fatal(err)
	}
	if format == dxgiRGBA16F {
		gpu.updateWhite(2.5, true)
	}
	var pin runtime.Pinner
	pin.Pin(&src[0])
	defer pin.Unpin()
	data := mappedResource{data: &src[0], rowPitch: uint32(len(src) / readbackHeight)}
	desc := textureDesc{width: readbackWidth, height: readbackHeight, mips: 1, arraySize: 1, format: format, samples: 1}
	var texture *comObject
	hr, _, _ := syscall.SyscallN(gpu.device.vt[deviceCreateTexture2D], gpu.device.ptr(), uintptr(unsafe.Pointer(&desc)),
		uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&texture)))
	if _, err := objectResult("CreateTexture2D(source)", hr, texture); err != nil {
		t.Fatal(err)
	}
	defer texture.release()
	if err := gpu.copyRegion(texture); err != nil {
		t.Fatal(err)
	}
	img, err := gpu.image()
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != (image.Rectangle{Max: crop.Size()}) {
		t.Fatalf("unexpected crop bounds %v", img.Bounds())
	}
	if err := gpu.deviceStatus(); err != nil {
		t.Fatal(err)
	}
	return img
}

func TestWindowsPrimaryMonitor(t *testing.T) {
	if os.Getenv("CH_WGC_TEST") != "1" || os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" {
		t.Skip("only sample the disposable Windows runner desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	requireWGCDesktop(t, windows.GetCurrentProcessId())
	restore, err := wgcTestPMv2()
	if err != nil {
		t.Fatal(err)
	}
	defer restore()
	if err := NativeAvailable(); errors.Is(err, errCaptureUnsupported) {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}
	g, err := PrimaryDisplay()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream, err := OpenDisplay(ctx, g.Monitor, g.Desktop, g.Desktop.Size())
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	frame, err := stream.Capture(ctx, false)
	if err != nil || frame.Image == nil || frame.Image.Bounds().Size() != g.Desktop.Size() || frame.Taken.IsZero() {
		t.Fatalf("invalid primary display capture: %v", err)
	}
}
