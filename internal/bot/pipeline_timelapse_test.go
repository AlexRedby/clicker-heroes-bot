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
	opt := &timelapseRun{}
	p := newGamePipeline(&pauseControl{generation: f.generation}, heroInput{}, pipelineReaders{autoClickers: readAutoClickerPool}, pipelineOptions{
		stats: true, timelapse: opt, progression: true, autoClickers: true, heroes: true, export: &saveExportOptions{skillRate: 1, reserve: "1%", planOutput: filepath.Join(dir, "plan.json")},
	})
	p.returnRate = activeReturnRate{zones: 120, elapsed: time.Minute}
	p.frame, p.layout, p.generation = f, f.layout, f.generation
	p.export.active, p.export.step, p.export.jobFrame, p.export.window, p.export.purpose = true, exportReadFile, f.id, f.context.window, exportInitial
	now := time.Now()
	hash := fmt.Sprintf("%x", sha256.Sum256(data))
	// Use a normal initial export without a ready Active allocation.
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	decoded := ancientcalc.DecodeSave(ctx, data)
	r, err := finishExport(exportJob{ctx: ctx, timelapse: true, before: exportSnapshot{}}, &exportFile{path: path, info: info, data: data}, decoded, exportResult{at: now, ascension: &ancientcalc.AscensionState{SaveHash: hash, CapitalKnown: true}})
	if err != nil || r.forecast == nil || r.forecast.err != nil {
		t.Fatal(err, r.forecast)
	}
	assertPendingExport(t, r, path)
	if err := p.accept(ctx, observation{kind: exportAnalysis, frame: f, export: r}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("owned export not cleaned", err)
	}
	if opt.check == nil || len(p.reads.jobs[timelapseAnalysis]) != 1 || p.save.ascension != r.ascension || p.export.requested {
		t.Fatal("forecast did not use only the shared export")
	}
	job := <-p.reads.jobs[timelapseAnalysis]
	if job.forecast.save != decoded || opt.check.save != decoded || job.frame.image != nil || job.forecast.rate != 7200 || job.forecast.build.Reserve != "1%" {
		t.Fatal("worker retained image or lost options")
	}
	out := p.analyze(ctx, timelapseAnalysis, job)
	if out.err != nil || out.forecast.Estimate == nil || out.forecast.Estimate.SecondsSaved <= 0 {
		t.Fatal("expected current offer", out.err)
	}
	p.startup = noStartup // The shop visit must wait until ordinary play.
	p.scheduleClickerRead(now)
	if len(p.reads.jobs[autoClickerAnalysis]) == 0 {
		t.Fatal("no pre-visit pool read")
	}
	oldPool := <-p.reads.jobs[autoClickerAnalysis]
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
	p.scheduleClickerRead(f.at)
	if len(p.reads.jobs[autoClickerAnalysis]) == 0 {
		t.Fatal("a pre-visit read blocked the fresh pool check")
	}
	fresh := <-p.reads.jobs[autoClickerAnalysis]
	late := observation{kind: autoClickerAnalysis, frame: oldPool.frame, readID: oldPool.readID, clickerPool: autoClickerPool{true, 0, 3}}
	if err := p.accept(ctx, late, f.at); err != nil || p.reads.latest[autoClickerAnalysis].clickerPool.known || p.reads.pending[autoClickerAnalysis] != fresh.readID {
		t.Fatal("late pre-visit pool changed the current reservation", err)
	}
	pool := p.analyze(ctx, autoClickerAnalysis, fresh)
	if pool.err != nil || pool.clickerPool != (autoClickerPool{true, 3, 3}) {
		t.Fatal(pool.err, pool.clickerPool)
	}
	if err := p.accept(ctx, pool, f.at); err != nil {
		t.Fatal(err)
	}
	if opt.check == nil || opt.check.visit == nil || opt.check.waitingForPool || !p.clickers.reserveIdle ||
		opt.check.visit.free != 3 || p.export.requested || p.ancient.plan != nil || p.metrics.captureSamples.Snapshot().Count != 0 || len(p.reads.jobs[timelapseAnalysis]) != 0 {
		t.Fatal("fresh pool did not enable the advisory visit")
	}
	p.cancelTimelapseCheck()
	p.planAutoClickers(f.at)
	if _, ok := p.queue[placeOwnedClicker]; !ok {
		t.Fatal("normal placement did not resume")
	}
}

