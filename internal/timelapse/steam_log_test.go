package timelapse

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const steamProgress = "\ufeffCURRENT ZONE: 213\r\nnoise\r\nTIMELAPSE ZONE: 370\r\n"

func TestSteamLogSeparatesCombatFromPurchase(t *testing.T) {
	pool := &ClickerPool{3, 3}
	before := savedSteamRoster(t, 188, false)
	after := savedSteamRoster(t, 370, true)
	o, err := CompareOfferWithPool(t.Context(), before, after, 8, 100, pool)
	if err != nil {
		t.Fatal(err)
	}
	o.Nogardnit.CheckResult(pool, 26)
	if err = o.MatchSteamLog(t.Context(), strings.NewReader(steamProgress), 156, pool); err != nil {
		t.Fatal(err)
	}
	w := o.LoggedTimelapse
	if w == nil || w.StartZone != 214 || w.EndZone != 370 || w.ZonesBefore != 26 || w.ZonesAfter != 0 ||
		o.ZoneDelta != 182 || o.Progress() != 182 || o.Nogardnit.StartZone != 188 ||
		o.Nogardnit.Scenarios[1].Zones != 182 || !strings.Contains(o.Nogardnit.Conclusion, "outside") {
		t.Fatal(w, o.Nogardnit)
	}
	n := w.Nogardnit
	if n == nil || !n.ReferenceOnly || len(n.Scenarios) != 2 || n.StartZone != 214 || n.Scenarios[0].Zones != 151 ||
		n.Scenarios[1].Zones != 156 || n.Scenarios[0].Difference != 5 || n.Scenarios[1].Difference != 0 ||
		!strings.Contains(n.Conclusion, "all Auto Clickers were free") {
		t.Fatal(n)
	}
	for _, changed := range []*ClickerPool{nil, {2, 3}} {
		if err = o.MatchSteamLog(t.Context(), strings.NewReader(steamProgress), 156, changed); err != nil ||
			!strings.Contains(o.LoggedTimelapse.Nogardnit.Conclusion, "Auto Clicker count") {
			t.Fatal(err, o.LoggedTimelapse)
		}
	}
}

func TestSteamProgressIgnoresDisplayedRollback(t *testing.T) {
	save := func(paid bool, runZone int) []byte {
		return hybridExport(t, func(s map[string]any) {
			s["readPatchNumber"] = SteamBuild
			s["currentZoneHeight"], s["timelapses"] = 213, 0
			s["stats"].(map[string]any)["currentAscension"].(map[string]any)["startTime"] = 100
			if paid {
				s["currentZoneHeight"], s["timelapses"], s["rubies"] = 210, 1, 600
			}
			if runZone > 0 {
				s["highestFinishedZone"] = runZone
			}
		})
	}
	pool := &ClickerPool{2, 4}
	o, err := CompareOfferWithPool(t.Context(), save(false, 213), save(true, 369), 8, 100, pool)
	if err != nil || o.Progress() != 156 || o.ZoneDelta != -3 || o.Nogardnit.StartZone != 214 {
		t.Fatal(o, err)
	}
	if err = o.MatchSteamLog(t.Context(), strings.NewReader(steamProgress), 156, pool); err != nil || o.LoggedTimelapse.ZonesBefore != 0 {
		t.Fatal(o, err)
	}
	before := clickerExport(t, SteamBuild, 0, func(s map[string]any) { s["highestFinishedZone"] = 50 })
	o, err = CompareOfferWithPool(t.Context(), before, clickerExport(t, SteamBuild, 100, nil), 8, 100, pool)
	if err != nil || o.RubyDebit != 100 || len(o.Nogardnit.Scenarios) > 0 || !strings.Contains(o.Nogardnit.Conclusion, "run progress missing") {
		t.Fatal(o, err)
	}
}

