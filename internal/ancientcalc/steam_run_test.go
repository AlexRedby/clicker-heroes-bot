package ancientcalc

import (
	"strconv"
	"testing"
)

// Steam counts Quick Ascension but keeps the live run open. The next
// ordinary Ascension starts record 3 directly after record 1.
func steamRunFixture(t *testing.T, afterReset bool, edit func(map[string]any)) []byte {
	t.Helper()
	return receiptFixture(t, false, func(s map[string]any) {
		s["readPatchNumber"] = "1.0e12-5684"
		record := func(id, start, end int) map[string]any {
			return map[string]any{"id": id, "transcensionId": 8, "startTime": start, "endTime": end, "highestZoneEver": 300, "heroSoulsEnd": "10"}
		}
		live := record(1, 2000, 2000)
		rows := map[string]any{"0": record(0, 1000, 2000)}
		s["numAscensionsThisTranscension"], s["numWorldResets"] = 2, 104
		if afterReset {
			s["numAscensionsThisTranscension"], s["numWorldResets"] = 3, 105
			rows["1"] = record(1, 2000, 3000)
			live = record(3, 3000, 3000)
		}
		rows[strconv.Itoa(live["id"].(int))] = live
		s["stats"] = map[string]any{"currentAscension": live, "currentTranscension": map[string]any{"id": 8, "ascensions": rows}}
		if edit != nil {
			edit(s)
		}
	})
}

func TestSteamQuickAscensionKeepsOrdinaryRunFacts(t *testing.T) {
	for _, tc := range []struct {
		reset                bool
		id, count, completed int
	}{{false, 1, 2, 1}, {true, 3, 3, 2}} {
		data := steamRunFixture(t, tc.reset, nil)
		a, err := ReadAscensionState(t.Context(), data)
		if err != nil || a.CurrentAscensionID == nil || *a.CurrentAscensionID != tc.id || a.AscensionsThisTranscension != tc.count || a.PendingHeroSouls == "" {
			t.Fatal("ordinary run", err)
		}
		s, err := ReadTranscensionState(t.Context(), data)
		if err != nil || s.CurrentAscensionID == nil || *s.CurrentAscensionID != tc.id || s.AscensionsThisTranscension != tc.count {
			t.Fatal("cycle", err)
		}
		if err := s.ValidateProgression(nil); err != nil {
			t.Fatal("valid progress requires no caller context", err)
		}
		if _, err := MissingActiveAncients(t.Context(), s, 1, false); (err == nil) != tc.reset {
			t.Fatal("restoration requires a real reset after Quick Ascension", err)
		}
		p, err := PreviewTranscension(t.Context(), data)
		if err != nil || !p.History.Available || p.History.CompletedAscensions != tc.completed || len(p.History.LastCompleted) != tc.completed || p.History.LastCompleted[tc.completed-1].ID != tc.completed-1 || p.Ascensions != tc.count {
			t.Fatal("closed runs", err, p.History)
		}
	}
}

func TestSteamQuickAncientBudgetContinuity(t *testing.T) {
	read := func(change func(map[string]any)) AscensionState {
		t.Helper()
		s, err := ReadAscensionState(t.Context(), steamRunFixture(t, false, func(raw map[string]any) {
			raw["heroSouls"] = "42500289255561"
			if change != nil {
				change(raw)
			}
		}))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	initial := read(nil)
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
		same   bool
	}{
		{"free progress", func(s map[string]any) {
			s["currentZoneHeight"], s["primalSouls"], s["heroSouls"] = 50, "1e80", "4.2500289255561e13"
		}, true},
		{"new credit with unchanged wallet", func(s map[string]any) { s["numWorldResets"], s["numAscensionsThisTranscension"] = 105, 3 }, false},
		{"different wallet", func(s map[string]any) { s["heroSouls"] = "42500289255560" }, false},
		{"different profile", func(s map[string]any) { s["uniqueId"] = "other-profile" }, false},
		{"different live record", func(s map[string]any) {
			live := s["stats"].(map[string]any)["currentAscension"].(map[string]any)
			live["startTime"], live["endTime"] = 3000, 3000
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := read(tc.change)
			if initial.SameAncientBudget(next) != tc.same {
				t.Fatal("incorrect allocation continuity")
			}
		})
	}
}

func TestSteamQuickAscensionRequiresMatchingRun(t *testing.T) {
	for _, change := range []string{"wrong cycle", "missing run", "different start", "newer record", "future ID", "unverified build"} {
		t.Run(change, func(t *testing.T) {
			data := steamRunFixture(t, false, func(s map[string]any) {
				stats := s["stats"].(map[string]any)
				live := stats["currentAscension"].(map[string]any)
				rows := stats["currentTranscension"].(map[string]any)["ascensions"].(map[string]any)
				switch change {
				case "wrong cycle":
					live["transcensionId"] = 9
				case "missing run":
					delete(rows, "1")
				case "different start":
					rows["1"] = map[string]any{"id": 1, "transcensionId": 8, "startTime": 1999, "endTime": 1999}
				case "newer record":
					rows["2"] = map[string]any{"id": 2, "transcensionId": 8, "startTime": 3000, "endTime": 3000}
				case "future ID":
					live["id"] = 3
				case "unverified build":
					s["readPatchNumber"] = "1.0e12-6144"
				}
			})
			if _, err := ReadAscensionState(t.Context(), data); err == nil {
				t.Error("accepted contradictory Ascension evidence")
			}
			if _, err := ReadTranscensionState(t.Context(), data); err == nil {
				t.Error("accepted contradictory restoration evidence")
			}
			if _, err := PreviewTranscension(t.Context(), data); err == nil {
				t.Error("accepted contradictory history")
			}
		})
	}
}

func TestSteamHistoryStillRequiresAnUnbrokenTimeline(t *testing.T) {
	for _, change := range []string{"unknown finish", "missing first run", "unobserved interval", "time reversal", "missing live row", "unverified build"} {
		t.Run(change, func(t *testing.T) {
			data := steamRunFixture(t, true, func(s map[string]any) {
				rows := s["stats"].(map[string]any)["currentTranscension"].(map[string]any)["ascensions"].(map[string]any)
				prior := rows["1"].(map[string]any)
				switch change {
				case "unknown finish":
					delete(prior, "endTime")
				case "missing first run":
					delete(rows, "0")
				case "unobserved interval":
					prior["endTime"] = 2999
				case "time reversal":
					prior["startTime"] = 3100
				case "missing live row":
					delete(rows, "3")
				case "unverified build":
					s["readPatchNumber"] = "1.0e12-6144"
				}
			})
			p, err := PreviewTranscension(t.Context(), data)
			if err != nil || p.History.Available {
				t.Fatal("expected incomplete history", err, p.History)
			}
		})
	}
}
