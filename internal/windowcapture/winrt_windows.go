package windowcapture

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Keep the Windows SDK ABI here. All interface pointers refer to native
// objects. Pass Go out-parameters directly to SyscallN or LazyProc.Call so
// the runtime keeps them alive and stable across a stack move.
type comObject struct {
	vt *[64]uintptr
}

func (o *comObject) ptr() uintptr { return uintptr(unsafe.Pointer(o)) }

func iid(s string) windows.GUID {
	g, err := windows.GUIDFromString("{" + s + "}")
	if err != nil {
		panic(err) // All interface IDs are SDK constants.
	}
	return g
}

var (
	combase        = windows.NewLazySystemDLL("combase.dll")
	roInitialize   = combase.NewProc("RoInitialize")
	roUninitialize = combase.NewProc("RoUninitialize")
	createString   = combase.NewProc("WindowsCreateString")
	deleteString   = combase.NewProc("WindowsDeleteString")
	getFactory     = combase.NewProc("RoGetActivationFactory")

	iidClosable       = iid("30d5a829-7fa4-4026-83bb-d75bae4ea99e")
	iidSessionStatics = iid("2224a540-5974-49aa-b232-0882536f4cb5")
	iidItemInterop    = iid("3628e81b-3cac-4c60-b7f4-23ce0e0c3356")
	iidItem           = iid("79c3f95b-31f7-4ec2-a464-632ef5d30760")
	iidPoolStatics2   = iid("589b103f-6bbc-5df5-a991-02e28b3b66d5")
	iidSession2       = iid("2c39ae40-7d2e-5044-804e-8b6799d4cf9e")

	errCaptureUnsupported = errors.New("Windows Graphics Capture is unavailable in this session")
)

// Slots count from zero, including IUnknown (0..2) and, for WinRT,
// IInspectable (3..5). IGraphicsCaptureItemInterop inherits IUnknown.
const (
	queryInterface          = 0
	releaseRef              = 2
	closeObject             = 6
	sessionIsSupported      = 6
	itemForWindow           = 3
	itemForMonitor          = 4
	itemSize                = 7
	createFreeThreaded      = 6
	poolRecreate            = 6
	poolTryGetNextFrame     = 7
	poolCreateSession       = 10
	sessionStart            = 6
	sessionSetCursorCapture = 7
	frameSurface            = 6
	frameSystemRelativeTime = 7
	frameContentSize        = 8
)

func checkHR(op string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("%s failed (HRESULT 0x%08X)", op, uint32(hr))
	}
	return nil
}

func objectResult(op string, hr uintptr, obj *comObject) (*comObject, error) {
	if err := checkHR(op, hr); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, fmt.Errorf("%s returned a null interface", op)
	}
	return obj, nil
}

func (o *comObject) query(id *windows.GUID) (*comObject, error) {
	var result *comObject
	hr, _, _ := syscall.SyscallN(o.vt[queryInterface], o.ptr(), uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&result)))
	return objectResult("QueryInterface", hr, result)
}

func (o *comObject) release() {
	if o != nil {
		syscall.SyscallN(o.vt[releaseRef], o.ptr())
	}
}

// A frame must be returned to its pool even on an early return. Close the
// runtime object before dropping our original interface reference.
func (o *comObject) close() {
	if o == nil {
		return
	}
	if closer, err := o.query(&iidClosable); err == nil {
		syscall.SyscallN(closer.vt[closeObject], closer.ptr())
		closer.release()
	}
	o.release()
}

func factory(name string, id *windows.GUID) (*comObject, error) {
	wide, err := windows.UTF16FromString("Windows.Graphics.Capture." + name)
	if err != nil {
		return nil, err
	}
	var str uintptr
	hr, _, _ := createString.Call(uintptr(unsafe.Pointer(&wide[0])), uintptr(len(wide)-1), uintptr(unsafe.Pointer(&str)))
	if err := checkHR("WindowsCreateString", hr); err != nil {
		return nil, err
	}
	defer deleteString.Call(str)
	var result *comObject
	hr, _, _ = getFactory.Call(str, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(&result)))
	return objectResult("RoGetActivationFactory("+name+")", hr, result)
}

