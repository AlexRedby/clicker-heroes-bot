package timelapse

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strconv"
	"strings"
)

// TimelapseWindow is a single purchase within a longer interval of play.
// StartZone and EndZone identify the first unfinished zone at each endpoint.
type TimelapseWindow struct {
	StartZone   int64                `json:"startZone"`
	EndZone     int64                `json:"endZone"`
	ZonesBefore int64                `json:"zonesBefore"`
	ZonesAfter  int64                `json:"zonesAfter"`
	Nogardnit   *NogardnitComparison `json:"nogardnit,omitempty"`
}

// MatchSteamLog uses only the two zone markers from a user-supplied log.
// The receipt gives the exact gain. CURRENT ZONE is the displayed zone,
// which can be behind the first unfinished zone when farming.
func (o *OfferOutcome) MatchSteamLog(ctx context.Context, log io.Reader, zones int, pool *ClickerPool) error {
	o.LoggedTimelapse = nil
	if ctx == nil {
		ctx = context.Background()
	}
	if log == nil || o.Build != SteamBuild || o.Hours <= 0 || o.runStart < 1 || o.RunZoneDelta == nil ||
		o.TimelapsesCounterDelta == nil || *o.TimelapsesCounterDelta != 1 || zones < 0 || int64(zones) > *o.RunZoneDelta {
		return errors.New("expected a Steam Timelapse receipt and one purchase within the same saved run")
	}
	end := o.runStart + *o.RunZoneDelta
	var candidate *TimelapseWindow
	var current int64
	lines := bufio.NewScanner(log)
	lines.Buffer(nil, 8<<20)
	for lines.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := strings.TrimSpace(strings.TrimPrefix(lines.Text(), "\ufeff"))
		raw, begin := strings.CutPrefix(line, "CURRENT ZONE:")
		if !begin {
			var ok bool
			raw, ok = strings.CutPrefix(line, "TIMELAPSE ZONE:")
			if !ok {
				continue
			}
		}
		value, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 31)
		if err != nil || value == 0 || value > 2147000000 || begin != (current == 0) {
			return errors.New("invalid or unpaired Steam Timelapse zone markers")
		}
		if begin {
			current = int64(value)
			continue
		}
		finish := int64(value)
		start := finish - int64(zones)
		if start >= o.runStart && finish <= end && current <= start {
			if candidate != nil {
				return errors.New("multiple Steam Timelapse entries match this receipt")
			}
			candidate = &TimelapseWindow{
				StartZone: start, EndZone: finish,
				ZonesBefore: start - o.runStart, ZonesAfter: end - finish,
			}
		}
		current = 0
	}
	if err := lines.Err(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if candidate == nil || current != 0 {
		return errors.New("no unambiguous Steam Timelapse interval matches the receipt and exports")
	}
	if c := o.Nogardnit; c != nil && c.model != nil {
		native := *c
		native.score(ctx, int(candidate.StartZone), o.Hours, int64(zones))
		native.CheckResult(pool, 0)
		candidate.Nogardnit = &native
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	o.LoggedTimelapse = candidate
	return nil
}
