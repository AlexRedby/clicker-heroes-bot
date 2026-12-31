package bot

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/planfile"
)

func quickAncientSave(t *testing.T, edit func(map[string]any)) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(string(initialSetupSave(t, true, nil)))
	if err != nil {
		t.Fatal(err)
	}
	var s map[string]any
	if err = json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	s["readPatchNumber"], s["version"], s["uniqueId"] = ancientcalc.SteamBuild, 7, "test-profile"
	s["numberOfTranscensions"], s["numAscensionsThisTranscension"] = 1, 2
	s["transcensionTimestamp"], s["timelapses"] = 1000, 0
	s["totalHeroLevels"], s["primalSouls"], s["currentZoneHeight"] = 1000, "10", 40
	s["heroSouls"] = "9.8765432101237e13"
	run := map[string]any{"id": 1, "transcensionId": 1, "startTime": 2000, "endTime": 2000}
	s["stats"] = map[string]any{"currentAscension": run, "currentTranscension": map[string]any{"id": 1, "ascensions": map[string]any{"1": run}}}
	if edit != nil {
		edit(s)
	}
	data, err = json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(base64.StdEncoding.EncodeToString(data))
}

func startQuickAncients(t *testing.T, initial []byte) *gamePipeline {
	t.Helper()
	dir := t.TempDir()
	options := &saveExportOptions{dir: dir, reserve: "10%", skillRate: 1, planOutput: filepath.Join(dir, "plan.json")}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{export: options})
	p.frame = startupFrame(t, "../../testdata/hero-startup-zero.png")
	p.frame.context.window = "game"
	p.frame.layout, p.layout = 1, 1
	result, err := (exportJob{ctx: t.Context(), options: *options, purpose: exportInitial}).readFacts(ancientcalc.DecodeSave(t.Context(), initial), filepath.Join(dir, "initial.txt"))
	if err != nil || result.plan == nil {
		t.Fatal("missing initial plan", err, result.ancientErr)
	}
	p.export.purpose = exportInitial
	if ok, err := p.consumeExport(t.Context(), result, p.frame, p.frame.at); err != nil || !ok {
		t.Fatal("initial save", err)
	}
	p.startup = noStartup
	return p
}

func quickAncientPipeline(t *testing.T, initial []byte) *gamePipeline {
	t.Helper()
	p := startQuickAncients(t, initial)
	p.plan(p.frame.at)
	if !p.export.requested || p.export.purpose != exportAllocationRefresh || p.ancient.plan != nil || p.ancient.started {
		t.Fatal("the first purchase used the startup wallet without a fresh export")
	}
	if a, ok := p.nextAction(p.frame.at); !ok || a.kind != handleExport || a.export.step != exportOpenMenu {
		t.Fatal("expected to open settings before the first purchase", a.kind, ok)
	}
	if _, err := os.Stat(p.options.export.planOutput); !os.IsNotExist(err) {
		t.Fatal("unverified credit produced a plan file", err)
	}
	return p
}

