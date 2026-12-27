//go:build !mac && !purego

package bot

import "testing"

func TestAncientWheelAdvancesOneCardOnSteam(t *testing.T) {
	// In the Steam capture, consecutive card titles were 393 pixels
	// apart. Five native wheel units displaced the list by 100 pixels.
	const pitch, pixelsPerUnit = 393, 100 / 5
	for _, direction := range []int{1, -1} {
		a := gameAction{kind: handleAncient, ancient: ancientCommand{step: scrollAncients, direction: direction}}
		scroll, ok := listScrollAction(a)
		distance := scroll.direction * direction * pixelsPerUnit
		if !ok || scroll.mode != listScrollRecord || distance < pitch || distance >= 2*pitch {
			t.Fatalf("direction %d: expected one card of travel, got %d pixels", direction, distance)
		}
	}
}
