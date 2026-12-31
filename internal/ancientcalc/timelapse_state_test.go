package ancientcalc

import (
	"context"
	"encoding/base64"
	"math"
	"strings"
	"testing"
)

const tlStateJSON = `{"uniqueId":"sanitized-profile-1","readPatchNumber":"1.0e12-6144","currentZoneHeight":40,"highestFinishedZonePersist":20000,"rubies":3303.0,"autoclickers":3,"numWorldResets":93.0,"numberOfTranscensions":4,"heroSouls":"1","primalSouls":"1e100000","stats":{"currentAscension":{"heroSoulsStart":"2.339e58"}},"ancients":{"ancients":{"4":{"level":"2e28"},"5":{"level":"3e28"},"32":{"level":"9e22"}}},"outsiders":{"outsiders":{"1":{"level":0},"2":{"level":6},"6":{"level":14}}}}`

func tlSave(raw string) []byte { return []byte(base64.StdEncoding.EncodeToString([]byte(raw))) }

func TestTimelapseCapitalSupportsLateStagesWithoutWideningPaymentLimits(t *testing.T) {
	for raw, want := range map[string]float64{"1e102400": 102400, "2.5E+104200": 104200 + math.Log10(2.5), "1e200000": 200000, "100": 2, "1e-2": -2} {
		got, err := LogTimelapseCapital(raw)
		if err != nil || math.Abs(got-want) > 1e-10 {
			t.Errorf("%s: got %g, want %g, err=%v", raw, got, want, err)
		}
	}
	for _, input := range []string{"0", "-1", "1e", "1e-", "1e+2e1", "1e1_2", "1.1e200000", "1e200001", "1e9999999999", "NaN", "Inf"} {
		if _, err := LogTimelapseCapital(input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
	if _, err := Value("1e102400"); err == nil {
		t.Error("forecast changed the shared purchase parser")
	}
}

func TestReadTimelapseStateUsesAscensionCapitalAndHash(t *testing.T) {
	s, err := ReadTimelapseState(context.Background(), tlSave(tlStateJSON))
	if err != nil {
		t.Fatal(err)
	}
	if s.Build != "1.0e12-6144" || s.Zone != 40 || s.HighestZone != 20000 || s.Rubies != 3303 || s.AutoClickers != 3 || s.AscensionID != "4/93" || s.Ancients["32"] != "9e22" || s.Outsiders["2"] != "6" {
		t.Fatal(s)
	}
	if len(s.ProfileID) != 64 || strings.Contains(s.ProfileID, "sanitized") || math.Abs(s.LogAscensionStartSouls-(58+math.Log10(2.339))) > 1e-12 {
		t.Fatal(s)
	}
	again, err := ReadTimelapseState(nil, tlSave(strings.Replace(tlStateJSON, `"rubies":3303.0`, `"rubies":4000`, 1)))
	if err != nil || again.ProfileID != s.ProfileID {
		t.Fatalf("unstable identity %+v %v", again, err)
	}
}
func TestSteamTimelapseRunZoneAndClickerPool(t *testing.T) {
	base := strings.Replace(tlStateJSON, "1.0e12-6144", SteamBuild, 1)
	with := func(fields string) []byte {
		return tlSave(strings.TrimSuffix(base, "}") + "," + fields + "}")
	}
	saved := with(`"highestFinishedZone":49,"dlcAutoclickers":2,"iapAutoClickers":1,"skillClickstormAutoclickers":5,"numTimesAutoclickerPlaced":14,"timelapses":3`)
	for _, read := range []func(context.Context, []byte) (TimelapseState, error){ReadRubyState, ReadTimelapseState, ReadOfferState} {
		s, err := read(t.Context(), saved)
		if err != nil || s.AutoClickers != 6 || s.Zone != 40 || s.HighestZone != 20000 || s.Timelapses == nil || *s.Timelapses != 3 || s.SaveHash != DecodeSave(t.Context(), saved).SaveHash() {
			t.Fatal(s, err)
		}
	}
	s, err := ReadOfferState(t.Context(), saved)
	if err != nil || s.TimelapseStart() != 50 || s.ClickerPlacements == nil || *s.ClickerPlacements != 14 {
		t.Fatal(s, err)
	}
	s, err = ReadTimelapseState(t.Context(), tlSave(base))
	if err != nil || s.TimelapseStart() != 40 {
		t.Fatal(s, err)
	}
	for _, invalid := range []string{`"highestFinishedZone":"?"`, `"highestFinishedZone":20001`, `"highestFinishedZone":38`, `"dlcAutoclickers":-1`, `"iapAutoClickers":2000000000`, `"iapAutoClickers":null`} {
		if _, err := ReadOfferState(t.Context(), with(invalid)); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}

func TestNonSteamSaveIgnoresSteamOnlyCounters(t *testing.T) {
	saved := tlSave(strings.TrimSuffix(tlStateJSON, "}") + `,"dlcAutoclickers":{},"iapAutoClickers":"unknown","highestFinishedZone":-1}`)
	for _, read := range []func(context.Context, []byte) (TimelapseState, error){ReadRubyState, ReadTimelapseState, ReadOfferState} {
		s, err := read(t.Context(), saved)
		if err != nil || s.AutoClickers != 3 || s.TimelapseStart() != 40 {
			t.Fatal(s, err)
		}
	}
}

func TestOfferRunMetadataDoesNotBlockTheWalletOrForecast(t *testing.T) {
	for _, field := range []string{`"startTime":"unknown",`, `"transcensionId":{},`, `"id":true,`} {
		data := tlSave(strings.Replace(tlStateJSON, `"heroSoulsStart":`, field+`"heroSoulsStart":`, 1))
		decoded := DecodeSave(t.Context(), data)
		if s, err := decoded.ReadRubyState(t.Context()); err != nil || s.Rubies != 3303 {
			t.Error("wallet", field, err)
		}
		if s, err := decoded.ReadTimelapseState(t.Context()); err != nil || s.LogAscensionStartSouls <= 0 {
			t.Error("forecast", field, err)
		}
		if s, err := decoded.ReadOfferState(t.Context()); err == nil || s.CurrentRunID != "" {
			t.Fatal("accepted invalid run evidence")
		}
	}
}

func TestReadTimelapseStateRejectsMissingOrInvalidEvidence(t *testing.T) {
	for _, bad := range []string{
		strings.Replace(tlStateJSON, `"uniqueId":"sanitized-profile-1"`, `"uniqueId":""`, 1),
		strings.Replace(tlStateJSON, `"heroSoulsStart":"2.339e58"`, `"heroSoulsStart":"0"`, 1),
		strings.Replace(tlStateJSON, `"rubies":3303.0`, `"rubies":3303.5`, 1),
		strings.Replace(tlStateJSON, `"rubies":3303.0`, `"rubies":-1`, 1),
		strings.Replace(tlStateJSON, `"currentZoneHeight":40`, `"currentZoneHeight":20002`, 1),
		strings.Replace(tlStateJSON, `"autoclickers":3`, `"autoclickers":2000000001`, 1),
		strings.Replace(tlStateJSON, `"2e28"`, `"NaN"`, 1),
	} {
		if _, err := ReadTimelapseState(nil, tlSave(bad)); err == nil {
			t.Fatal("accepted invalid state")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ReadTimelapseState(ctx, tlSave(tlStateJSON)); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestQuickAscensionEffectsUseOnlyEquippedBonuses(t *testing.T) {
	profile := strings.TrimSuffix(tlStateJSON, "}") + `,"transcendent":true,"ancientSoulsTotal":310.0,"items":`
	profile = strings.Replace(profile, `"4":{"level"`, `"13":{"level":12},"4":{"level"`, 1)
	profile = strings.Replace(profile, `"6":{"level"`, `"5":{"level":2},"7":{"level":4},"6":{"level"`, 1)
	atman := strings.Replace(relicInventoryJSON, `"bonusType1":2`, `"bonusType1":17`, 1)
	for _, tc := range []struct {
		inventory   string
		extra       float64
		unsupported bool
	}{
		{atman, 6.09164336965949, false},
		{strings.Replace(atman, `"1":7`, `"5":7`, 1), 0, false},
		{strings.Replace(atman, `"bonusType1":17`, `"bonusType1":25`, 1), 0, true},
		{"null", 0, true},
	} {
		s, err := ReadTimelapseState(context.Background(), tlSave(profile+tc.inventory+"}"))
		if err != nil || (s.QuickError != nil) != tc.unsupported {
			t.Fatalf("read save: %v, forecast: %v", err, s.QuickError)
		}
		if tc.unsupported {
			continue
		}
		got := s.QuickEffects
		want := 150 * (1 - math.Exp(-.013*(12+tc.extra)))
		if got.AncientSoulsTotal != 310 || math.Abs(got.LogSoulMultiplier-math.Log10(41)) > 1e-12 || math.Abs(got.PrimalChanceBonusPercent-want) > 1e-12 {
			t.Fatalf("incorrect saved effects: %+v", got)
		}
	}
}
