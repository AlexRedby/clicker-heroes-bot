package timelapse

import (
	"math"
	"testing"

	"clicker-heroes-bot/internal/ancientcalc"
)

func TestNogardnitSavedLevelAndObservedPool(t *testing.T) {
	state := ancientcalc.TimelapseState{
		Build: SteamBuild, AutoClickers: 3,
		Ancients: map[string]string{"32": "1"}, Outsiders: map[string]string{"1": "0.0"},
	}
	n := EstimateNogardnit(state)
	if n == nil || n.WithOneFree != "1.1" || n.WithAllFree != "1.3" ||
		n.WithFree(2) != "1.2" || n.WithFree(0) != "1" || n.WithFree(-1) != "" || n.WithFree(4) != "" {
		t.Fatalf("unexpected saved-level multipliers: %+v", n)
	}
	// The Steam HUD shows 2.838e135 active and 4.612e135 idle at
	// Siyalatas +25% and Nogardnit +10% with all three clickers free.
	if got := 2.838 * 1.25 * math.Pow(10, logNogardnitMultiplier(0, 3, 0)); math.Abs(got-4.612) > .0005 {
		t.Fatalf("idle HUD mismatch: %v", got)
	}
	state.Build, state.Outsiders["1"] = QuickAscensionBuild, "2"
	if got := EstimateNogardnit(state); got == nil || got.WithAllFree != "1.675" {
		t.Fatalf("missing Xyliqil scaling: %+v", got)
	}
	state.Ancients["32"], state.Outsiders["1"] = "1e1000", "0"
	if got := EstimateNogardnit(state); got == nil || got.WithAllFree != "3e999" || got.WithOneFree != "1e999" {
		t.Fatalf("large multiplier overflow: %+v", got)
	}
}

func TestNogardnitIsUnknownWithoutSavedEvidence(t *testing.T) {
	for _, tc := range []struct {
		build, level, xyliqil string
		owned                 int64
	}{
		{SteamBuild, "", "0", 3}, {SteamBuild, "0", "0", 3}, {SteamBuild, "1", "", 3},
		{SteamBuild, "1", "1.5", 3}, {SteamBuild, "1", "0", 0}, {"unknown", "1", "0", 3},
	} {
		got := EstimateNogardnit(ancientcalc.TimelapseState{Build: tc.build, AutoClickers: tc.owned,
			Ancients: map[string]string{"32": tc.level}, Outsiders: map[string]string{"1": tc.xyliqil}})
		if got != nil {
			t.Fatalf("unexpected estimate for %+v", tc)
		}
	}
}
