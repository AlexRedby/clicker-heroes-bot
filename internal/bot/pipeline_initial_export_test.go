package bot

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
)

func initialSetupSave(t *testing.T, ownedAncients bool, roster json.RawMessage) []byte {
	t.Helper()
	var catalog []struct {
		ID       int
		Upgrades []struct{ ID int }
	}
	data, err := os.ReadFile("../ancientcalc/assets/gild-heroes.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	heroes, upgrades := map[string]any{}, map[string]bool{}
	for _, hero := range catalog {
		heroes[fmt.Sprint(hero.ID)] = map[string]any{"id": hero.ID, "uid": hero.ID, "level": 1000, "epicLevel": 0, "locked": false}
		for _, upgrade := range hero.Upgrades {
			upgrades[fmt.Sprint(upgrade.ID)] = true
		}
	}
	payload := map[string]any{
		"heroSouls": "160", "heroSoulsSacrificed": 0, "highestFinishedZonePersist": "42",
		"ancientSoulsTotal": 1, "numWorldResets": 3, "transcendent": true,
		"ancients":       map[string]any{"ancients": map[string]any{"19": map[string]any{"level": "1", "spentHeroSouls": "1"}}},
		"outsiders":      map[string]any{"outsiders": map[string]any{"1": map[string]any{"level": "0"}}},
		"heroCollection": map[string]any{"heroes": heroes}, "upgrades": upgrades,
	}
	if !ownedAncients {
		payload["ancients"] = map[string]any{"ancients": map[string]any{}}
	}
	if roster != nil {
		payload["mercenaries"] = map[string]any{"mercenaries": roster}
	}
	data, err = json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(base64.StdEncoding.EncodeToString(data))
}

func TestInitialFreshExportPrecedesReadySetupAndIsReused(t *testing.T) {
	testInitialExport(t, false)
}

func TestAncientHandoffResumesAfterExplorer(t *testing.T) {
	testInitialExport(t, true)
}

func testInitialExport(t *testing.T, pauseAfterSave bool) {
	t.Helper()
	ctx := context.Background()
	screen := loadTestImage(t, "../../testdata/hero-startup-zero.png")
	heroes, menu := screen, exportFixture(t, "save-menu.png", screen.Bounds().Dx())
	dir := t.TempDir()
	old := filepath.Join(dir, "clickerHeroSave-old.txt")
	if err := os.WriteFile(old, []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	data := initialSetupSave(t, true, nil)
	window := "game"
	var steps []exportStep
	interrupted := false
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{
		context: recognizedGame, window: func() string { return window }, heroes: noStartupOCR(t),
	}, pipelineOptions{heroes: true, export: &saveExportOptions{dir: dir, reserve: "1%", skillRate: 1, planOutput: filepath.Join(dir, "plan.json")}, fishInterval: time.Second})
	p.input.capture = func() (image.Image, error) { return screen, nil }
	p.input.focus = func(got string) error { window, screen = got, menu; return nil }
	p.input.click = func(image.Point) error {
		steps = append(steps, p.export.step)
		switch p.export.step {
		case exportOpenMenu:
			screen = menu
		case exportSave:
			if err := os.WriteFile(filepath.Join(dir, "clickerHeroSave-new.txt"), data, 0600); err != nil {
				return err
			}
			window, screen = "!outside-game", image.NewRGBA(heroes.Bounds())
		case exportCloseMenu:
			screen = heroes
		default:
			t.Fatal("unexpected initial export click", p.export.step)
		}
		return nil
	}
	jobs := make([]chan analysisJob, analysisCount)
	for i := range jobs {
		jobs[i] = make(chan analysisJob, 1)
	}
	now := time.Now()
	for i := 0; i < 24 && !p.startupExported; i++ {
		now = now.Add(time.Second)
		p.nextCapture = time.Time{}
		if err := p.capture(ctx, now, jobs); err != nil {
			t.Fatal(err)
		}
		for kind, ch := range jobs {
			if analysisKind(kind) != fishAnalysis && analysisKind(kind) != exportAnalysis && len(ch) != 0 {
				t.Fatal("setup ran before fresh initial export", kind)
			}
		}
		p.plan(now)
		if a, ok := p.nextAction(now); ok {
			if a.kind != handleExport {
				t.Fatal("input escaped initial export", a.kind)
			}
			acted, err := p.execute(ctx, a)
			if err != nil || !acted {
				t.Fatal("initial export input", err, acted)
			}
			p.actionCompleted(actionResult{action: a, acted: true}, now)
			if pauseAfterSave && !interrupted && a.export.step == exportSave {
				interrupted = true
				p.controls.toggle()
				p.reset(p.controls.snapshot())
				if err := os.Rename(filepath.Join(dir, "clickerHeroSave-new.txt"), filepath.Join(dir, "clickerHeroSave-paused.txt")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "clickerHeroSave-manual.txt"), initialSetupSave(t, false, nil), 0600); err != nil {
					t.Fatal(err)
				}
				p.controls.toggle()
				p.reset(p.controls.snapshot())
			}
		}
		select {
		case job := <-jobs[exportAnalysis]:
			if job.export.purpose != exportInitial {
				t.Fatal("initial purpose lost")
			}
			out := p.analyze(ctx, exportAnalysis, job)
			if out.err != nil || out.export.heroErr != nil || out.export.startupPlan == nil || out.export.startupPlan.NeedsLevels {
				t.Fatal("ready save did not establish setup", out.err, out.export.heroErr)
			}
			if err := p.accept(ctx, out, now); err != nil {
				t.Fatal(err)
			}
		default:
		}
	}
	plan := p.ancient.plan
	if !p.startupExported || !p.startupSkillsReady || p.startup != startupUpgrades || plan == nil || p.controls.isPaused() {
		t.Fatal("fresh ready snapshot was not installed", p.startup)
	}
	want := []exportStep{exportOpenMenu, exportSave, exportCloseMenu}
	if pauseAfterSave {
		want = append(want, want...)
		for _, file := range []string{"clickerHeroSave-paused.txt", "clickerHeroSave-manual.txt"} {
			if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
				t.Fatal("touched a file from before resuming", err)
			}
		}
	}
	if !slices.Equal(steps, want) {
		t.Fatal("unexpected Save sequence", steps)
	}
	p.plan(now.Add(time.Second))
	p.plan(now.Add(2 * time.Second))
	if p.startup != noStartup || p.export.requested || p.export.active || p.ancient.plan != plan || !p.startupExported {
		t.Fatal("ready setup requested an extra export")
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("initial export removed old save", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "clickerHeroSave-new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("generated save not cleaned", err)
	}
}

