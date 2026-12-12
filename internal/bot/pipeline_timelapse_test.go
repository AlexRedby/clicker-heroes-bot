package bot

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/rubybudget"
	"clicker-heroes-bot/internal/timelapse"
)

func TestTimelapseRunOptions(t *testing.T) {
	if opt, err := configureTimelapse("run", false, 0, 0, 0); opt != nil || err != nil {
		t.Fatal(opt, err)
	}
	for _, tc := range []struct {
		mode                string
		enabled             bool
		total, reserve, cap uint64
		out                 string
	}{
		{"run", false, 50, 0, 0, ""},
		{"timelapse-plan", true, 0, 0, 0, ""},
		{"run", true, 0, 1, 0, ""},
		{"run", true, 10, 0, 11, ""},
		{"run", true, 10, 0, 1, "artifacts/ruby-budget.json"},
		{"run", true, 10, 0, 1, "artifacts/ruby-budget.json.lock"},
	} {
		if _, err := configureTimelapse(tc.mode, tc.enabled, tc.total, tc.reserve, tc.cap, tc.out); err == nil {
			t.Fatalf("accepted %+v", tc)
		}
	}
	opt, err := configureTimelapse("run", true, 0, 0, 0)
	if err != nil || opt == nil || opt.budget != nil {
		t.Fatal("preview opened a ledger", err)
	}
	if _, err := configureRun(pipelineOptions{timelapse: opt, fishInterval: time.Second}); err == nil {
		t.Fatal("missing progression")
	}
	opt, err = configureTimelapse("run", true, 100, 10, 0)
	if err != nil || opt.budget.config.PerAscensionCap != 100 || opt.budget.config.ProtectedBalance != 10 || opt.budget.ledger != nil {
		t.Fatal(opt, err)
	}
}

func TestTimelapseRunUsesSharedExportAndPool(t *testing.T) {
	ctx := context.Background()
	f := clickerPreparationFrame(t)
	f.context.window = "game"
	save := timelapseFixture(t)
	save["stats"] = map[string]any{"currentAscension": map[string]string{"heroSoulsStart": "1e400"}}
	save["ancients"].(map[string]any)["ancients"].(map[string]any)["32"] = map[string]any{"level": "100", "spentHeroSouls": "1"}
	raw, err := json.Marshal(save)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte(base64.StdEncoding.EncodeToString(raw))
	dir := t.TempDir()
	path := filepath.Join(dir, "clickerHeroSave.txt")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	opt := &timelapseRun{jobs: make(chan analysisJob, 1)}
	p := newGamePipeline(&pauseControl{generation: f.generation}, heroInput{}, pipelineReaders{autoClickers: readAutoClickerPool}, pipelineOptions{
		timelapse: opt, progression: true, autoClickers: true, heroes: true, export: &saveExportOptions{skillRate: 1, reserve: "1%", planOutput: filepath.Join(dir, "plan.json")},
	})
	p.metrics.returnRate = activeReturnRate{zones: 120, elapsed: time.Minute}
	p.frame, p.layout, p.generation = f, f.layout, f.generation
	p.export.active, p.export.step, p.export.jobFrame, p.export.window, p.export.initialSetup = true, exportReadFile, f.id, f.context.window, true
	now := time.Now()
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	// Use a normal initial export without a ready Active allocation.
	r, err := finishExport(exportJob{ctx: ctx, timelapse: true, before: exportSnapshot{}}, path, data, exportResult{at: now, ascension: &ancientcalc.AscensionState{SaveHash: hash, CapitalKnown: true}})
	if err != nil || r.forecast == nil || r.forecast.err != nil {
		t.Fatal(err, r.forecast)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("owned export not cleaned", err)
	}
	if err := p.accept(ctx, observation{kind: exportAnalysis, frame: f, export: r}, now); err != nil {
		t.Fatal(err)
	}
	if opt.check == nil || len(opt.jobs) != 1 || p.save.result.forecast != nil || p.export.requested {
		t.Fatal("forecast did not use only the shared export")
	}
	job := <-opt.jobs
	if job.frame.image != nil || job.forecast.rate != 7200 || job.forecast.build.Reserve != "1%" {
		t.Fatal("worker retained image or lost options")
	}
	out := p.analyze(ctx, timelapseAnalysis, job)
	if out.err != nil || out.forecast.Estimate == nil || out.forecast.Estimate.SecondsSaved <= 0 {
		t.Fatal("expected current offer", out.err)
	}
	p.queue[placeOwnedClicker] = gameAction{kind: placeOwnedClicker}
	p.queue[collectFish] = gameAction{kind: collectFish}
	if err := p.accept(ctx, out, now); err != nil {
		t.Fatal(err)
	}
	if _, queued := p.queue[placeOwnedClicker]; queued || !p.clickers.reserveIdle || len(p.queue) != 1 {
		t.Fatal("clicker hold failed or unrelated queue cleared")
	}
	p.checkTimelapsePool(observation{frame: f, clickerPool: autoClickerPool{true, 3, 3}}, now)
	if !p.clickers.reserveIdle {
		t.Fatal("old OCR accepted")
	}
	f.id++
	f.at = now.Add(time.Second)
	p.frame = f
	pool := p.analyze(ctx, autoClickerAnalysis, analysisJob{frame: f})
	if pool.err != nil || pool.clickerPool != (autoClickerPool{true, 3, 3}) {
		t.Fatal(pool.err, pool.clickerPool)
	}
	if err := p.accept(ctx, pool, f.at); err != nil {
		t.Fatal(err)
	}
	if opt.check != nil || p.clickers.reserveIdle || p.export.requested || p.ancient.plan != nil || len(p.queue) != 1 || p.metrics.captures != 0 || len(opt.jobs) != 0 {
		t.Fatal("preview took over Active play or scheduled more work")
	}
	p.planAutoClickers(f.at)
	if _, ok := p.queue[placeOwnedClicker]; !ok {
		t.Fatal("normal placement did not resume")
	}
}