func readQuickAncientRefresh(t *testing.T, p *gamePipeline, data []byte) string {
	t.Helper()
	opt := *p.options.export
	before, err := snapshotExports(opt.dir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(opt.dir, fmt.Sprintf("clickerHeroSave-verify-%d.txt", p.frame.id))
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	p.frame.id++
	p.frame.at = p.frame.at.Add(time.Second)
	p.export.active, p.export.step, p.export.jobFrame, p.export.window = true, exportReadFile, p.frame.id, p.frame.context.window
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	result, err := readExport(exportJob{ctx: ctx, options: opt, before: before, purpose: p.export.purpose})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.accept(t.Context(), observation{kind: exportAnalysis, frame: p.frame, export: result}, p.frame.at); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestQuickAncientBatchUsesVerifiedExport(t *testing.T) {
	p := quickAncientPipeline(t, quickAncientSave(t, nil))
	updated := quickAncientSave(t, func(s map[string]any) {
		s["heroSouls"], s["currentZoneHeight"], s["primalSouls"] = "98765432101237", 41, "1e80"
		s["ancients"].(map[string]any)["ancients"].(map[string]any)["19"].(map[string]any)["level"] = "2"
	})
	path := readQuickAncientRefresh(t, p, updated)
	plan := p.ancient.plan
	if p.export.requested || plan == nil || !plan.RequiresQuickVerification() || len(plan.Rows) == 0 || plan.Rows[0].Current != "2" {
		t.Fatal("verified batch did not use the refreshed roster")
	}
	data, err := os.ReadFile(p.options.export.planOutput)
	if err != nil {
		t.Fatal(err)
	}
	var report planfile.Ancients
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if report.SaveHash != ancientcalc.DecodeSave(t.Context(), updated).SaveHash() || !slices.Equal(report.Rows, plan.Rows) {
		t.Fatal("saved report does not match the verified export and purchase batch")
	}
	reserve, err := ancientBudgetValue(plan.Reserve)
	if err != nil || reserve.RatString() != "98765432101237/10" {
		t.Fatal("lost spending floor", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("accepted generated verification was not cleaned up", err)
	}
	p.plan(p.frame.at)
	if a, ok := p.nextAction(p.frame.at); !ok || a.kind != handleAncient || a.ancient.step != visitAncients || p.export.requested {
		t.Fatal("fresh result did not release a single batch", a.kind, ok)
	}
}

func TestQuickAncientRejectsChangedExport(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(map[string]any)
	}{
		{"different wallet", func(s map[string]any) { s["heroSouls"] = "98765432101236" }},
		{"another credit", func(s map[string]any) { s["numWorldResets"], s["numAscensionsThisTranscension"] = 4, 3 }},
		{"different profile", func(s map[string]any) { s["uniqueId"] = "other-profile" }},
		{"different cycle", func(s map[string]any) { s["transcensionTimestamp"] = 1500 }},
		{"different start", func(s map[string]any) {
			r := s["stats"].(map[string]any)["currentAscension"].(map[string]any)
			r["startTime"], r["endTime"] = 2100, 2100
		}},
		{"another Timelapse", func(s map[string]any) { s["timelapses"] = 1 }},
		{"no live record", func(s map[string]any) { delete(s, "stats") }},
		{"unreadable counter", func(s map[string]any) { delete(s, "timelapses") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := quickAncientPipeline(t, quickAncientSave(t, nil))
			path := readQuickAncientRefresh(t, p, quickAncientSave(t, tc.edit))
			if p.export.requested || p.ancient.plan != nil || p.ancient.refresh || p.controls.isPaused() || p.planAncients(p.frame.at) {
				t.Fatal("unconfirmed batch remained actionable or stopped play")
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatal("rejected export was removed", err)
			}
			if _, err := os.Stat(p.options.export.planOutput); !os.IsNotExist(err) {
				t.Fatal("rejected export produced a plan file", err)
			}
		})
	}
}

func TestQuickAncientManualPreviewOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "save.txt")
	if err := os.WriteFile(path, quickAncientSave(t, nil), 0600); err != nil {
		t.Fatal(err)
	}
	preview, err := parseTestCommand("-mode", "ancients-plan", "-save", path, "-ancient-plan-out", filepath.Join(t.TempDir(), "preview.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := preview.execute(t.Context(), io.Discard); err != nil {
		t.Fatal("preview was blocked", err)
	}
	cmd, err := parseTestCommand("-mode", "run", "-ancients-save", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, batch, err := cmd.prepareRun(t.Context(), io.Discard); err == nil || batch != nil || !strings.Contains(err.Error(), "-export-dir") {
		t.Fatal("manual post-credit batch lacks a fresh save", err)
	}
}

func TestQuickAncientInterruption(t *testing.T) {
	for _, stage := range []string{"during verification", "before first purchase", "report write failed"} {
		t.Run(stage, func(t *testing.T) {
			initial := quickAncientSave(t, nil)
			p := quickAncientPipeline(t, initial)
			switch stage {
			case "before first purchase":
				readQuickAncientRefresh(t, p, initial)
				if p.ancient.plan == nil {
					t.Fatal("unchanged wallet rejected")
				}
			case "report write failed":
				output := p.options.export.planOutput
				p.options.export.planOutput = t.TempDir()
				path := readQuickAncientRefresh(t, p, initial)
				p.options.export.planOutput = output
				if !p.controls.isPaused() || p.ancient.plan != nil || p.ancient.quickCredit == nil {
					t.Fatal("failed report did not suspend the credited batch")
				}
				if data, err := os.ReadFile(path); err != nil || string(data) != string(initial) {
					t.Fatal("failed report did not preserve the verification export", err)
				}
			default:
				p.export.step, p.export.jobFrame = exportReadFile, p.frame.id
			}
			old := p.frame
			if stage != "report write failed" {
				p.controls.toggle()
			}
			p.controls.toggle()
			p.reset(p.controls.snapshot())
			p.frame.generation, p.frame.layout = p.generation, p.layout
			p.frame.id++
			p.frame.at = p.frame.at.Add(time.Second)
			p.plan(p.frame.at)
			if err := p.accept(t.Context(), observation{kind: exportAnalysis, frame: old, err: context.Canceled}, p.frame.at); err != nil {
				t.Fatal(err)
			}
			if !p.export.requested || p.export.purpose != exportAllocationRefresh || p.ancient.quickCredit == nil || p.ancient.plan != nil {
				t.Fatal("pause did not revoke queued work and request a fresh verification")
			}
			changed := quickAncientSave(t, func(s map[string]any) { s["heroSouls"] = "98765432101236" })
			readQuickAncientRefresh(t, p, changed)
			p.plan(p.frame.at)
			if p.ancient.plan != nil || p.ancient.quickCredit != nil || p.export.requested || p.ancient.refresh || p.controls.isPaused() {
				t.Fatal("pause lost the original credit or started a verification loop")
			}
		})
	}
}

func TestQuickAncientNoRedundantRefresh(t *testing.T) {
	for _, tc := range []struct {
		name         string
		edit         func(map[string]any)
		wantPurchase bool
	}{
		{"ordinary Steam run", func(s map[string]any) { s["numAscensionsThisTranscension"] = 1 }, true},
		{"empty plan", func(s map[string]any) { s["heroSouls"] = "0" }, false},
		{"unidentified wallet", func(s map[string]any) { delete(s, "uniqueId") }, false},
		{"missing counter", func(s map[string]any) { delete(s, "timelapses") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := startQuickAncients(t, quickAncientSave(t, tc.edit))
			p.plan(p.frame.at)
			_, queued := p.queue[handleAncient]
			if p.export.requested || p.ancient.refresh || queued != tc.wantPurchase || p.controls.isPaused() {
				t.Fatalf("unexpected allocation: export=%t purchase=%t", p.export.requested, queued)
			}
		})
	}
}

func TestQuickAncientCaptureLoss(t *testing.T) {
	for _, started := range []bool{false, true} {
		initial := quickAncientSave(t, nil)
		p := quickAncientPipeline(t, initial)
		readQuickAncientRefresh(t, p, initial)
		if started {
			p.plan(p.frame.at)
		}
		p.captureFailed(p.frame.at)
		if started {
			if !p.ancient.blocked || p.ancient.refresh {
				t.Fatal("interrupted batch can replay")
			}
		} else if p.ancient.plan != nil || !p.ancient.refresh || p.ancient.quickCredit == nil {
			t.Fatal("lost capture left a verified wallet ready for use")
		}
	}
}

func TestQuickAncientManualShopInvalidatesOrdinaryPlan(t *testing.T) {
	p := startQuickAncients(t, quickAncientSave(t, func(s map[string]any) { s["numAscensionsThisTranscension"] = 1 }))
	c, err := recognizedGame(rubyShopFrame(t))
	if err != nil || !c.overlayOpen() {
		t.Fatal("missing shop", err)
	}
	c.window = p.frame.context.window
	if c.bounds != p.frame.context.bounds {
		t.Fatal("expected same display")
	}
	p.options.timelapse = &timelapseRun{check: &timelapseCheck{visit: &timelapseOfferVisit{}}}
	p.changeScreen(c, p.frame.at)
	if p.ancient.plan == nil || p.ancient.refresh {
		t.Fatal("bot's read-only offer check discarded the plan")
	}
	heroes := p.frame.context
	p.frame.context = c
	p.changeScreen(heroes, p.frame.at)
	p.frame.context = heroes
	p.options.timelapse = nil
	p.changeScreen(c, p.frame.at)
	if p.ancient.plan != nil || !p.ancient.refresh {
		t.Fatal("ordinary plan survived a manual shop visit")
	}
}

func TestQuickAncientFailedReadContinuesPlay(t *testing.T) {
	p := quickAncientPipeline(t, quickAncientSave(t, nil))
	p.export.step, p.export.jobFrame = exportReadFile, p.frame.id
	if err := p.accept(t.Context(), observation{kind: exportAnalysis, frame: p.frame, err: context.DeadlineExceeded}, p.frame.at); err != nil {
		t.Fatal(err)
	}
	p.frame.at = p.frame.at.Add(time.Minute)
	p.plan(p.frame.at)
	if p.ancient.quickCredit != nil || p.ancient.plan != nil || p.export.requested || p.ancient.refresh || p.controls.isPaused() {
		t.Fatal("failed verification blocked play or left an actionable batch")
	}
}