func TestAncientHandoffRefreshFailure(t *testing.T) {
	for _, step := range []exportStep{exportOpenMenu, exportReadFile} {
		f := testPipelineFrame()
		f.context.mercenaries = true
		p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{monster: true, monsterPoint: image.Pt(75, 50), export: &saveExportOptions{dir: t.TempDir()}})
		p.frame, p.layout, p.export.requested = f, f.layout, false
		p.ancient.refresh = true
		if p.planAncients(f.at) || p.export.requested || !p.ancient.refresh {
			t.Fatal("took control of an unrelated tab")
		}
		p.frame.context.mercenaries, p.frame.context.heroes = false, true
		if !p.planAncients(f.at) || !p.export.requested {
			t.Fatal("missing refresh attempt")
		}
		p.export.step = step
		p.exportFailed(errors.New("simulated failed refresh"))
		p.frame.at = f.at.Add(time.Minute)
		p.plan(p.frame.at)
		if a, ok := p.nextAction(p.frame.at); p.export.requested || p.ancient.plan != nil || p.controls.isPaused() || !ok || a.kind != clickMonster {
			t.Fatal("failed refresh stalled gameplay", step, p.export.requested, a.kind, ok)
		}
	}
}

func TestAncientHandoffPause(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		phase                  startupPhase
		manual, started, empty bool
	}{
		{name: "during setup", phase: startupProgression},
		{name: "after setup"},
		{name: "explicit file", manual: true},
		{name: "already started", started: true},
		{name: "empty plan", empty: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := &ancientPlan{}
			if !tc.empty {
				plan.Rows = []ancientcalc.Purchase{{Name: "Juggernaut"}}
			}
			opts := pipelineOptions{ancientPlan: plan, heroes: tc.phase != noStartup}
			if !tc.manual {
				opts.export = &saveExportOptions{dir: t.TempDir()}
			}
			p := newGamePipeline(&pauseControl{paused: true}, heroInput{}, pipelineReaders{}, opts)
			p.controls.toggle()
			p.reset(p.controls.snapshot())
			if p.ancient.plan != plan {
				t.Fatal("first F8 discarded the supplied plan")
			}
			p.export.requested = false
			p.frame = testPipelineFrame()
			p.frame.context.heroes = true
			p.startup, p.startupCheck, p.startupExported, p.startupPassive = tc.phase, false, true, true
			p.reset(p.generation)
			p.ancient.active, p.ancient.started = tc.started, tc.started
			if p.ancient.plan != plan {
				t.Fatal("a layout change should not revoke the plan")
			}
			p.controls.toggle()
			p.controls.toggle()
			p.reset(p.controls.snapshot())
			p.frame.generation, p.frame.layout = p.generation, p.layout
			if tc.phase != noStartup {
				if p.export.requested || !p.planStartup(p.frame.at) || p.startup != noStartup {
					t.Fatal("refresh blocked the end of hero setup")
				}
			}
			p.plan(p.frame.at)
			if _, queued := p.queue[handleAncient]; queued || p.ancient.active {
				t.Fatal("stale purchase escaped after F8")
			}
			if tc.started || tc.empty || tc.manual {
				if p.export.requested || tc.started && !p.ancient.blocked || tc.manual && p.ancient.plan != nil && !p.ancient.blocked {
					t.Fatal("replayed a closed or manual batch")
				}
			} else if !p.export.requested || p.ancient.plan != nil {
				t.Fatal("expected a fresh allocation without replaying the old plan")
			}
		})
	}
}

