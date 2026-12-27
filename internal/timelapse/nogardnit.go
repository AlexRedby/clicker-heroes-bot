package timelapse

import (
	"fmt"
	"math"

	"clicker-heroes-bot/internal/ancientcalc"
)

// ClickerPool is the HUD reading at offer time. A save only establishes ownership.
type ClickerPool struct {
	Free  int `json:"free"`
	Owned int `json:"owned"`
}

// NogardnitEstimate isolates this Ancient's idle DPS factor at its saved level.
// A save gives ownership only. The estimates never establish a live idle state
// or prove that a simulated Timelapse uses the same multiplier.
type NogardnitEstimate struct {
	Owned       int    `json:"owned"`
	WithOneFree string `json:"withOneFree"`
	WithAllFree string `json:"withAllFree"`
	logLevel    float64
	xyliqil     int
}

// EstimateNogardnit reuses the saved-level model from the gild comparison.
// Unavailable levels and unsupported builds provide no estimate.
func EstimateNogardnit(state ancientcalc.TimelapseState) *NogardnitEstimate {
	if state.AutoClickers < 1 || state.AutoClickers > 2000000000 ||
		state.Build != QuickAscensionBuild && state.Build != SteamBuild {
		return nil
	}
	level := logSavedValue(state.Ancients["32"])
	xyliqil, err := ancientcalc.Value(state.Outsiders["1"])
	if !validFloat(level) || err != nil {
		return nil
	}
	x, _ := xyliqil.Float64()
	if !validFloat(x) || x > 1000000 || !xyliqil.IsInt() {
		return nil
	}
	n := &NogardnitEstimate{Owned: int(state.AutoClickers), logLevel: level, xyliqil: int(x)}
	n.WithOneFree, n.WithAllFree = n.WithFree(1), n.WithFree(n.Owned)
	return n
}

// WithFree formats a factor without converting very large values to float64.
func (n NogardnitEstimate) WithFree(free int) string {
	if free < 0 || free > n.Owned {
		return ""
	}
	value := logNogardnitMultiplier(n.logLevel, free, float64(n.xyliqil)*math.Log10(1.5))
	if value < 6 {
		return fmt.Sprintf("%.6g", math.Pow(10, value))
	}
	exponent := math.Floor(value)
	mantissa := math.Round(math.Pow(10, value-exponent)*1e5) / 1e5
	if mantissa == 10 {
		mantissa, exponent = 1, exponent+1
	}
	return fmt.Sprintf("%ge%d", mantissa, int(exponent))
}

func logNogardnitMultiplier(logLevel float64, free int, logXyliqil float64) float64 {
	if free == 0 {
		return 0
	}
	clickers := math.Max(math.Log10(float64(free)), float64(free-1)*math.Log10(1.5))
	return logSum(0, logLevel-1+clickers+logXyliqil)
}
