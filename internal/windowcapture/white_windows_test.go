//go:build windows && (amd64 || arm64)

package windowcapture

import (
	"testing"
	"unsafe"
)

func TestWindowsDisplayConfigABI(t *testing.T) {
	if unsafe.Sizeof(displayConfigPath{}) != 72 || unsafe.Offsetof(displayConfigPath{}.target) != 20 ||
		unsafe.Offsetof(displayConfigPath{}.target.available) != 40 ||
		unsafe.Sizeof(displayConfigMode{}) != 64 || unsafe.Alignof(displayConfigMode{}) != 8 ||
		unsafe.Sizeof(displayConfigHeader{}) != 20 || unsafe.Sizeof(displayConfigSourceName{}) != 84 ||
		unsafe.Sizeof(displayConfigWhiteLevel{}) != 24 || unsafe.Offsetof(displayConfigWhiteLevel{}.level) != 20 {
		t.Fatal("display configuration structures do not match the Windows SDK")
	}
}

func TestWindowsSDRWhiteLevelUnavailable(t *testing.T) {
	var gpu readback
	gpu.updateWhite(sdrWhiteLevel(0))
	if gpu.transfer.white != 1 {
		t.Fatal("first frame without a reading needs the default white")
	}
	gpu.updateWhite(2.5, true)
	known := gpu.transfer
	gpu.updateWhite(sdrWhiteLevel(0))
	if gpu.transfer != known || gpu.transfer.white != 2.5 {
		t.Fatal("transient failure reset the monitor's white level")
	}
	gpu.updateWhite(1, true)
	if gpu.transfer.white != 1 {
		t.Fatal("ignored a measured return to default white")
	}
	gpu.updateWhite(2.5, true)
	gpu.close()
	gpu.updateWhite(sdrWhiteLevel(0))
	if gpu.transfer.white != 1 {
		t.Fatal("a new stream inherited the old monitor's white level")
	}
}

func TestWindowsWhiteLevelTarget(t *testing.T) {
	var hdr, other displayConfigPath
	hdr.source.endpoint = displayConfigEndpoint{adapter: displayConfigLUID{low: 1}, id: 2}
	hdr.target.endpoint = displayConfigEndpoint{adapter: displayConfigLUID{low: 1}, id: 42}
	hdr.target.available = 1
	other = hdr
	other.source.endpoint.adapter.low++
	other.target.endpoint.adapter.low++
	clone := hdr
	clone.target.endpoint.id++
	unavailable := hdr
	unavailable.target.available = 0
	lookup := func(id displayConfigEndpoint) string {
		if id == hdr.source.endpoint {
			return "Display2"
		}
		return "" // A different adapter with the same source ID failed to answer.
	}
	for _, paths := range [][]displayConfigPath{{other, hdr}, {hdr, other}} {
		if got, ok := whiteLevelTarget("DISPLAY2", paths, lookup); !ok || got != hdr.target.endpoint {
			t.Fatalf("unrelated name failure hid the HDR monitor: %v, %t", got, ok)
		}
	}
	for _, paths := range [][]displayConfigPath{{other}, {unavailable}, {hdr, clone}} {
		if _, ok := whiteLevelTarget("Display2", paths, lookup); ok {
			t.Fatal("accepted a missing, disconnected or mirrored target")
		}
	}
	sameName := func(displayConfigEndpoint) string { return "Display2" }
	if _, ok := whiteLevelTarget("Display2", []displayConfigPath{hdr, other}, sameName); ok {
		t.Fatal("accepted ambiguous names across adapters")
	}
}