func TestTimelapseCheckOwnsOnlyItsDecodedSave(t *testing.T) {
	f := testPipelineFrame()
	opt := &timelapseRun{budget: newTestRubyBudget(t, 0)}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{timelapse: opt, export: &saveExportOptions{}})
	p.frame, p.layout = f, f.layout
	save := ancientcalc.DecodeSave(t.Context(), steamOfferSave(t, 700))
	wallet, err := save.ReadRubyState(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	src := &timelapseSource{wallet: wallet, save: save}
	receipt := exportResult{at: f.at, forecast: src, ascension: &ancientcalc.AscensionState{SaveHash: "unrelated"}}
	assertRejected := func() {
		t.Helper()
		if p.acceptTimelapseSave(receipt, f, f.at) || opt.check != nil || opt.budget.ledger != nil || len(p.reads.jobs[timelapseAnalysis]) != 0 {
			t.Fatal("mismatched export updated the budget or scheduled a forecast")
		}
	}
	assertRejected()
	receipt.ascension.SaveHash = save.SaveHash()
	src.wallet.SaveHash = strings.Repeat("b", 64)
	assertRejected()
	src.wallet = wallet
	src.save = ancientcalc.DecodeSave(t.Context(), steamOfferSave(t, 701))
	assertRejected()
	src.save = save
	if !p.acceptTimelapseSave(receipt, f, f.at) || opt.budget.ledger == nil || opt.check == nil || opt.check.save != save || len(p.reads.jobs[timelapseAnalysis]) != 1 {
		t.Fatal("valid handoff did not share the decoded export")
	}
	p.reset(p.generation + 1)
	if opt.check != nil || len(p.reads.jobs[timelapseAnalysis]) != 0 {
		t.Fatal("paused forecast retained the pending save")
	}
}

func TestTimelapseRunReleasesAndRejectsLateResults(t *testing.T) {
	f := clickerPreparationFrame(t)
	f.context.window = "game"
	now := time.Now()
	for _, tc := range []string{"F8", "new export", "timeout", "window", "old save", "wrong wallet source", "ordinary", "failed forecast", "different wallet", "different HZE", "controlled reset", "no forecast"} {
		t.Run(tc, func(t *testing.T) {
			wallet := rubyBudgetState("1/4", 40)
			wallet.AutoClickers = 3
			wallet.Ancients = map[string]string{"32": "10"}
			preview := &timelapsePreview{Strategy: timelapse.Strategy{State: wallet, Hybrid: ancientcalc.BuildPlan{SaveHash: wallet.SaveHash}, Forecast: timelapse.Forecast{Rows: []timelapse.Row{{Hours: 8, Hero: "Tsuchi", Level: 1000, StartZone: 40, Zone: 24000, Rubies: 100}}}}}
			opt := &timelapseRun{check: &timelapseCheck{source: f, wallet: wallet, exportedAt: now, deadline: now.Add(30 * time.Second)}}
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{timelapse: opt, autoClickers: true})
			p.frame, p.generation, p.layout = f, f.generation, f.layout
			out := observation{kind: timelapseAnalysis, frame: f, forecast: preview}
			switch tc {
			case "old save":
				preview.Hybrid.SaveHash = "other"
			case "wrong wallet source":
				preview.State.SaveHash = "other"
			case "ordinary":
				preview.Forecast.Rows[0].Hours = 0
			case "failed forecast":
				out.err = errors.New("bad forecast")
			case "different HZE":
				preview.State.HighestZone++
			case "different wallet":
				preview.State.Rubies++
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
				p.expireTimelapseCheck(now.Add(31 * time.Second))
			case "window":
				p.frame.context.window = "other"
				p.expireTimelapseCheck(now)
			case "controlled reset":
				p.timelapseReset()
			}
			p.acceptTimelapseForecast(out, now)
			if opt.check != nil || p.clickers.reserveIdle || len(p.queue) > 0 || p.controls.isPaused() {
				t.Fatal("stale check held gameplay")
			}
		})
	}
}

