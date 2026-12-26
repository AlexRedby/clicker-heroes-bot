package windowcapture

import (
	"errors"
	"fmt"
	"image"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32            = windows.NewLazySystemDLL("user32.dll")
	monitorFromPoint  = user32.NewProc("MonitorFromPoint")
	monitorFromWindow = user32.NewProc("MonitorFromWindow")
	getMonitorInfo    = user32.NewProc("GetMonitorInfoW")
	getClientRect     = user32.NewProc("GetClientRect")
	clientToScreen    = user32.NewProc("ClientToScreen")
	getDPI            = user32.NewProc("GetDpiForWindow")
	isVisible         = user32.NewProc("IsWindowVisible")
	isIconic          = user32.NewProc("IsIconic")
	dwmAttribute      = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmGetWindowAttribute")
)

// WindowsGeometry uses physical desktop coordinates on a PMv2-aware thread.
// Capture and input must agree on the same display and client rectangle.
type WindowsGeometry struct {
	PID             uint32
	Monitor         int
	Desktop, Bounds image.Rectangle
	DPI             uint32
}

func rect(r windows.Rect) image.Rectangle {
	return image.Rectangle{Min: image.Pt(int(r.Left), int(r.Top)), Max: image.Pt(int(r.Right), int(r.Bottom))}
}

func monitorGeometry(id uintptr) (WindowsGeometry, error) {
	var info struct {
		size          uint32
		monitor, work windows.Rect
		flags         uint32
	}
	info.size = uint32(unsafe.Sizeof(info))
	ok, _, err := getMonitorInfo.Call(id, uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return WindowsGeometry{}, fmt.Errorf("GetMonitorInfoW: %w", err)
	}
	b := rect(info.monitor)
	if b.Empty() {
		return WindowsGeometry{}, errors.New("empty display bounds")
	}
	return WindowsGeometry{Monitor: int(id), Desktop: b, Bounds: b}, nil
}

// PrimaryDisplay resolves the primary HMONITOR on each geometry check.
func PrimaryDisplay() (WindowsGeometry, error) {
	if unsafe.Sizeof(uintptr(0)) != 8 {
		return WindowsGeometry{}, errors.New("a 64-bit Windows build is required")
	}
	id, _, _ := monitorFromPoint.Call(0, 1) // POINT{0,0}, MONITOR_DEFAULTTOPRIMARY
	return monitorGeometry(id)
}

// WindowGeometry returns the physical client. The non-client border belongs
// to the WGC surface, never to the game's coordinate space.
func WindowGeometry(hwnd windows.HWND) (WindowsGeometry, error) {
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil {
		return WindowsGeometry{}, fmt.Errorf("GetWindowThreadProcessId: %w", err)
	}
	h := uintptr(hwnd)
	visible, _, _ := isVisible.Call(h)
	iconic, _, _ := isIconic.Call(h)
	if pid == 0 || visible == 0 || iconic != 0 {
		return WindowsGeometry{}, errors.New("game window is hidden, minimized or closed")
	}
	monitor, _, _ := monitorFromWindow.Call(h, 0) // MONITOR_DEFAULTTONULL
	g, err := monitorGeometry(monitor)
	if err != nil {
		return WindowsGeometry{}, err
	}
	var client windows.Rect
	if ok, _, e := getClientRect.Call(h, uintptr(unsafe.Pointer(&client))); ok == 0 {
		return WindowsGeometry{}, fmt.Errorf("GetClientRect: %w", e)
	}
	// RECT contains two consecutive POINTs. Convert both to handle mirroring
	// and to reject a client clipped by the monitor edge.
	for _, p := range []*int32{&client.Left, &client.Right} {
		if ok, _, e := clientToScreen.Call(h, uintptr(unsafe.Pointer(p))); ok == 0 {
			return WindowsGeometry{}, fmt.Errorf("ClientToScreen: %w", e)
		}
	}
	g.Bounds = rect(client)
	if g.Bounds.Empty() || !g.Bounds.In(g.Desktop) {
		return WindowsGeometry{}, errors.New("game client is empty, clipped or spans displays")
	}
	dpi, _, _ := getDPI.Call(h)
	if dpi == 0 {
		return WindowsGeometry{}, errors.New("GetDpiForWindow returned no DPI")
	}
	g.PID, g.DPI = pid, uint32(dpi)
	return g, nil
}

type wgcLayout struct {
	WindowsGeometry
	surface image.Rectangle
}

// WGC includes the title bar and visible border. GetWindowRect can include
// invisible resize margins, so match the compositor's extended frame bounds.
func targetLayout(hwnd windows.HWND, monitor int) (wgcLayout, error) {
	if hwnd == 0 {
		g, err := monitorGeometry(uintptr(monitor))
		return wgcLayout{g, g.Desktop}, err
	}
	g, err := WindowGeometry(hwnd)
	if err != nil {
		return wgcLayout{}, err
	}
	var surface windows.Rect
	const extendedFrameBounds = 9
	hr, _, _ := dwmAttribute.Call(uintptr(hwnd), extendedFrameBounds, uintptr(unsafe.Pointer(&surface)), unsafe.Sizeof(surface))
	if err := checkHR("DwmGetWindowAttribute(DWMWA_EXTENDED_FRAME_BOUNDS)", hr); err != nil {
		return wgcLayout{}, err
	}
	return wgcLayout{g, rect(surface)}, nil
}
