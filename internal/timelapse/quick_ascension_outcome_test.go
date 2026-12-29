package timelapse

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"testing"

	"clicker-heroes-bot/internal/ancientcalc"
)

func qaExport(t *testing.T, paid bool, edit func(map[string]any)) []byte {
	t.Helper()
	heroes := map[string]any{}
	for id := 1; id <= 54; id++ {
		level := 0
		if id == 1 {
			level = 1000
		}
		heroes[strconv.Itoa(id)] = map[string]any{"id": id, "uid": id, "level": level, "locked": level == 0, "epicLevel": 0}
	}
	s := map[string]any{
		"uniqueId": "test-profile", "readPatchNumber": QuickAscensionBuild,
		"currentZoneHeight": 100, "highestFinishedZonePersist": 100, "autoclickers": 2,
		"numWorldResets": 3, "numberOfTranscensions": 1, "transcensionTimestamp": 10,
		"heroSouls": "1000.25", "heroSoulsSacrificed": "0", "ancientSoulsTotal": 10, "rubies": 700,
		"stats":          map[string]any{"currentAscension": map[string]any{"heroSoulsStart": "1000"}},
		"ancients":       map[string]any{"ancients": map[string]any{"19": map[string]any{"level": 1}}},
		"outsiders":      map[string]any{"outsiders": map[string]any{}},
		"heroCollection": map[string]any{"heroes": heroes}, "upgrades": map[string]bool{},
	}
	if paid {
		s["rubies"], s["numWorldResets"], s["heroSouls"] = 200, 4, "1007.25"
	}
	if edit != nil {
		edit(s)
	}
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(base64.StdEncoding.EncodeToString(data))
}

func completeQAExport(t *testing.T, paid bool, edit func(map[string]any)) []byte {
	t.Helper()
	return qaExport(t, paid, func(s map[string]any) {
		s["transcendent"], s["timelapses"], s["numAscensionsThisTranscension"] = true, 0, s["numWorldResets"]
		s["items"] = map[string]any{"equipmentSlots": 4, "items": map[string]any{}, "slots": map[string]any{}}
		s["stats"] = map[string]any{"currentAscension": map[string]any{"id": 3, "transcensionId": 1, "startTime": 2000, "heroSoulsStart": "1000"}, "currentTranscension": map[string]any{"id": 1}}
		if edit != nil {
			edit(s)
		}
	})
}