func TestAncientHandoffWindowChanges(t *testing.T) {
	f := testPipelineFrame()
	f.context.heroes = true
	for _, tc := range []struct {
		name, window   string
		owned, revoked bool
	}{
		{"ordinary tab", "game", false, false},
		{"Explorer after Save", "!outside-game", true, false},
		{"outside game", "!outside-game", false, true},
		{"different game window", "other", false, true},
		{"different window during Save", "other", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { return f.image, nil }}, pipelineReaders{
				context: func(image.Image) (gameContext, error) {
					return gameContext{known: true, ancients: true, bounds: f.context.bounds}, nil
				},
				window: func() string { return tc.window },
			}, pipelineOptions{export: &saveExportOptions{dir: t.TempDir()}})
			p.frame, p.layout = f, f.layout
			p.export = saveExporter{requested: tc.owned, active: tc.owned, window: f.context.window, step: exportRestoreGame}
			if tc.owned {
				p.export.before = exportSnapshot{}
			}
			p.ancient.plan = &ancientPlan{Plan: ancientcalc.Plan{Rows: []ancientcalc.Purchase{{Name: "Bhaal"}}}}
			jobs := make([]chan analysisJob, analysisCount)
			for i := range jobs {
				jobs[i] = make(chan analysisJob, 1)
			}
			if err := p.capture(t.Context(), f.at, jobs); err != nil {
				t.Fatal(err)
			}
			if (p.ancient.plan == nil) != tc.revoked || p.ancient.refresh != tc.revoked {
				t.Fatal("wrong wallet invalidation on focus change")
			}
			if tc.owned && ((p.export.before == nil) != tc.revoked || !p.export.requested) {
				t.Fatal("lost the expected Save or retained a different window's baseline")
			}
		})
	}
}

func TestAncientHandoffInterruptedSave(t *testing.T) {
	for _, late := range []bool{false, true} {
		p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{export: &saveExportOptions{dir: t.TempDir()}})
		f := testPipelineFrame()
		f.context.heroes = true
		p.frame, p.layout, p.startup = f, f.layout, startupSave
		p.export = saveExporter{requested: true, active: true, purpose: exportInitial, step: exportSave, window: f.context.window}
		a := gameAction{kind: handleExport, frame: f, export: &exportCommand{step: exportSave, window: f.context.window, before: exportSnapshot{}}}
		if !late {
			p.export.sent(a, f.at)
		}
		p.controls.toggle()
		p.controls.toggle()
		p.reset(p.controls.snapshot())
		if late {
			p.rememberCompletedSave(actionResult{action: a, acted: true})
		}
		if p.export.before == nil || p.export.step != exportCloseMenu {
			t.Fatal("lost the owned settings menu")
		}
		p.frame.generation, p.frame.layout = p.generation, p.layout
		if !p.planExport(f.at) || p.export.before != nil || p.export.step != exportOpenMenu || !p.export.requested || p.export.purpose != exportInitial || p.export.active {
			t.Fatal("pre-pause files could still be consumed", late, p.export.step)
		}
	}
}

