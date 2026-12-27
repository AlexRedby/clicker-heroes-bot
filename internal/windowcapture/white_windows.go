package windowcapture

import (
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	getDisplayConfigBufferSizes = user32.NewProc("GetDisplayConfigBufferSizes")
	queryDisplayConfig          = user32.NewProc("QueryDisplayConfig")
	getDisplayConfigDeviceInfo  = user32.NewProc("DisplayConfigGetDeviceInfo")
)

const (
	displayConfigActivePaths   = 2  // QDC_ONLY_ACTIVE_PATHS
	displayConfigGetSourceName = 1  // DISPLAYCONFIG_DEVICE_INFO_GET_SOURCE_NAME
	displayConfigGetWhiteLevel = 11 // DISPLAYCONFIG_DEVICE_INFO_GET_SDR_WHITE_LEVEL
)

// Win32 DISPLAYCONFIG structures. LUID contains two 32-bit parts and has
// 4-byte alignment, including on 64-bit Windows.
type displayConfigLUID struct {
	low  uint32
	high int32
}

type displayConfigEndpoint struct {
	adapter displayConfigLUID
	id      uint32
}

type displayConfigPath struct {
	source struct {
		endpoint              displayConfigEndpoint
		modeInfo, statusFlags uint32
	}
	target struct {
		endpoint                                 displayConfigEndpoint
		modeInfo, output, rotation, scaling      uint32
		refreshRate                              [2]uint32
		scanLineOrdering, available, statusFlags uint32
	}
	flags uint32
}

// DISPLAYCONFIG_MODE_INFO is an output-only buffer here. Its mode union
// contains a uint64 pixel rate, so preserve the SDK's 8-byte alignment.
type displayConfigMode [8]uint64

type displayConfigHeader struct {
	request, size uint32
	endpoint      displayConfigEndpoint
}

type displayConfigSourceName struct {
	header displayConfigHeader
	name   [32]uint16
}

type displayConfigWhiteLevel struct {
	header displayConfigHeader
	level  uint32
}

// sdrWhiteLevel gives the monitor's SDR white in units of scRGB's 80 nits.
// An unavailable measurement is distinct from a measured white of 1.
func sdrWhiteLevel(monitor int) (float64, bool) {
	if monitor == 0 {
		return 0, false
	}
	var info struct {
		size          uint32
		monitor, work windows.Rect
		flags         uint32
		device        [32]uint16
	}
	info.size = uint32(unsafe.Sizeof(info)) // MONITORINFOEXW
	ok, _, _ := getMonitorInfo.Call(uintptr(monitor), uintptr(unsafe.Pointer(&info)))
	if uint32(ok) == 0 || info.device[0] == 0 {
		return 0, false
	}
	name := windows.UTF16ToString(info.device[:])
	target, found := whiteLevelTarget(name, activeDisplayPaths(), displaySourceName)
	if !found {
		return 0, false
	}
	var white displayConfigWhiteLevel
	white.header = displayConfigHeader{displayConfigGetWhiteLevel, uint32(unsafe.Sizeof(white)), target}
	status, _, _ := getDisplayConfigDeviceInfo.Call(uintptr(unsafe.Pointer(&white)))
	if uint32(status) != 0 || white.level == 0 {
		return 0, false
	}
	return float64(white.level) / 1000, true
}

func displaySourceName(endpoint displayConfigEndpoint) string {
	var source displayConfigSourceName
	source.header = displayConfigHeader{displayConfigGetSourceName, uint32(unsafe.Sizeof(source)), endpoint}
	status, _, _ := getDisplayConfigDeviceInfo.Call(uintptr(unsafe.Pointer(&source)))
	if uint32(status) != 0 {
		return ""
	}
	return windows.UTF16ToString(source.name[:])
}

// Names belong to sources, but the white level belongs to a physical target.
// Resolve an unrelated source independently. Then check every path of the
// selected source by adapter and ID, including any mirrored displays.
func whiteLevelTarget(name string, paths []displayConfigPath, sourceName func(displayConfigEndpoint) string) (displayConfigEndpoint, bool) {
	var source, target displayConfigEndpoint
	found := false
	for _, path := range paths {
		id := path.source.endpoint
		if !strings.EqualFold(sourceName(id), name) {
			continue
		}
		if found && source != id {
			return displayConfigEndpoint{}, false
		}
		source, found = id, true
	}
	if !found {
		return displayConfigEndpoint{}, false
	}
	found = false
	for _, path := range paths {
		if path.source.endpoint != source {
			continue
		}
		if path.target.available == 0 || found && target != path.target.endpoint {
			return displayConfigEndpoint{}, false
		}
		target, found = path.target.endpoint, true
	}
	return target, found
}

func activeDisplayPaths() []displayConfigPath {
	const maxEntries = 1024
	for range 3 {
		var pathCount, modeCount uint32
		status, _, _ := getDisplayConfigBufferSizes.Call(displayConfigActivePaths,
			uintptr(unsafe.Pointer(&pathCount)), uintptr(unsafe.Pointer(&modeCount)))
		if uint32(status) != 0 || pathCount == 0 || pathCount > maxEntries || modeCount == 0 || modeCount > maxEntries {
			return nil
		}
		paths := make([]displayConfigPath, pathCount)
		modes := make([]displayConfigMode, modeCount)
		status, _, _ = queryDisplayConfig.Call(displayConfigActivePaths, uintptr(unsafe.Pointer(&pathCount)), uintptr(unsafe.Pointer(&paths[0])),
			uintptr(unsafe.Pointer(&modeCount)), uintptr(unsafe.Pointer(&modes[0])), 0)
		switch uint32(status) {
		case 0:
			if pathCount <= uint32(len(paths)) && modeCount <= uint32(len(modes)) {
				return paths[:pathCount]
			}
			return nil
		case uint32(windows.ERROR_INSUFFICIENT_BUFFER):
			// The display layout changed since the size query. Try fresh counts.
		default:
			return nil
		}
	}
	return nil
}