// An initialized MTA is owned by the capture goroutine until Close. S_FALSE
// also increments the thread's initialization count.
func enterWinRT() error {
	if (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") || windows.RtlGetVersion().BuildNumber < 19041 {
		return errors.New("Windows Graphics Capture requires 64-bit Windows 10 version 2004 or later")
	}
	runtime.LockOSThread()
	hr, _, _ := roInitialize.Call(1) // RO_INIT_MULTITHREADED
	if err := checkHR("RoInitialize", hr); err != nil {
		runtime.UnlockOSThread()
		return err
	}
	return nil
}

func leaveWinRT() {
	roUninitialize.Call()
	runtime.UnlockOSThread()
}

// NativeAvailable checks the active desktop without opening any capture.
func NativeAvailable() error {
	if err := enterWinRT(); err != nil {
		return err
	}
	defer leaveWinRT()
	statics, err := factory("GraphicsCaptureSession", &iidSessionStatics)
	if err != nil {
		return err
	}
	defer statics.release()
	var supported byte
	hr, _, _ := syscall.SyscallN(statics.vt[sessionIsSupported], statics.ptr(), uintptr(unsafe.Pointer(&supported)))
	if err := checkHR("GraphicsCaptureSession.IsSupported", hr); err != nil {
		return err
	}
	if supported == 0 {
		return errCaptureUnsupported
	}
	return nil
}

// SizeInt32 is passed by value as a single 8-byte argument on Windows x64
// and ARM64. Its property getters take pointers instead.
type sizeInt32 struct{ width, height int32 }

func (s sizeInt32) packed() uintptr {
	return uintptr(uint64(uint32(s.width)) | uint64(uint32(s.height))<<32)
}

func (o *comObject) size(slot int) (sizeInt32, error) {
	var size sizeInt32
	hr, _, _ := syscall.SyscallN(o.vt[slot], o.ptr(), uintptr(unsafe.Pointer(&size)))
	return size, checkHR("Windows Graphics Capture size", hr)
}

func createCaptureItem(window bool, id uintptr) (*comObject, error) {
	interop, err := factory("GraphicsCaptureItem", &iidItemInterop)
	if err != nil {
		return nil, err
	}
	defer interop.release()
	method, op := itemForMonitor, "CreateForMonitor"
	if window {
		method, op = itemForWindow, "CreateForWindow"
	}
	var item *comObject
	hr, _, _ := syscall.SyscallN(interop.vt[method], interop.ptr(), id, uintptr(unsafe.Pointer(&iidItem)), uintptr(unsafe.Pointer(&item)))
	return objectResult(op, hr, item)
}

const poolDepth = 2

func createPool(device *comObject, format uint32, size sizeInt32) (*comObject, error) {
	statics, err := factory("Direct3D11CaptureFramePool", &iidPoolStatics2)
	if err != nil {
		return nil, err
	}
	defer statics.release()
	var pool *comObject
	hr, _, _ := syscall.SyscallN(statics.vt[createFreeThreaded], statics.ptr(), device.ptr(),
		uintptr(format), poolDepth, size.packed(), uintptr(unsafe.Pointer(&pool)))
	return objectResult("Direct3D11CaptureFramePool.CreateFreeThreaded", hr, pool)
}

func (pool *comObject) createSession(item *comObject) (*comObject, error) {
	var session *comObject
	hr, _, _ := syscall.SyscallN(pool.vt[poolCreateSession], pool.ptr(), item.ptr(), uintptr(unsafe.Pointer(&session)))
	if _, err := objectResult("CreateCaptureSession", hr, session); err != nil {
		return nil, err
	}
	// The mouse pointer must not cover the HUD. Leave the system capture
	// indicator and the user's capture permissions untouched.
	settings, err := session.query(&iidSession2)
	if err == nil {
		hr, _, _ = syscall.SyscallN(settings.vt[sessionSetCursorCapture], settings.ptr(), 0)
		err = checkHR("IsCursorCaptureEnabled", hr)
		settings.release()
	}
	if err != nil {
		session.close()
		return nil, err
	}
	return session, nil
}