func TestTimelapseOfferHoldsOnlyTheOriginalFloor(t *testing.T) {
	wallet := rubyBudgetState("1/4", 40)
	wallet.Build, wallet.AutoClickers = timelapse.QuickAscensionBuild, 3
	row := timelapse.Row{Hours: 8, StartZone: 40, Zone: 24000, Rubies: 100, Hero: "Tsuchi", Level: 4500}
	ui := rubyShopObservation{Dialog: "timelapse", Rubies: 1000, TimelapsePrices: map[int]int{8: 100}}
	preview := &timelapsePreview{Strategy: timelapse.Strategy{
		PreviewOnly: true, State: wallet, Forecast: timelapse.Forecast{Rows: []timelapse.Row{row}},
		Hybrid: ancientcalc.BuildPlan{Mode: ancientcalc.HybridBuild, SaveHash: "first"},
		Gilds: &ancientcalc.GildPlan{SaveHash: "first", Reserve: "500000.5", MoveGilds: 2, Eligible: true, Cost: "160", RequiredLevel: 4500,
			Target: ancientcalc.GildHero{ID: 41, Name: "Tsuchi", Level: 4500}, Heroes: []ancientcalc.GildHero{{ID: 41, Name: "Tsuchi", Level: 4500}}},
		GildEconomics: &timelapse.GildEconomics{BenefitKnown: true, BaselineKnown: true, WorthMoving: true, WithTransfer: &timelapse.GildScenario{Zones: 23960}},
	}}
	tl := &timelapseRun{}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{timelapse: tl, export: &saveExportOptions{reserve: "50%"}})
	f := testPipelineFrame()
	p.frame, p.layout, p.generation = f, f.layout, f.generation
	p.export.requested = false
	visit := func(free int, budgetErr error) *timelapse.HybridPreparation {
		t.Helper()
		tl.check = &timelapseCheck{wallet: wallet, budgetErr: budgetErr, visit: &timelapseOfferVisit{preview: preview, row: row, free: free}}
		p.finishTimelapseOffer(ui, "")
		if tl.check != nil || p.export.requested || p.ancient.active || p.gildMoving || len(p.queue) != 0 || p.controls.isPaused() {
			t.Fatal("advisory step held the pipeline or issued input")
		}
		return preview.HybridPreparation
	}
	for _, count := range []int{-1, 0, 1} {
		if got := visit(count, nil); got == nil || got.Next != "verify_clickers" || got.Cost != "" || tl.hybridFloor != nil {
			t.Fatal(got)
		}
	}
	if got := visit(3, rubybudget.ErrPending); got == nil || got.Next != "continue_play" || got.Reason != rubybudget.ErrPending.Error() || tl.hybridFloor != nil {
		t.Fatal(got)
	}
	wallet.Build = timelapse.SteamBuild
	preview.State, preview.HeroRequirements = wallet, &timelapse.HeroRequirements{ReferenceOnly: true, TargetID: 41}
	if got := visit(3, nil); got == nil || got.Next != "continue_play" || got.Cost != "" || got.RefreshAfter || tl.hybridFloor != nil {
		t.Fatal("reference-only requirements changed the live reserve", got)
	}
	wallet.Build = timelapse.QuickAscensionBuild
	preview.State, preview.HeroRequirements = wallet, nil
	next := visit(3, nil)
	if next == nil || !next.ZoneVerified || next.Next != "move_gilds" || next.Cost != "160" || tl.hybridFloor == nil {
		t.Fatal(next)
	}
	save := ancientcalc.DecodeSave(t.Context(), steamOfferSave(t, 700))
	newJob := func(w ancientcalc.TimelapseState) *timelapseJob {
		t.Helper()
		f.id++
		p.frame = f
		w.SaveHash = save.SaveHash()
		p.acceptTimelapseSave(exportResult{at: f.at, forecast: &timelapseSource{wallet: w, save: save}}, f, f.at)
		if len(p.reads.jobs[timelapseAnalysis]) != 1 {
			t.Fatal("new save was not used for a fresh calculation")
		}
		return (<-p.reads.jobs[timelapseAnalysis]).forecast
	}
	if job := newJob(wallet); job.build.Reserve != "500000.5" || job.save != save || job.build.Mode != ancientcalc.HybridBuild || p.options.export.reserve != "50%" {
		t.Fatal(job)
	}
	other := wallet
	other.AscensionID = "1/5"
	if job := newJob(other); job.build.Reserve != "50%" || tl.hybridFloor != nil {
		t.Fatal("carried a stale floor across Ascensions")
	}
	visit(3, nil)
	p.timelapseReset()
	if tl.hybridFloor != nil {
		t.Fatal("reset retained a previous preparation")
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
	for _, j := range []exportJob{{}, {timelapse: true, purpose: exportPrestige}, {timelapse: true, purpose: exportGoals}, {timelapse: true, purpose: exportRelics}} {
		j.ctx = context.Background()
		r, err := finishExport(j, &exportFile{data: raw}, ancientcalc.DecodeSave(j.ctx, raw), exportResult{})
		if err != nil {
			t.Fatal(err)
		}
		if j.timelapse && (r.forecast == nil || r.forecast.err != nil || r.forecast.wallet.AscensionID != "2/1" || r.forecast.save != nil) {
			t.Fatal("post-reset wallet needs no forecast capital", r.forecast)
		}
		if !j.timelapse && r.forecast != nil {
			t.Fatal("default path changed")
		}
	}
}

