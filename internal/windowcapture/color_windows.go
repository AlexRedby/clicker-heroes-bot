package windowcapture

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	createFactory = windows.NewLazySystemDLL("dxgi.dll").NewProc("CreateDXGIFactory1")
	iidFactory1   = iid("770aae78-f26f-4dba-a829-253c83d1b387")
	iidOutput6    = iid("068346e8-aaec-4b84-add7-137f513f77a1")
)

const (
	enumAdapters1  = 12 // IDXGIFactory1
	isCurrent      = 13
	enumOutputs    = 7  // IDXGIAdapter
	outputGetDesc1 = 27 // IDXGIOutput6
)

// DXGI_OUTPUT_DESC1. Space 0 is DXGI_COLOR_SPACE_RGB_FULL_G22_NONE_P709.
type outputDesc struct {
	name               [32]uint16
	desktop            windows.Rect
	attached, rotation uint32
	monitor            uintptr
	bits, space        uint32
	primaries          [8]float32
	luminance          [3]float32
}

// BGRA8 preserves the exact SDR values used by the recognition templates.
// Use scRGB for HDR and unknown outputs to avoid clipping bright pixels.
func displayAdapter(monitor int) (*comObject, *comObject, uint32) {
	var factory *comObject
	hr, _, _ := createFactory.Call(uintptr(unsafe.Pointer(&iidFactory1)), uintptr(unsafe.Pointer(&factory)))
	if int32(hr) < 0 || factory == nil {
		return nil, nil, dxgiRGBA16F
	}
	for i := uintptr(0); ; i++ {
		var adapter *comObject
		hr, _, _ = syscall.SyscallN(factory.vt[enumAdapters1], factory.ptr(), i, uintptr(unsafe.Pointer(&adapter)))
		if int32(hr) < 0 || adapter == nil {
			return factory, nil, dxgiRGBA16F
		}
		format := adapterFormat(adapter, uintptr(monitor))
		if format != 0 {
			return factory, adapter, format
		}
		adapter.release()
	}
}

func adapterFormat(adapter *comObject, monitor uintptr) uint32 {
	for i := uintptr(0); ; i++ {
		var output *comObject
		hr, _, _ := syscall.SyscallN(adapter.vt[enumOutputs], adapter.ptr(), i, uintptr(unsafe.Pointer(&output)))
		if int32(hr) < 0 || output == nil {
			return 0
		}
		advanced, err := output.query(&iidOutput6)
		output.release()
		if err != nil {
			continue
		}
		var desc outputDesc
		hr, _, _ = syscall.SyscallN(advanced.vt[outputGetDesc1], advanced.ptr(), uintptr(unsafe.Pointer(&desc)))
		advanced.release()
		if int32(hr) >= 0 && desc.monitor == monitor {
			if desc.space == 0 {
				return dxgiBGRA8
			}
			return dxgiRGBA16F
		}
	}
}

// A stale factory invalidates the session even when the monitor kept its
// dimensions. For example, enabling HDR can change the required format.
func (f *comObject) current() bool {
	if f == nil {
		return true // FP16 covers both SDR and HDR without a factory.
	}
	ok, _, _ := syscall.SyscallN(f.vt[isCurrent], f.ptr())
	return int32(ok) != 0
}