func TestQuickAscensionReplansOnlyFromCreditedExport(t *testing.T) {
	before, after := completeQAExport(t, false, nil), completeQAExport(t, true, nil)
	options := ancientcalc.BuildOptions{Reserve: "10%"}
	got, err := previewAfterExactQuickCredit(nil, before, after, "7", options)
	if err != nil || got.SaveHash != fmt.Sprintf("%x", sha256.Sum256(after)) || got.Plan.Ascensions != 4 ||
		got.Plan.Souls != "1007.25" || got.Plan.Reserve != "100.725" || got.Mode != ancientcalc.ActiveBuild {
		t.Fatalf("unexpected post-QA preview: %+v, %v", got, err)
	}
	for name, edit := range map[string]func(map[string]any){
		"unverified equipment": func(s map[string]any) { delete(s, "items") },
		"missing runs":         func(s map[string]any) { delete(s, "stats") },
		"missing Timelapses":   func(s map[string]any) { delete(s, "timelapses") },
		"profile":              func(s map[string]any) { s["uniqueId"] = "other" },
		"build":                func(s map[string]any) { s["readPatchNumber"] = "other" },
		"zone":                 func(s map[string]any) { s["currentZoneHeight"] = 1 },
		"counter":              func(s map[string]any) { s["numWorldResets"] = 5 },
		"transcension":         func(s map[string]any) { s["numberOfTranscensions"] = 2 },
		"timestamp":            func(s map[string]any) { s["transcensionTimestamp"] = 11 },
		"roster": func(s map[string]any) {
			s["heroCollection"].(map[string]any)["heroes"].(map[string]any)["1"].(map[string]any)["level"] = 1
		},
		"ancients": func(s map[string]any) {
			s["ancients"].(map[string]any)["ancients"].(map[string]any)["19"].(map[string]any)["level"] = 2
		},
		"wallet": func(s map[string]any) { s["rubies"] = 201 },
		"credit": func(s map[string]any) { s["heroSouls"] = "1007.25000000000000001" },
	} {
		t.Run(name, func(t *testing.T) {
			got, err := previewAfterExactQuickCredit(nil, before, completeQAExport(t, true, edit), "7", options)
			if err == nil || got.SaveHash != "" {
				t.Fatal("inconsistent evidence produced a plan", got, err)
			}
		})
	}
	for _, reward := range []string{"", "NaN", "7.1", "8", "1e999999"} {
		if _, err := previewAfterExactQuickCredit(nil, before, after, reward, options); err == nil {
			t.Fatal("invalid reward accepted", reward)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := previewAfterExactQuickCredit(ctx, before, after, "7", options); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled comparison", err)
	}
}

func TestQuickRewardWalletPrecision(t *testing.T) {
	for _, tc := range []struct {
		before, reward, after, discarded, diff, residual string
	}{
		{"2", "42500289255561", "4.2500289255561e13", "startingBalance", "-2", "0"},
		{"9", "1e10", "10000000009", "", "0", "0"},
		{"9", "1e11", "100000000000", "startingBalance", "-9", "0"},
		{"10", "1e11", "100000000010", "", "0", "0"},
		{"0.25", "1e10", "10000000001", "startingBalance", "0.75", "1"},
		{"0", "1e13", "10000000000000", "", "0", "0"},
		{"1e11", "7", "100000000000", "reward", "-7", "0"},
		{"1e900", "2e911", "2e911", "startingBalance", "-1e+900", "0"},
	} {
		t.Run(tc.before+"+"+tc.reward, func(t *testing.T) {
			pair := func(paid bool, wallet string) []byte {
				return completeQAExport(t, paid, func(s map[string]any) {
					s["readPatchNumber"], s["heroSouls"] = SteamBuild, wallet
				})
			}
			out, err := CompareOfferOutcome(t.Context(), pair(false, tc.before), pair(true, tc.after), 0, QuickAscensionRubyCost)
			if err != nil {
				t.Fatal(err)
			}
			gain, blocker := out.HeroSoulsDelta, out.QuickPlanBlocker
			out.CompareQuickReward(tc.reward)
			if w := out.QuickWallet; w == nil || w.Discarded != tc.discarded || w.AfterMinusEstimate != tc.residual ||
				out.CreditMinusEstimate != tc.diff || out.HeroSoulsDelta != gain || out.QuickPlanBlocker != blocker {
				t.Fatalf("wallet %v, credit minus estimate %s", w, out.CreditMinusEstimate)
			}
		})
	}
}

func TestSteamQuickDiscardRequiresMatchingScale(t *testing.T) {
	saved := func(paid bool) []byte {
		return completeQAExport(t, paid, func(s map[string]any) {
			s["readPatchNumber"], s["heroSouls"] = SteamBuild, "1e11"
		})
	}
	o, err := CompareOfferOutcome(t.Context(), saved(false), saved(true), 0, QuickAscensionRubyCost)
	if err != nil || o.HeroSoulsDelta != "0" || o.QuickPlanBlocker == "" || o.SteamRewardCandidate("7") != "7" {
		t.Fatal(o, err)
	}
	for _, s := range []string{"6", "0", "10", "1e11", "1e-2", "invalid"} {
		if got := o.SteamRewardCandidate(s); got != "" {
			t.Fatal("accepted inconsistent receipt", s, got)
		}
	}
}

func TestExactQuickCreditReplanModelRequiresVerifiedBuild(t *testing.T) {
	steam := func(s map[string]any) { s["readPatchNumber"] = SteamBuild }
	before, after := completeQAExport(t, false, steam), completeQAExport(t, true, steam)
	got, err := previewAfterExactQuickCredit(t.Context(), before, after, "7", ancientcalc.BuildOptions{Reserve: "10%"})
	if err == nil || err.Error() != "unsupported Quick Ascension build for replanning" || got.SaveHash != "" {
		t.Fatal("expected the exact-credit model to reject the build", got, err)
	}
}

// previewAfterExactQuickCredit exercises replanning against an exact native
// reward from the same run. The ordinary receipt preview compares displayed
// amounts and handles Steam's wallet rounding separately.
func previewAfterExactQuickCredit(ctx context.Context, before, after []byte, exactReward string, options ancientcalc.BuildOptions) (ancientcalc.BuildPlan, error) {
	var empty ancientcalc.BuildPlan
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if _, err := ancientcalc.Value(exactReward); err != nil {
		return empty, errors.New("exact Quick Ascension reward required")
	}
	reward, ok := new(big.Rat).SetString(exactReward)
	if !ok || !validQuickCredit(reward) {
		return empty, errors.New("invalid Quick Ascension reward")
	}
	observed, err := CompareOfferOutcome(ctx, before, after, 0, QuickAscensionRubyCost)
	if err != nil {
		return empty, err
	}
	if observed.Build != QuickAscensionBuild {
		return empty, errors.New("unsupported Quick Ascension build for replanning")
	}
	if observed.QuickPlanBlocker != "" {
		return empty, errors.New(observed.QuickPlanBlocker)
	}
	credited, ok := new(big.Rat).SetString(observed.HeroSoulsDelta)
	if !ok || credited.Cmp(reward) != 0 {
		return empty, errors.New("Quick Ascension Hero Soul credit mismatch")
	}
	plan, err := ancientcalc.CalculateBuild(ctx, after, options)
	if err != nil {
		return empty, err
	}
	return plan, nil
}