func TestTimelapseExportWaitsForForecastWindow(t *testing.T) {
	f := testPipelineFrame()
	f.context.heroes = true
	opt := &timelapseRun{}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{timelapse: opt, export: &saveExportOptions{}})
	p.export.requested = false
	p.frame, p.layout = f, f.layout
	save := ancientcalc.DecodeSave(t.Context(), steamOfferSave(t, 700))
	source := func(zone int64) *timelapseSource {
		w := rubyBudgetState("1/1", zone)
		w.SaveHash = save.SaveHash()
		return &timelapseSource{wallet: w, save: save}
	}
	accept := func(zone int64, rows ...timelapse.Row) {
		t.Helper()
		src := source(zone)
		wallet := src.wallet
		p.acceptTimelapseSave(exportResult{at: f.at, forecast: src}, f, f.at)
		if len(p.reads.jobs[timelapseAnalysis]) != 1 {
			t.Fatal("a normal export did not refresh the forecast")
		}
		job := <-p.reads.jobs[timelapseAnalysis]
		preview := &timelapsePreview{Strategy: timelapse.Strategy{State: wallet, Hybrid: ancientcalc.BuildPlan{SaveHash: save.SaveHash()}, Forecast: timelapse.Forecast{Rows: rows}}}
		p.acceptTimelapseForecast(observation{frame: job.frame, forecast: preview}, f.at)
	}
	check := func(zone int, want bool) {
		t.Helper()
		p.reads.latest[progressionAnalysis] = observation{frame: f, progression: progressionState{Zone: zone}}
		if got := p.planTimelapseOfferExport(f.at); got != want || p.export.requested != want {
			t.Fatalf("dedicated export at zone %d = %t, want %t", zone, got, want)
		}
	}
	accept(40, timelapse.Row{StartZone: 40, Zone: 1000})
	f.at = f.at.Add(10 * time.Minute)
	check(2000, false)
	accept(2000, timelapse.Row{StartZone: 2000, Zone: 3000}, timelapse.Row{StartZone: 3000, Hours: 8})
	check(2999, false)
	check(3000, true)
	p.export = saveExporter{}
	f.at = f.at.Add(10 * time.Minute)
	p.acceptTimelapseSave(exportResult{at: f.at, forecast: source(3000)}, f, f.at)
	if len(p.reads.jobs[timelapseAnalysis]) != 1 {
		t.Fatal("failed to schedule forecast")
	}
	job := <-p.reads.jobs[timelapseAnalysis]
	p.acceptTimelapseForecast(observation{frame: job.frame, err: errors.New("no capital")}, f.at)
	check(3001, false)
	accept(3000, timelapse.Row{StartZone: 3000, Zone: 3001}, timelapse.Row{Hours: 8, StartZone: 3001})
	p.timelapseReset()
	f.at = f.at.Add(10 * time.Minute)
	check(3001, false)
}