func TestTimelapseRunReleasesAndRejectsLateResults(t *testing.T) {
	f := clickerPreparationFrame(t)
	f.context.window = "game"
	now := time.Now()
	for _, tc := range []string{"F8", "new export", "timeout", "window", "old save", "no idle Ancient", "ordinary", "unreadable", "failed forecast", "different wallet", "controlled reset", "insufficient rubies", "cap exceeded", "unresolved debit", "no forecast"} {
		t.Run(tc, func(t *testing.T) {
			wallet := rubyBudgetState("1/4", 40)
			wallet.AutoClickers = 3
			wallet.Ancients = map[string]string{"32": "10"}
			preview := &timelapsePreview{Strategy: timelapse.Strategy{State: wallet, Hybrid: ancientcalc.BuildPlan{SaveHash: "hash"}, Forecast: timelapse.Forecast{Rows: []timelapse.Row{{Hours: 8, Hero: "Tsuchi", Level: 1000, StartZone: 40, Zone: 24000, Rubies: 100}}}}}
			opt := &timelapseRun{check: &timelapseCheck{source: f, wallet: wallet, exportedAt: now, deadline: now.Add(30 * time.Second), saveHash: "hash"}}
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{timelapse: opt, autoClickers: true})
			p.frame, p.generation, p.layout = f, f.generation, f.layout
			out := observation{kind: timelapseAnalysis, frame: f, forecast: preview}
			switch tc {
			case "old save":
				preview.Hybrid.SaveHash = "other"
			case "no idle Ancient":
				preview.State.Ancients = nil
			case "ordinary":
				preview.Forecast.Rows[0].Hours = 0
			case "failed forecast":
				out.err = errors.New("bad forecast")
			case "different wallet":
				preview.State.Rubies++
			case "insufficient rubies":
				opt.check.wallet.Rubies, preview.State.Rubies = 99, 99
			case "cap exceeded":
				opt.budget = &rubyBudget{}
				opt.check.limits = rubybudget.Snapshot{Run: rubybudget.OrdinaryRun{Start: wallet.AscensionID, Current: wallet.AscensionID}, InitialAllowance: 1000, PerAscensionCap: 50}
			case "unresolved debit":
				opt.check.budgetErr = rubybudget.ErrPending
			case "no forecast":
				out.forecast = nil
			}
			p.acceptTimelapseForecast(out, now)
			switch tc {
			case "F8":
				p.reset(p.generation + 1)
			case "new export":
				p.export.requested = true
				p.expireTimelapseCheck(now)
			case "timeout":
				p.expireTimelapseCheck(now.Add(6 * time.Second))
			case "window":
				p.frame.context.window = "other"
				p.expireTimelapseCheck(now)
			case "controlled reset":
				p.timelapseReset()
			case "unreadable":
				fresh := f
				fresh.id++
				p.checkTimelapsePool(observation{frame: fresh, err: errors.New("OCR")}, now)
			}
			p.acceptTimelapseForecast(out, now)
			if opt.check != nil || p.clickers.reserveIdle || len(p.queue) > 0 || p.controls.isPaused() {
				t.Fatal("stale check held gameplay")
			}
		})
	}
}

