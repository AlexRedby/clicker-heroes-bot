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
	if got := sdrWhiteLevel(0); got != 1 {
		t.Fatalf("SDR white level without a monitor = %v, want 1", got)
	}
}