func TestInitialExportWaitsForCompleteHeroSaveWithoutAncients(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "clickerHeroSave-new.txt")
	if err := os.WriteFile(path, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	data := initialSetupSave(t, false, nil)
	written := make(chan error, 1)
	go func() {
		time.Sleep(450 * time.Millisecond)
		written <- os.WriteFile(path, data, 0600)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := readExport(exportJob{ctx: ctx, purpose: exportInitial, before: make(exportSnapshot), options: saveExportOptions{dir: dir, reserve: "1%", skillRate: 1}})
	if writeErr := <-written; writeErr != nil {
		t.Fatal(writeErr)
	}
	if err != nil || result.startupPlan == nil || result.heroErr != nil || result.startupPlan.NeedsLevels || result.plan != nil || result.ancientErr == nil {
		t.Fatal("fresh hero setup depended on Ancient ownership", err, result.heroErr, result.ancientErr)
	}
}

func TestMercenaryStartupAfterNotificationCleared(t *testing.T) {
	heroes := startupFrame(t, "../../testdata/hero-startup-zero.png")
	heroes.context.window = "game"
	locked := loadTestImage(t, "../../testdata/hero-post-transcension-start.png")
	if mercenaryNotification(heroes.image) {
		t.Fatal("fixture must have a normal unselected tab")
	}
	for _, tc := range []struct {
		name    string
		enabled bool
		roster  string
		want    bool
	}{
		{"seen reward", true, `{"1":{"hasUpdate":false},"2":{"hasUpdate":true,"updateChecked":true}}`, true},
		{"flag off", false, `{"1":{"hasUpdate":true}}`, false},
		{"no update", true, `{"1":{"hasUpdate":false,"updateChecked":true}}`, false},
		{"unknown format", true, `{"1":{"hasUpdate":"yes"}}`, false},
		{"empty roster", true, `{}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			dir := t.TempDir()
			data := initialSetupSave(t, false, json.RawMessage(tc.roster))
			if err := os.WriteFile(filepath.Join(dir, "clickerHeroSave-start.txt"), data, 0600); err != nil {
				t.Fatal(err)
			}
			opts := &saveExportOptions{dir: dir, reserve: "1%", skillRate: 1}
			result, err := readExport(exportJob{ctx: ctx, purpose: exportInitial, before: make(exportSnapshot), options: *opts})
			if err != nil || result.heroErr != nil || result.startupPlan == nil {
				t.Fatal("optional roster broke hero setup", err, result.heroErr)
			}
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{mercenaries: readMercenaryObservation}, pipelineOptions{heroes: true, mercenaries: tc.enabled, export: opts, fishInterval: time.Second})
			f := heroes
			p.frame, p.startup, p.startupCheck = f, startupSave, false
			p.export = saveExporter{active: true, requested: true, purpose: exportInitial, step: exportReadFile, jobFrame: f.id, window: f.context.window}
			if err := p.accept(ctx, observation{kind: exportAnalysis, frame: f, export: result}, f.at); err != nil {
				t.Fatal(err)
			}
			// A tab transition or pause can interrupt startup before either observation.
			p.reset(p.generation)
			p.nextMonster = f.at.Add(time.Minute)
			p.plan(f.at.Add(time.Second))
			p.plan(f.at.Add(2 * time.Second))
			if p.startup != noStartup || p.export.requested {
				t.Fatal("roster inspection delayed startup or requested another export")
			}
			sample := func(screen image.Image) (gameAction, bool) {
				t.Helper()
				f.id++
				f.at = f.at.Add(2 * time.Second)
				f.image, f.layout, f.generation = screen, p.layout, p.generation
				p.frame = f
				out := p.analyze(ctx, mercenaryAnalysis, analysisJob{frame: f})
				if out.err != nil {
					t.Fatal(out.err)
				}
				if err := p.accept(ctx, out, f.at); err != nil {
					t.Fatal(err)
				}
				p.plan(f.at)
				a, ok := p.nextAction(f.at)
				if ok && (a.kind != handleMercenary || a.mercenary.step != openMercenaries) {
					t.Fatalf("unexpected input %v", a.kind)
				}
				return a, ok
			}
			f.context.window = "other-game"
			for range 2 {
				if _, ok := sample(heroes.image); ok {
					t.Fatal("the inspection crossed game windows")
				}
			}
			f.context.window = heroes.context.window
			for _, im := range []image.Image{locked, locked, heroes.image} {
				if _, ok := sample(im); ok {
					t.Fatal("missing or unconfirmed tab opened")
				}
			}
			a, ok := sample(heroes.image)
			if ok != tc.want {
				t.Fatalf("planned roster visit=%v, want %v", ok, tc.want)
			}
			if !ok {
				return
			}
			changed := f
			changed.image = locked
			if mercenaryActionStable(a, changed) {
				t.Fatal("a missing tab passed final validation")
			}
			// Pause before the acknowledgement of an already submitted click.
			p.controls.toggle()
			p.acknowledgeInput(ctx, actionResult{action: a, acted: true}, f.at)
			p.reset(p.controls.snapshot())
			p.controls.toggle()
			p.reset(p.controls.snapshot())
			if p.mercenary.pending != nil || p.export.requested {
				t.Fatal("pause reactivated the old visit or export")
			}
			for range 2 {
				if _, ok := sample(heroes.image); ok {
					t.Fatal("already submitted inspection repeated")
				}
			}
		})
	}
}

func TestSavedReadySetupUsesOnlyOptionalFreeFooterClicker(t *testing.T) {
	requireAncientOCR(t)
	for _, available := range []int{0, 1} {
		t.Run(fmt.Sprint(available), func(t *testing.T) {
			f := startupFrame(t, "../../testdata/hero-startup-zero.png")
			f.context.window = "game"
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{heroes: noStartupOCR(t)}, pipelineOptions{heroes: true, autoClickers: true, export: &saveExportOptions{}})
			p.frame, p.layout, p.startup, p.startupCheck = f, f.layout, startupSave, false
			p.export = saveExporter{active: true, requested: true, purpose: exportInitial, step: exportReadFile, jobFrame: f.id, window: f.context.window}
			if err := p.accept(context.Background(), observation{kind: exportAnalysis, frame: f, export: exportResult{startupPlan: &ancientcalc.StartupPlan{PassiveReady: true}}}, f.at); err != nil {
				t.Fatal(err)
			}
			f.id++
			f.at = f.at.Add(time.Second)
			p.frame = f
			if available > 0 {
				out := p.analyze(context.Background(), heroAnalysis, analysisJob{frame: f, startup: startupUpgrades})
				if err := p.accept(context.Background(), out, f.at); err != nil {
					t.Fatal(err)
				}
			}
			p.state[autoClickerAnalysis] = observation{frame: f, clickerPool: autoClickerPool{known: true, available: available, total: 3}}
			p.plan(f.at)
			if _, ok := p.queue[buyHeroUpgrades]; ok {
				t.Fatal("saved purchased upgrades caused a bulk purchase")
			}
			if available == 0 {
				if p.startup != startupProgression || len(p.queue) != 0 {
					t.Fatal("occupied clickers caused another setup pass")
				}
			} else {
				a, ok := p.nextAction(f.at)
				if !ok || a.kind != placeOwnedClicker || a.clicker.target != autoClickerUpgrades {
					t.Fatal("last free clicker lost its footer target", a.kind, ok)
				}
			}
		})
	}
}

func TestInitialSaveF8RetainsPurposeAndRejectsOldPlan(t *testing.T) {
	f := startupFrame(t, "../../testdata/hero-startup-zero.png")
	f.context.window = "game"
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true, export: &saveExportOptions{dir: t.TempDir()}})
	p.frame, p.layout, p.startup, p.startupCheck = f, f.layout, startupSave, false
	ctx, cancel := context.WithCancel(context.Background())
	p.export = saveExporter{active: true, requested: true, purpose: exportInitial, step: exportReadFile, jobFrame: f.id, window: f.context.window, cancel: cancel}
	p.controls.toggle()
	p.reset(p.controls.snapshot())
	if ctx.Err() == nil || p.export.purpose != exportInitial || !p.export.requested || p.startup != startupSave {
		t.Fatal("F8 lost initial export ownership or purpose")
	}
	p.controls.toggle()
	p.reset(p.controls.snapshot())
	if err := p.accept(context.Background(), observation{kind: exportAnalysis, frame: f, export: exportResult{startupPlan: &ancientcalc.StartupPlan{PassiveReady: true}}}, f.at); err != nil {
		t.Fatal(err)
	}
	if p.startup != startupSave || p.startupExported {
		t.Fatal("stale initial export skipped setup after F8")
	}
	f.layout, f.generation = p.layout, p.generation
	p.frame = f
	p.plan(f.at)
	a, ok := p.nextAction(f.at)
	if !ok || a.kind != handleExport || a.export.step != exportOpenMenu {
		t.Fatal("F8 did not restart the owned initial export", a.kind, ok)
	}
	p.frame.context.modal = unknownGiftModal
	p.enqueue(a, f.at)
	if _, ok := p.nextAction(f.at); ok {
		t.Fatal("initial export input reached a covering modal")
	}
}

func TestInitialExportRoutesSupportedPartialAndUnknownSetup(t *testing.T) {
	requireAncientOCR(t)
	for _, tc := range []struct {
		name    string
		setup   *ancientcalc.StartupPlan
		heroErr error
		phase   startupPhase
	}{
		{"levels needed", &ancientcalc.StartupPlan{PassiveReady: true, NeedsLevels: true}, nil, startupHeroes},
		{"unbought skill", &ancientcalc.StartupPlan{PassiveReady: true, MissingUpgrades: []int{1}}, nil, startupUpgrades},
		{"no passive hero", &ancientcalc.StartupPlan{}, nil, startupHeroes},
		{"unknown roster", nil, ancientcalc.ErrHeroSetupUnsupported, startupHeroes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startupFrame(t, "../../testdata/hero-startup-zero.png")
			f.context.window = "game"
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{heroes: noStartupOCR(t)}, pipelineOptions{heroes: true, export: &saveExportOptions{planOutput: filepath.Join(t.TempDir(), "plan.json")}})
			p.frame, p.layout, p.startup, p.startupCheck = f, f.layout, startupSave, false
			p.export = saveExporter{active: true, requested: true, purpose: exportInitial, step: exportReadFile, jobFrame: f.id, window: f.context.window}
			if err := p.accept(context.Background(), observation{kind: exportAnalysis, frame: f, export: exportResult{startupPlan: tc.setup, heroErr: tc.heroErr, ancientErr: errors.New("no owned Ancients")}}, f.at); err != nil {
				t.Fatal(err)
			}
			if p.startup != tc.phase || !p.startupExported || p.ancient.plan != nil || p.controls.isPaused() {
				t.Fatal("wrong initial route", p.startup)
			}
			f.id++
			f.at = f.at.Add(time.Second)
			p.frame = f
			out := p.analyze(context.Background(), heroAnalysis, analysisJob{frame: f, startup: p.startup, sweep: startupSweep{bottom: true}})
			if err := p.accept(context.Background(), out, f.at); err != nil {
				t.Fatal(err)
			}
			p.plan(f.at)
			a, ok := p.nextAction(f.at)
			want := buyHero
			if tc.phase == startupUpgrades {
				want = buyHeroUpgrades
			}
			if !ok || a.kind != want {
				t.Fatal("partial setup input", a.kind, ok)
			}
		})
	}
}

func TestAscensionInvalidatesInitialSetupSnapshot(t *testing.T) {
	t.Chdir(t.TempDir())
	f := testPipelineFrame()
	f.context.heroes = true
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true, progression: true, export: &saveExportOptions{}})
	p.frame, p.layout, p.startupCheck = f, f.layout, false
	p.export.requested = false
	p.startupExported, p.startupSkillsReady = true, true
	p.ancient = ancientPlanner{plan: &ancientPlan{}, finished: true}
	p.ascension = ascensionPlanner{active: true, step: waitAscensionReset, lastInputFrame: f.id - 1}
	if err := p.accept(context.Background(), observation{kind: ascensionAnalysis, frame: f, ascension: ascensionObservation{frame: f, zone: 1}}, f.at); err != nil {
		t.Fatal(err)
	}
	if p.startup != startupHeroes || p.startupExported || p.startupSkillsReady || p.export.purpose == exportInitial || p.export.requested || p.ancient.plan != nil {
		t.Fatal("Ascension reused the initial hero/Ancient snapshot")
	}
}
