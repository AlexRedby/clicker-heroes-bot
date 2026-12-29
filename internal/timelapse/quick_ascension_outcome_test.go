package timelapse

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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
	got, err := PreviewAfterQuickAscension(nil, before, after, "7", options)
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
			got, err := PreviewAfterQuickAscension(nil, before, completeQAExport(t, true, edit), "7", options)
			if err == nil || got.SaveHash != "" {
				t.Fatal("inconsistent evidence produced a plan", got, err)
			}
		})
	}
	for _, reward := range []string{"", "NaN", "7.1", "8", "1e999999"} {
		if _, err := PreviewAfterQuickAscension(nil, before, after, reward, options); err == nil {
			t.Fatal("invalid reward accepted", reward)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := PreviewAfterQuickAscension(ctx, before, after, "7", options); !errors.Is(err, context.Canceled) {
		t.Fatal("canceled comparison", err)
	}
}

func TestQuickAscensionSteamComparisonCannotReplan(t *testing.T) {
	steam := func(s map[string]any) { s["readPatchNumber"] = SteamBuild }
	before, after := qaExport(t, false, steam), qaExport(t, true, steam)
	got, err := PreviewAfterQuickAscension(t.Context(), before, after, "7", ancientcalc.BuildOptions{Reserve: "10%"})
	if err == nil || got.SaveHash != "" {
		t.Fatal("observations on an unverified build produced an Ancient plan")
	}
}