func TestSteamLogReplaysPartialPoolAgainstPurchaseOnly(t *testing.T) {
	pool := &ClickerPool{Free: 2, Owned: 4}
	pair := func(zone int) []byte {
		return clickerExport(t, SteamBuild, zone-40, func(s map[string]any) {
			s["stats"].(map[string]any)["currentAscension"].(map[string]any)["startTime"] = 100
			s["numTimesAutoclickerPlaced"] = 9
			s["timelapses"] = 0
			if zone > 40 {
				s["timelapses"] = 1
			}
			s["highestFinishedZone"], s["highestFinishedZonePersist"] = zone-1, 50000
		})
	}
	before := pair(40)
	p := PreviewNogardnit(t.Context(), before, *pool, map[int]int{8: 100})
	offer := p.Offers[0]
	if offer.DistinctPartial == nil {
		t.Fatal("test requires distinct forecasts")
	}
	pool.Free = offer.DistinctPartial.Free
	zones := offer.DistinctPartial.Zones
	after := pair(40 + offer.AllFreeZones)
	o, err := CompareOfferWithPool(t.Context(), before, after, 8, 100, pool)
	if err != nil {
		t.Fatal(err)
	}
	o.Nogardnit.CheckResult(pool, o.Progress()-int64(zones))
	log := fmt.Sprintf("CURRENT ZONE: 40\nTIMELAPSE ZONE: %d", 40+zones)
	if err = o.MatchSteamLog(t.Context(), strings.NewReader(log), zones, pool); err != nil {
		t.Fatal(err)
	}
	n := o.LoggedTimelapse.Nogardnit
	if !strings.Contains(o.Nogardnit.Conclusion, "outside") || o.Nogardnit.Scenarios[2].Difference != 0 ||
		n.Scenarios[1].Difference != 0 || !strings.Contains(n.Conclusion, "observed pool model") || !n.ReferenceOnly {
		t.Fatal(o.Nogardnit, n)
	}
}

func TestSteamLogRequiresOneCompatiblePair(t *testing.T) {
	one, delta := int64(1), int64(200)
	o := OfferOutcome{Build: SteamBuild, Hours: 8, TimelapsesCounterDelta: &one, RunZoneDelta: &delta, runStart: 188}
	const before = "CURRENT ZONE: 13\nTIMELAPSE ZONE: 45\n"
	if err := o.MatchSteamLog(t.Context(), strings.NewReader(before+steamProgress), 156, nil); err != nil ||
		o.LoggedTimelapse.ZonesAfter != 18 || o.LoggedTimelapse.Nogardnit != nil {
		t.Fatal(err, o)
	}
	for _, invalid := range []string{"", before, steamProgress + steamProgress, steamProgress + "CURRENT ZONE: 500",
		"CURRENT ZONE: 213\n" + steamProgress, "TIMELAPSE ZONE: 370\n", "CURRENT ZONE: 0\nTIMELAPSE ZONE: 370\n",
		"CURRENT ZONE: secret\nTIMELAPSE ZONE: 370", "CURRENT ZONE: 189\nTIMELAPSE ZONE: 343",
		"CURRENT ZONE: 214\nTIMELAPSE ZONE: 369", "CURRENT ZONE: 240\nTIMELAPSE ZONE: 396",
		"CURRENT ZONE: 214\nTIMELAPSE ZONE: 2147483648"} {
		err := o.MatchSteamLog(t.Context(), strings.NewReader(invalid), 156, nil)
		if err == nil || strings.Contains(err.Error(), "secret") || o.LoggedTimelapse != nil {
			t.Fatal("accepted invalid log or leaked text", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := o.MatchSteamLog(ctx, strings.NewReader(steamProgress), 156, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := o.MatchSteamLog(t.Context(), strings.NewReader("CURRENT ZONE: 150\nTIMELAPSE ZONE: 370"), 156, nil); err != nil || o.LoggedTimelapse.StartZone != 214 {
		t.Fatal("farming below the first unfinished zone", err)
	}
	o.runStart = 0
	if err := o.MatchSteamLog(t.Context(), strings.NewReader(steamProgress), 156, nil); err == nil {
		t.Fatal("unknown run")
	}
}