func TestTimelapseRunBudgetFollowsOnlyOwnedReset(t *testing.T) {
	t.Chdir(t.TempDir())
	b := newTestRubyBudget(t, 200)
	b.config.PerAscensionCap = 100
	opt := &timelapseRun{budget: b}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{timelapse: opt, export: &saveExportOptions{}})
	p.export.requested = false
	p.frame = testPipelineFrame()
	p.frame.id, p.layout = 5, p.frame.layout
	now := time.Now()
	observe := func(id string, zone int64, at time.Time) {
		p.acceptTimelapseSave(exportResult{at: at, forecast: &timelapseSource{wallet: rubyBudgetState(id, zone)}}, p.frame, now)
	}
	observe("1/3", 40, now.Add(-time.Minute))
	if b.ledger != nil {
		t.Fatal("accepted stale balance")
	}
	observe("1/3", 40, now)
	observe("1/4", 45, now)
	s, err := b.ledger.Snapshot()
	if err != nil || s.Spent != 0 || s.Pending != nil || s.Run.Start != "1/3" || s.Run.Current != "1/4" {
		t.Fatal(s, err)
	}
	c := &timelapseCheck{limits: s, wallet: rubyBudgetState("1/4", 45)}
	if !strings.Contains(c.budgetStatus(101), rubybudget.ErrCap.Error()) || c.budgetStatus(100) != "within limits" {
		t.Fatal(c.budgetStatus(101))
	}
	p.ascension = ascensionPlanner{active: true, step: waitAscensionReset, lastInputFrame: 4}
	if err := p.accept(context.Background(), observation{kind: ascensionAnalysis, frame: p.frame, ascension: ascensionObservation{frame: p.frame, zone: 1}}, now); err != nil {
		t.Fatal(err)
	}
	observe("1/5", 3, now)
	s, err = b.ledger.Snapshot()
	if err != nil || s.Run.Start != "1/5" || s.Spent != 0 || s.Pending != nil || opt.resetZone != 0 {
		t.Fatal(s, err)
	}
}

func TestTimelapseExportOptInAndReceiptIsolation(t *testing.T) {
	raw := []byte(base64.StdEncoding.EncodeToString([]byte(`{"uniqueId":"synthetic","readPatchNumber":"1.0e12-6144","currentZoneHeight":1,"highestFinishedZonePersist":110,"numWorldResets":1,"numberOfTranscensions":2,"rubies":10,"autoclickers":0}`)))
	for _, j := range []exportJob{{}, {timelapse: true, prestigeOnly: true}, {timelapse: true, goalsOnly: true}, {timelapse: true, relicsOnly: true}} {
		j.ctx = context.Background()
		r, err := finishExport(j, "", raw, exportResult{})
		if err != nil {
			t.Fatal(err)
		}
		if j.timelapse && (r.forecast == nil || r.forecast.err != nil || r.forecast.wallet.AscensionID != "2/1" || r.forecast.data != nil) {
			t.Fatal("post-reset wallet needs no forecast capital", r.forecast)
		}
		if !j.timelapse && r.forecast != nil {
			t.Fatal("default path changed")
		}
	}
}
