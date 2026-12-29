package bot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
)

func relicEquipmentFixture() ancientcalc.RelicSnapshot {
	s := ancientcalc.RelicSnapshot{EquipmentSlots: 4, Ascensions: 3}
	for i := 1; i <= 4; i++ {
		kind, level := 2, "9999"
		if i == 1 {
			kind, level = 15, "100"
		}
		s.Items = append(s.Items, ancientcalc.Relic{UID: i, Slot: i, Level: "100", Rarity: 1, Bonuses: []ancientcalc.RelicBonus{{Type: kind, Level: level}}})
	}
	s.Items = append(s.Items, ancientcalc.Relic{UID: 99, Slot: 5, Level: "525", Rarity: 1, Bonuses: []ancientcalc.RelicBonus{{Type: 15, Level: "470"}, {Type: 17, Level: "4.23"}, {Type: 9, Level: "20"}, {Type: 21, Level: "1"}}},
		ancientcalc.Relic{UID: 100, Slot: 6, Level: "20", Rarity: 1, Bonuses: []ancientcalc.RelicBonus{{Type: 2, Level: "1"}}},
		ancientcalc.Relic{UID: 101, Slot: 7, Level: "20", Rarity: 2, Bonuses: []ancientcalc.RelicBonus{{Type: 3, Level: "1"}}})
	return s
}

func TestRelicEquipmentThroughSharedQueue(t *testing.T) {
	requireAncientOCR(t)
	ctx := context.Background()
	now := time.Now()
	screen := loadTestImage(t, "../../testdata/relic-inventory.png")
	clicks, drags, moves := 0, 0, 0
	input := heroInput{capture: func() (image.Image, error) { return screen, nil }, click: func(image.Point) error { clicks++; return nil }, move: func(image.Point) error { moves++; return nil }, drag: func(from, to image.Point) error {
		drags++
		if from != image.Pt(279, 852) || to != image.Pt(220, 597) {
			t.Fatalf("wrong drag %v -> %v", from, to)
		}
		return nil
	}}
	p := newGamePipeline(&pauseControl{}, input, pipelineReaders{context: recognizedGame}, pipelineOptions{progression: true, export: &saveExportOptions{}, fishInterval: time.Second})
	p.frame = gameFrame{id: 1, at: now, image: screen, context: gameContext{known: true, heroes: true, bounds: screen.Bounds(), window: "game"}}
	p.startRelics(now)
	p.export.requested = false
	if err := p.acceptRelicSave(&ancientcalc.RelicPreview{Snapshot: relicEquipmentFixture()}, now); err != nil {
		t.Fatal(err)
	}
	jobs := make([]chan analysisJob, analysisCount)
	for i := range jobs {
		jobs[i] = make(chan analysisJob, 1)
	}
	p.readers.window = func() string { return "game" }
	act := func(step relicStep) {
		t.Helper()
		now = now.Add(time.Second)
		p.settleUntil = time.Time{}
		p.plan(now)
		a, ok := p.nextAction(now)
		if !ok || a.kind != handleRelic || a.relic.step != step {
			t.Fatalf("action=%+v ok=%v want step=%v", a, ok, step)
		}
		acted, err := p.execute(ctx, a)
		if err != nil || !acted {
			t.Fatal("input rejected", acted, err)
		}
		p.actionCompleted(actionResult{action: a, acted: true}, now)
	}
	read := func(path string) {
		t.Helper()
		screen = loadTestImage(t, path)
		now = now.Add(time.Second)
		if err := p.capture(ctx, now, jobs); err != nil {
			t.Fatal(err)
		}
		select {
		case job := <-jobs[relicAnalysis]:
			if err := p.accept(ctx, p.analyze(ctx, relicAnalysis, job), now); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal("missing shared relic analysis")
		}
	}
	act(relicOpenTab)
	read("../../testdata/relic-inventory.png")
	act(relicHover)
	read("../../testdata/relic-tooltip.png")
	act(relicPark)
	read("../../testdata/relic-inventory.png")
	act(relicEquip)
	if drags != 1 || clicks != 1 || moves != 3 {
		t.Fatal("card was clicked or extra input", drags, clicks, moves)
	}
	if p.ascension.relicsChecked {
		t.Fatal("unverified drag authorized Ascension")
	}
	// The native input is modeled here; the final export proves whether it landed.
	after := p.relic.snapshot
	if err := p.acceptRelicSave(&ancientcalc.RelicPreview{Snapshot: after}, now); err == nil {
		t.Fatal("unexpected early export accepted")
	}
	p.relic.step = relicVerifyEquip
	p.progression.wallZone = 100
	if err := p.acceptRelicSave(&ancientcalc.RelicPreview{Snapshot: after}, now); err != nil {
		t.Fatal(err)
	}
	if p.relic.active || p.ascension.relicsChecked || p.progression.wallZone != 0 {
		t.Fatal("verified upgrade did not restart combat")
	}
}

func TestRelicEquipmentRejectsMissedDragAndAmbiguousTooltip(t *testing.T) {
	requireAncientOCR(t)
	now := time.Now()
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{progression: true})
	s := relicEquipmentFixture()
	p.relic = relicPlanner{active: true, step: relicAcquire}
	if err := p.acceptRelicSave(&ancientcalc.RelicPreview{Snapshot: s}, now); err != nil {
		t.Fatal(err)
	}
	p.relic.move = &ancientcalc.RelicSuggestion{UID: 99, Slot: 1, ReplaceUID: 1}
	p.relic.sent(gameAction{frame: gameFrame{id: 1}, relic: relicCommand{step: relicEquip}}, now)
	p.relic.step = relicVerifyEquip
	if err := p.acceptRelicSave(&ancientcalc.RelicPreview{Snapshot: s}, now); err == nil {
		t.Fatal("missed drag accepted")
	}
	p.relicFailed("missed drag", now)
	if p.controls.paused || p.ascension.relicsChecked || !now.Before(p.relic.nextCheck) {
		t.Fatal("failure paused play or released gate")
	}
	tooltip := loadTestImage(t, "../../testdata/relic-tooltip.png")
	f := gameFrame{image: tooltip, context: gameContext{relics: true}}
	out, err := readRelicObservation(context.Background(), f, &s, true)
	if err != nil || out.uid != 99 {
		t.Fatal("native tooltip", out.uid, err)
	}
	duplicate := s.Items[4]
	duplicate.UID = 102
	s.Items = append(s.Items, duplicate)
	if _, err := readRelicObservation(context.Background(), f, &s, true); err == nil {
		t.Fatal("duplicate identity accepted")
	}
	f.image = loadTestImage(t, "../../testdata/relic-upgrade.png")
	if _, err := readRelicObservation(context.Background(), f, &s, true); err == nil {
		t.Fatal("upgrade modal accepted as equipment")
	}
}

func TestRelicEquipmentUnknownMappingReturnsAndDefers(t *testing.T) {
	now := time.Now()
	s := relicEquipmentFixture()
	r := relicPlanner{active: true, step: relicInspect, snapshot: s}
	f := gameFrame{id: 2, image: loadTestImage(t, "../../testdata/relic-inventory.png")}
	ui := readRelicUI(f.image)
	if err := r.observe(relicObservation{frame: f, ui: ui}, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(ui.junk); i++ {
		r.step = relicHover
		if err := r.observe(relicObservation{frame: f}, errors.New("unknown")); err != nil {
			t.Fatal(err)
		}
		r.step = relicInspect
		err := r.observe(relicObservation{frame: f, ui: ui}, nil)
		if (i == len(ui.junk)-1) != (err != nil) {
			t.Fatal("scan was not bounded", i, err)
		}
	}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{progression: true})
	p.relic = r
	p.relicFailed("ambiguous mapping", now)
	p.frame = gameFrame{id: 3, context: gameContext{known: true, heroes: true}}
	p.planRelics(now)
	if p.relic.active || p.controls.paused || p.ascension.relicsChecked || !now.Before(p.ascension.nextCheck) {
		t.Fatal("unknown inventory didn't continue ordinary play with a gate")
	}
}

func TestRelicEquipmentNoCandidateHoversAndPauseRevokes(t *testing.T) {
	for _, fixture := range []string{"inventory", "empty"} {
		t.Run(fixture, func(t *testing.T) {
			now := time.Now()
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{})
			s := relicEquipmentFixture()
			if fixture == "empty" {
				s.Items = s.Items[:4]
			} else {
				for i := 4; i < len(s.Items); i++ {
					s.Items[i].Bonuses = nil
				}
			}
			original := append([]ancientcalc.Relic(nil), s.Items...)
			screen := loadTestImage(t, "../../testdata/relic-"+fixture+".png")
			p.frame = gameFrame{id: 1, image: screen, context: gameContext{known: true, heroes: true, window: "game", bounds: screen.Bounds()}}
			p.relic = relicPlanner{active: true, step: relicAcquire, deadline: now.Add(time.Minute), window: "game"}
			if err := p.acceptRelicSave(&ancientcalc.RelicPreview{Snapshot: s}, now); err != nil {
				t.Fatal(err)
			}
			p.planRelics(now)
			a := p.queue[handleRelic]
			if !p.relic.active || p.ascension.relicsChecked || a.relic.step != relicOpenTab {
				t.Fatal("no candidate did not request notification acknowledgement")
			}
			p.relic.sent(a, now)
			delete(p.queue, handleRelic)
			p.frame.id++
			p.planRelics(now)
			if !p.relic.active || p.relic.step != relicOpenTab || p.ascension.relicsChecked {
				t.Fatal("missed tab click completed the visit")
			}
			delete(p.queue, handleRelic)
			p.frame.id++
			p.frame.context.heroes, p.frame.context.relics = false, true
			p.planRelics(now)
			ui := readRelicUI(screen)
			points := append([]image.Point(nil), ui.junk...)
			for i, present := range ui.equipment {
				if present {
					points = append(points, relicEquipmentPoint(screen, i+1))
				}
			}
			moved := image.Point{}
			p.input.move = func(point image.Point) error { moved = point; return nil }
			p.input.click = func(image.Point) error { t.Fatal("acknowledgement clicked instead of hovering"); return nil }
			for _, point := range points {
				now = now.Add(time.Second)
				p.frame.id++
				p.planRelics(now)
				a = p.queue[handleRelic]
				if a.relic.step != relicAcknowledge || a.point != point || p.export.requested {
					t.Fatal("missing item acknowledgement", a, point)
				}
				acted, err := p.execute(context.Background(), a)
				if err != nil || !acted || moved != point {
					t.Fatal("hover input failed", acted, err, moved)
				}
				p.relic.sent(a, now)
				delete(p.queue, handleRelic)
				p.frame.id++
				p.planRelics(now.Add(100 * time.Millisecond))
				if len(p.queue) != 0 {
					t.Fatal("hover did not allow time for the game to acknowledge the item")
				}
				p.frame.image = loadTestImage(t, "../../testdata/relic-tooltip.png")
			}
			now = now.Add(time.Second)
			p.frame.id++
			p.planRelics(now)
			p.planRelics(now)
			a = p.queue[handleRelic]
			if a.relic.step != relicReturn || p.relic.verifyNeeded || p.export.requested {
				t.Fatal("no-change visit requested inventory analysis or another export")
			}
			p.relic.sent(a, now)
			delete(p.queue, handleRelic)
			p.frame.id++
			p.frame.context.heroes, p.frame.context.relics = true, false
			p.planRelics(now)
			if p.relic.active || !p.ascension.relicsChecked || len(p.queue) != 0 {
				t.Fatal("notification visit did not finish on Heroes")
			}
			p.relic = relicPlanner{active: true, snapshot: s, step: relicEquip}
			p.queue[handleRelic] = gameAction{kind: handleRelic}
			p.reset(p.generation + 1)
			if p.relic.active || p.ascension.relicsChecked || len(p.queue) != 0 {
				t.Fatal("pause retained equipment ownership")
			}
			if !reflect.DeepEqual(s.Items, original) {
				t.Fatal("save snapshot mutated")
			}

		})
	}
}

func TestRelicEquipmentInitialSavePrecedesStartupAndCachedAncients(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	screen := loadTestImage(t, "../../testdata/hero-economy-x1.png")
	c := gameContext{known: true, heroes: true, window: "game", bounds: screen.Bounds()}
	p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { return screen, nil }}, pipelineReaders{context: func(image.Image) (gameContext, error) { return c, nil }}, pipelineOptions{heroes: true, progression: true, export: &saveExportOptions{planOutput: filepath.Join(t.TempDir(), "plan.json")}, fishInterval: time.Second})
	p.startupCheck, p.startup = false, startupSave
	p.frame = gameFrame{id: 2, image: screen, context: c, at: now}
	p.export = saveExporter{requested: true, active: true, purpose: exportInitial, step: exportReadFile, jobFrame: 2, window: "game"}
	plan := &ancientPlan{Plan: ancientcalc.Plan{Rows: []ancientcalc.Purchase{{Name: "Atman"}}}}
	if err := p.accept(ctx, observation{kind: exportAnalysis, frame: p.frame, export: exportResult{plan: plan, relics: &ancientcalc.RelicPreview{Snapshot: relicEquipmentFixture()}}}, now); err != nil {
		t.Fatal(err)
	}
	if !p.relic.active || p.export.requested || p.ancient.plan != plan || p.ascension.relicsChecked {
		t.Fatal("initial snapshot was lost or requested twice")
	}
	p.plan(now.Add(time.Second))
	a, ok := p.nextAction(now.Add(time.Second))
	if !ok || a.kind != handleRelic || a.relic.step != relicOpenTab {
		t.Fatal("startup/Ancient plan blocked initial relic input", a, ok)
	}
	screen = loadTestImage(t, "../../testdata/relic-inventory.png")
	c.heroes, c.relics, c.bounds = false, true, screen.Bounds()
	p.relic.step, p.relic.lastInput = relicInspect, p.frame.id
	jobs := make([]chan analysisJob, analysisCount)
	for i := range jobs {
		jobs[i] = make(chan analysisJob, 1)
	}
	if err := p.capture(ctx, now.Add(2*time.Second), jobs); err != nil {
		t.Fatal(err)
	}
	if len(jobs[relicAnalysis]) != 1 || len(jobs[heroAnalysis]) != 0 {
		t.Fatal("startup took capture ownership from relics")
	}
	// Outcome export also owns input/read scheduling before unfinished startup.
	c.heroes, c.relics = true, false
	p.relic.step = relicVerifyEquip
	p.export = saveExporter{requested: true, purpose: exportRelics}
	p.frame.context = c
	p.plan(now.Add(3 * time.Second))
	a, ok = p.nextAction(now.Add(3 * time.Second))
	if !ok || a.kind != handleExport {
		t.Fatal("cached Ancient plan blocked batch outcome export", a, ok)
	}
	p.export.step, p.export.jobFrame, p.export.deadline = exportReadFile, 0, now.Add(time.Minute)
	if err := p.capture(ctx, now.Add(4*time.Second), jobs); err != nil {
		t.Fatal(err)
	}
	if len(jobs[exportAnalysis]) != 1 {
		t.Fatal("startup blocked fresh outcome read")
	}
}

func TestInitialRelicSaveSkipsEmptyJunkAndKeepsEquipmentAndSalvage(t *testing.T) {
	for _, tc := range []struct {
		name                   string
		junk, useful, tradeoff bool
		step                   relicStep
	}{
		{name: "equipped only"},
		{name: "useful junk", junk: true, useful: true, step: relicHover},
		{name: "dominated junk", junk: true, step: relicOpenSalvage},
		{name: "tradeoff junk", junk: true, tradeoff: true, step: relicAcknowledge},
		{name: "empty inventory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			s := relicEquipmentFixture()
			s.AncientLevels, s.OutsiderLevels = map[int]string{}, map[int]string{}
			for i := range s.Items {
				level := "1"
				if i < 4 {
					level = "10"
				}
				s.Items[i].Bonuses = []ancientcalc.RelicBonus{{Type: 2, AncientID: 19, Level: level}}
			}
			if tc.useful || tc.tradeoff {
				s.Items[4].Slot = 0
				s.Items[4].Bonuses[0].Level = "100"
			}
			if tc.tradeoff {
				s.AncientLevels[19] = "1e40"
			}
			if !tc.junk {
				s.Items = s.Items[:4]
			}
			if tc.name == "empty inventory" {
				s.Items = nil
			}
			screen := loadTestImage(t, "../../testdata/relic-inventory.png")
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{progression: true, export: &saveExportOptions{planOutput: filepath.Join(t.TempDir(), "plan.json")}})
			p.startupCheck, p.startup = false, startupSave
			p.ascension.relicsChecked = true
			p.frame = gameFrame{id: 2, at: now, image: screen, context: gameContext{known: true, heroes: true, window: "game", bounds: screen.Bounds()}}
			p.export = saveExporter{requested: true, active: true, purpose: exportInitial, step: exportReadFile, jobFrame: 2, window: "game"}
			if err := p.accept(context.Background(), observation{kind: exportAnalysis, frame: p.frame, export: exportResult{relics: &ancientcalc.RelicPreview{Snapshot: s}}}, now); err != nil {
				t.Fatal(err)
			}
			if p.relic.active != tc.junk || p.export.requested || p.ascension.relicsChecked {
				t.Fatal("wrong startup visit decision", p.relic.active, p.export.requested, p.ascension.relicsChecked)
			}
			if !tc.junk {
				if p.planRelics(now) || len(p.queue) != 0 {
					t.Fatal("empty junk emitted relic input")
				}
				p.relic.notice = true
				p.save.relicsDirty = true
				p.planRelics(now)
				if !p.relic.active || !p.export.requested || p.export.purpose != exportRelics {
					t.Fatal("startup skip suppressed a later notification check")
				}
				return
			}
			if p.relic.step != relicOpenTab {
				t.Fatal("pending junk did not open Relics")
			}
			p.relic.step = relicInspect
			p.frame.context.heroes, p.frame.context.relics = false, true
			if err := p.relic.observe(relicObservation{frame: p.frame, ui: readRelicUI(screen)}, nil); err != nil {
				t.Fatal(err)
			}
			if p.relic.step != tc.step {
				t.Fatal("save policy selected wrong action", p.relic.step, tc.step)
			}
		})
	}
}

func TestRelicNotificationRequiresTwoCapturesAndReadonlyDoesNotEquip(t *testing.T) {
	now := time.Now()
	screen := loadTestImage(t, "../../testdata/relic-notification.png")
	c := gameContext{known: true, heroes: true, window: "game", bounds: screen.Bounds()}
	for _, progression := range []bool{false, true} {
		p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { return screen, nil }}, pipelineReaders{context: func(image.Image) (gameContext, error) { return c, nil }}, pipelineOptions{progression: progression, export: &saveExportOptions{}, fishInterval: time.Second})
		p.export.requested = false
		jobs := make([]chan analysisJob, analysisCount)
		for i := range jobs {
			jobs[i] = make(chan analysisJob, 1)
		}
		if err := p.capture(context.Background(), now, jobs); err != nil {
			t.Fatal(err)
		}
		if p.relic.notice {
			t.Fatal("single notification capture triggered a visit")
		}
		if err := p.capture(context.Background(), now.Add(time.Second), jobs); err != nil {
			t.Fatal(err)
		}
		if p.relic.notice != progression {
			t.Fatal("notification changed readonly behavior")
		}
		p.plan(now.Add(2 * time.Second))
		if p.relic.active != progression {
			t.Fatal("notification wasn't integrated into progression")
		}
	}
}

func TestRelicReturnDeadlineAndResumeRecoverHeroes(t *testing.T) {
	now := time.Now()
	screen := loadTestImage(t, "../../testdata/relic-inventory.png")
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{progression: true})
	p.frame = gameFrame{id: 4, image: screen, at: now, context: gameContext{known: true, relics: true, window: "game", bounds: screen.Bounds()}}
	p.relic = relicPlanner{active: true, failed: true, step: relicReturn, window: "game", deadline: now.Add(-time.Second), returnAttempts: 2}
	p.plan(now)
	a, ok := p.nextAction(now)
	if !ok || a.kind != handleRelic || a.relic.step != relicReturn || !p.relic.active {
		t.Fatal("missed return became inactive/stranded", a, ok)
	}
	p.reset(p.generation + 1)
	p.startup = startupHeroes
	p.ancient.plan = &ancientPlan{Plan: ancientcalc.Plan{Rows: []ancientcalc.Purchase{{Name: "Atman"}}}}
	p.frame.generation, p.frame.layout = p.generation, p.layout
	p.plan(now.Add(time.Second))
	p.plan(now.Add(2 * time.Second))
	a, ok = p.nextAction(now.Add(2 * time.Second))
	if !ok || a.kind != navigateGame || a.navigation != navigationHeroes {
		t.Fatal("resume stranded Relics", a, ok)
	}
	covered := loadTestImage(t, "../../testdata/relic-upgrade.png")
	p.frame.image, p.frame.context.known = covered, false
	p.plan(now.Add(3 * time.Second))
	if _, ok := p.nextAction(now.Add(3 * time.Second)); ok {
		t.Fatal("covering upgrade received input")
	}
	p.frame.image, p.frame.context.known = screen, true
	p.frame.at = now.Add(4 * time.Second)
	p.plan(now.Add(4 * time.Second))
	if _, ok := p.nextAction(now.Add(4 * time.Second)); !ok {
		t.Fatal("unobscured resumed panel did not recover")
	}
	p.frame.context.heroes, p.frame.context.relics = true, false
	p.plan(now.Add(5 * time.Second))
	if p.relic.active || p.ascension.relicsChecked {
		t.Fatal("recovery authorized Ascension or retained ownership")
	}
}

func TestRelicExportPauseRestartsEquipmentOwnership(t *testing.T) {
	now := time.Now()
	screen := loadTestImage(t, "../../testdata/hero-economy-x1.png")
	c := gameContext{known: true, heroes: true, window: "game", bounds: screen.Bounds()}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{progression: true, export: &saveExportOptions{}})
	p.frame = gameFrame{id: 1, image: screen, context: c, at: now}
	p.startRelics(now)
	p.relic.step = relicVerifyEquip
	p.export.active, p.export.step, p.export.window = true, exportReadFile, "game"
	p.reset(p.generation + 1)
	if !p.relic.active || p.relic.step != relicAcquire || !p.export.requested || p.ascension.relicsChecked {
		t.Fatal("pause left an orphaned advisory export")
	}
	p.frame.generation, p.frame.layout = p.generation, p.layout
	p.controls.generation = p.generation
	p.export.active, p.export.step, p.export.jobFrame = true, exportReadFile, p.frame.id
	if err := p.accept(context.Background(), observation{kind: exportAnalysis, frame: p.frame, export: exportResult{relics: &ancientcalc.RelicPreview{Snapshot: relicEquipmentFixture()}}}, now); err != nil {
		t.Fatal(err)
	}
	if p.ascension.relicsChecked || !p.relic.active || p.relic.step != relicOpenTab {
		t.Fatal("retry bypassed equipment preflight")
	}
}

func TestRelicFishPriorityRejectsOldTooltip(t *testing.T) {
	now := time.Now()
	screen := loadTestImage(t, "../../testdata/relic-inventory.png")
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{progression: true, fishInterval: time.Second})
	p.frame = gameFrame{id: 5, image: screen, at: now, context: gameContext{known: true, relics: true, bounds: screen.Bounds()}}
	s := relicEquipmentFixture()
	p.relic = relicPlanner{active: true, step: relicHover, snapshot: s, move: &ancientcalc.RelicSuggestion{UID: 99}, cards: readRelicUI(screen).junk, lastInput: 2}
	point := image.Pt(2000, 600)
	p.fishTarget = &point
	a, ok := p.nextAction(now)
	if !ok || a.kind != collectFish {
		t.Fatal("Relics suppressed cached fish")
	}
	p.actionCompleted(actionResult{action: a, acted: true}, now)
	old := gameFrame{id: 4, image: screen, at: now, context: p.frame.context}
	if err := p.accept(context.Background(), observation{kind: relicAnalysis, frame: old, relic: relicObservation{frame: old, uid: 99}}, now); err != nil {
		t.Fatal(err)
	}
	if p.relic.point != (image.Point{}) || p.relic.failed || p.relic.step != relicInspect {
		t.Fatal("old tooltip survived fish input")
	}
}

func TestRelicBatchCapPreservesFurtherUpgradeBeforeAscension(t *testing.T) {
	now := time.Now()
	s := relicEquipmentFixture()
	screen := loadTestImage(t, "../../testdata/relic-inventory.png")
	f := gameFrame{id: 2, image: screen}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{progression: true})
	p.relic = relicPlanner{active: true, step: relicInspect, snapshot: s, original: s, moves: 4, changed: true}
	if err := p.relic.observe(relicObservation{frame: f, ui: readRelicUI(screen)}, nil); err != nil {
		t.Fatal(err)
	}
	if p.relic.step != relicAcknowledge || p.relic.move == nil {
		t.Fatal("fixture did not reach cap with a remaining upgrade")
	}
	p.relic.step = relicVerifyEquip
	if err := p.acceptRelicSave(&ancientcalc.RelicPreview{Snapshot: s}, now); err != nil {
		t.Fatal(err)
	}
	if p.ascension.relicsChecked {
		t.Fatal("batch cap authorized destruction of useful leftover junk")
	}
}

// A no-upgrade decision can only discard junk with a stronger component-wise
// proof. Exercise the real prompts through the production shared action queue.
func TestRelicDominatedJunkThroughSharedQueue(t *testing.T) {
	now := time.Now()
	current := loadTestImage(t, "../../testdata/relic-inventory.png")
	snapshot := relicEquipmentFixture()
	snapshot.AncientLevels = map[int]string{}
	for i := range snapshot.Items {
		level := "1"
		if i < 4 {
			level = "100"
		}
		snapshot.Items[i].Bonuses = []ancientcalc.RelicBonus{{Type: 2, AncientID: 19, Level: level}}
	}
	p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { return current, nil }, click: func(image.Point) error { return nil }}, pipelineReaders{context: recognizedGame, window: func() string { return "game" }}, pipelineOptions{progression: true, export: &saveExportOptions{}, fishInterval: time.Hour})
	p.frame = gameFrame{id: 1, at: now, image: current, context: gameContext{known: true, heroes: true, window: "game", bounds: current.Bounds()}}
	p.relic = relicPlanner{active: true, step: relicAcquire, deadline: now.Add(time.Minute), window: "game"}
	if err := p.acceptRelicSave(&ancientcalc.RelicPreview{Snapshot: snapshot}, now); err != nil {
		t.Fatal(err)
	}
	p.export.requested = false
	jobs := mercenaryRecoveryJobs()
	capture := func() {
		t.Helper()
		now = now.Add(time.Second)
		if err := p.capture(context.Background(), now, jobs); err != nil {
			t.Fatal(err)
		}
		select {
		case job := <-jobs[relicAnalysis]:
			if err := p.accept(context.Background(), p.analyze(context.Background(), relicAnalysis, job), now); err != nil {
				t.Fatal(err)
			}
		default:
		}
	}
	act := func(step relicStep) {
		t.Helper()
		now = now.Add(time.Second)
		p.settleUntil = time.Time{}
		p.plan(now)
		a, ok := p.nextAction(now)
		if !ok || a.kind != handleRelic || a.relic.step != step {
			t.Fatalf("step=%v action=%+v ok=%v planner=%+v", step, a, ok, p.relic)
		}
		acted, err := p.execute(context.Background(), a)
		if !acted || err != nil {
			t.Fatal("input", acted, err)
		}
		p.actionCompleted(actionResult{action: a, acted: true}, now)
	}
	act(relicOpenTab)
	capture()
	act(relicOpenSalvage)
	current = loadTestImage(t, "../../testdata/relic-salvage-dialog.png")
	capture()
	if !p.frame.context.relicJunk || !p.frame.context.relics || gameScreenVisible(p.frame.context) {
		t.Fatal("wrong salvage context", p.frame.context)
	}
	act(relicConfirmSalvage)
	capture()
	p.plan(now)
	if a, ok := p.nextAction(now); ok {
		t.Fatalf("repeated destructive input %+v", a)
	}
	// Pause relinquishes ownership: shared navigation must cancel with No.
	p.controls.toggle()
	p.controls.toggle()
	p.reset(p.controls.snapshot())
	capture()
	p.settleUntil = time.Time{}
	p.plan(now)
	a, ok := p.nextAction(now)
	if !ok || a.kind != navigateGame || a.navigation != navigationJunk {
		t.Fatal("orphan not cancelled", a, ok)
	}
	no, found, err := relicJunkControl(current, false)
	if err != nil || !found || a.point != no {
		t.Fatal("orphan selected Yes", a.point, no, err)
	}
}

func TestRelicJunkRequiresFreshMatchedInventoryAndFinishedEquipment(t *testing.T) {
	screen := loadTestImage(t, "../../testdata/relic-inventory.png")
	snapshot := relicEquipmentFixture()
	snapshot.AncientLevels = map[int]string{}
	for i := range snapshot.Items {
		level := "1"
		if i < 4 {
			level = "100"
		}
		snapshot.Items[i].Bonuses = []ancientcalc.RelicBonus{{Type: 2, AncientID: 19, Level: level}}
	}
	observe := func(s ancientcalc.RelicSnapshot, pending bool) (relicPlanner, error) {
		r := relicPlanner{active: true, step: relicInspect, snapshot: s, verifyNeeded: pending}
		f := gameFrame{id: 2, image: screen}
		err := r.observe(relicObservation{frame: f, ui: readRelicUI(screen)}, nil)
		return r, err
	}
	r, err := observe(snapshot, false)
	if err != nil || r.step != relicOpenSalvage {
		t.Fatal("dominated junk not selected", r.step, err)
	}
	r, err = observe(snapshot, true)
	if err != nil || r.step == relicOpenSalvage {
		t.Fatal("unverified equipment authorized destruction", r.step, err)
	}
	snapshot.Items = snapshot.Items[:6]
	if _, err = observe(snapshot, false); err == nil {
		t.Fatal("different UI count authorized destruction")
	}
}

func TestRelicJunkClosureReturnsWithoutAnotherExport(t *testing.T) {
	now := time.Now()
	screen := loadTestImage(t, "../../testdata/relic-empty.png")
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{})
	p.frame = gameFrame{id: 5, image: screen, context: gameContext{known: true, relics: true, window: "game", bounds: screen.Bounds()}}
	p.relic = relicPlanner{active: true, step: relicWaitSalvage, window: "game", deadline: now.Add(time.Minute), snapshot: relicEquipmentFixture()}
	p.planRelics(now)
	if p.relic.step != relicAcknowledge || len(p.relic.cards) != 4 || p.export.requested {
		t.Fatal("junk closure did not preserve equipped cards", p.relic)
	}
	p.relic.scan = len(p.relic.cards)
	p.planRelics(now)
	p.planRelics(now)
	a := p.queue[handleRelic]
	if a.relic.step != relicReturn {
		t.Fatal("missing return", a)
	}
	p.relic.sent(a, now)
	delete(p.queue, handleRelic)
	p.frame.id++
	p.frame.context.relics, p.frame.context.heroes = false, true
	p.planRelics(now)
	if p.relic.active || p.export.requested || !p.ascension.relicsChecked {
		t.Fatal("no-change cleanup failed to continue", p.relic)
	}
}

func TestRelicStartupOneJunkContinuesToHover(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	screen := loadTestImage(t, "../../testdata/relic-inventory-one-junk.png")
	ui := readRelicUI(screen)
	if !ui.known || len(ui.junk) != 1 || ui.equipment != [4]bool{true, true, true, true} {
		t.Fatalf("native one-junk inventory not recognized: %+v", ui)
	}
	p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { return screen, nil }}, pipelineReaders{context: recognizedGame}, pipelineOptions{heroes: true, progression: true, export: &saveExportOptions{}, fishInterval: time.Second})
	p.frame = gameFrame{id: 1, at: now, image: screen, context: gameContext{known: true, heroes: true, bounds: screen.Bounds()}}
	p.startupCheck, p.startup, p.export.requested = false, startupUpgrades, false
	p.relic = relicPlanner{active: true, step: relicAcquire, deadline: now.Add(time.Minute)}
	s := relicEquipmentFixture()
	s.Items = s.Items[:5]
	if err := p.acceptRelicSave(&ancientcalc.RelicPreview{Snapshot: s}, now); err != nil {
		t.Fatal(err)
	}
	p.relic.step = relicInspect
	jobs := make([]chan analysisJob, analysisCount)
	for i := range jobs {
		jobs[i] = make(chan analysisJob, 1)
	}
	if err := p.capture(ctx, now, jobs); err != nil {
		t.Fatal(err)
	}
	select {
	case job := <-jobs[relicAnalysis]:
		if err := p.accept(ctx, p.analyze(ctx, relicAnalysis, job), now); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("no inventory analysis: context=%+v relic=%+v", p.frame.context, p.relic)
	}
	p.plan(now.Add(time.Second))
	a, ok := p.nextAction(now.Add(time.Second))
	if !ok || a.kind != handleRelic || a.relic.step != relicHover || a.point != ui.junk[0] {
		t.Fatalf("startup blocked hover: action=%+v ok=%v step=%v context=%+v", a, ok, p.relic.step, p.frame.context)
	}
}

func TestRelicTooltipDismissalThroughSharedQueue(t *testing.T) {
	for _, step := range []relicStep{relicAcknowledge, relicReturn, relicPark} {
		t.Run(fmt.Sprint(step), func(t *testing.T) {
			now := time.Now()
			screen := loadTestImage(t, "../../testdata/relic-equipped-tooltip.png")
			c, err := recognizedGame(screen)
			if err != nil || !c.known {
				t.Fatal("tooltip hid the main game HUD", c, err)
			}
			// Other equipped-card tooltips can cover the cream anchors too.
			// The owned main screen remains visible while Relics is obscured.
			c.relics = false
			var moved []image.Point
			var clicked []image.Point
			p := newGamePipeline(&pauseControl{}, heroInput{
				move:  func(point image.Point) error { moved = append(moved, point); return nil },
				click: func(point image.Point) error { clicked = append(clicked, point); return nil },
			}, pipelineReaders{}, pipelineOptions{progression: true})
			p.frame = gameFrame{id: 2, image: screen, at: now, context: c}
			point := relicEquipmentPoint(screen, 2)
			p.relic = relicPlanner{active: true, step: step, cards: []image.Point{point}, deadline: now.Add(time.Minute)}
			p.plan(now)
			a, ok := p.nextAction(now)
			if !ok || a.kind != handleRelic || a.relic.step != step {
				t.Fatalf("covered panel blocked dismissal: action=%+v ok=%v", a, ok)
			}
			acted, err := p.execute(context.Background(), a)
			if !acted || err != nil || len(moved) == 0 || moved[0] != parkPoint(screen.Bounds()) {
				t.Fatal("tooltip was not dismissed first", moved, clicked, acted, err)
			}
			if step == relicAcknowledge && (len(moved) != 2 || moved[1] != point || len(clicked) != 0) {
				t.Fatal("next hover was not preceded by parking", moved, clicked)
			}
			if step == relicReturn && (len(clicked) != 1 || clicked[0] != ancientTabPoint(screen, true)) {
				t.Fatal("Heroes return did not follow tooltip dismissal", moved, clicked)
			}
		})
	}
}

func TestRelicTooltipHiddenPanelStillSchedulesRead(t *testing.T) {
	requireAncientOCR(t)
	now := time.Now()
	screen := loadTestImage(t, "../../testdata/relic-equipped-tooltip.png")
	c, err := recognizedGame(screen)
	if err != nil || !c.known {
		t.Fatal(c, err)
	}
	c.relics = false
	p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { return screen, nil }}, pipelineReaders{context: func(image.Image) (gameContext, error) { return c, nil }}, pipelineOptions{progression: true, fishInterval: time.Hour})
	p.frame = gameFrame{id: 1, image: screen, at: now, context: c}
	p.relic = relicPlanner{active: true, step: relicHover, lastInput: 1, cards: []image.Point{relicEquipmentPoint(screen, 1)}, snapshot: ancientcalc.RelicSnapshot{Items: []ancientcalc.Relic{{UID: 46, Level: "94", Rarity: 3, Bonuses: []ancientcalc.RelicBonus{{Type: 3, AncientID: 17, Level: "5.54"}}}}}, move: &ancientcalc.RelicSuggestion{UID: 46}, deadline: now.Add(time.Minute)}
	jobs := mercenaryRecoveryJobs()
	if err := p.capture(context.Background(), now.Add(time.Second), jobs); err != nil {
		t.Fatal(err)
	}
	select {
	case job := <-jobs[relicAnalysis]:
		out := p.analyze(context.Background(), relicAnalysis, job)
		if out.err != nil || out.relic.uid != 46 {
			t.Fatalf("tooltip read failed: uid=%d error=%v", out.relic.uid, out.err)
		}
		if err := p.accept(context.Background(), out, now.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("hidden panel blocked an owned tooltip read")
	}
	if p.relic.step != relicPark || p.relic.point != (p.relic.cards[0]) {
		t.Fatal("tooltip did not advance to dismissal", p.relic.step, p.relic.point)
	}
}

func TestRelicTooltipPointerActionsRejectCoveringDialogs(t *testing.T) {
	screen := loadTestImage(t, "../../testdata/relic-equipped-tooltip.png")
	for _, change := range []func(*gameContext){
		func(c *gameContext) { c.known = false }, func(c *gameContext) { c.window = "!outside-game" },
		func(c *gameContext) { c.saveMenu = true }, func(c *gameContext) { c.ancientDialog = true }, func(c *gameContext) { c.ascension = true },
		func(c *gameContext) { c.relicJunk = true }, func(c *gameContext) { c.questDialog = true }, func(c *gameContext) { c.mercenaryDialog = true }, func(c *gameContext) { c.modal = gildChestModal },
	} {
		c := gameContext{known: true, bounds: screen.Bounds()}
		change(&c)
		f := gameFrame{id: 1, image: screen, context: c}
		for _, step := range []relicStep{relicPark, relicAcknowledge, relicReturn} {
			a := gameAction{frame: f, point: ancientTabPoint(screen, true), relic: relicCommand{step: step}}
			if relicActionStable(a, f) {
				t.Fatal("covering context admitted pointer input", step, c)
			}
		}
	}
}

func TestRelicFreshEmptyExportSkipsAbsentTab(t *testing.T) {
	now := time.Now()
	screen := loadTestImage(t, "../../testdata/hero-post-transcension-start.png")
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{progression: true, export: &saveExportOptions{}})
	p.startupCheck = false
	p.frame = gameFrame{id: 2, at: now, image: screen, context: gameContext{known: true, heroes: true, window: "game", bounds: screen.Bounds()}}
	p.startRelics(now)
	p.export = saveExporter{requested: true, active: true, purpose: exportRelics, step: exportReadFile, jobFrame: 2, window: "game"}
	empty := &ancientcalc.RelicPreview{Snapshot: ancientcalc.RelicSnapshot{EquipmentSlots: 4, Transcendent: true, AncientLevels: map[int]string{}}}
	if err := p.accept(context.Background(), observation{kind: exportAnalysis, frame: p.frame, export: exportResult{relics: empty}}, now); err != nil {
		t.Fatal(err)
	}
	if p.relic.active || p.export.requested || !p.ascension.relicsChecked || len(p.queue) != 0 || p.controls.paused {
		t.Fatal("fresh empty inventory did not finish preflight without input")
	}
	if p.planRelics(now) || len(p.queue) != 0 {
		t.Fatal("absent Relics tab produced input")
	}
	// A later drop still starts a new acquisition; an empty save is not a permanent ban.
	p.relic.notice = true
	p.save.relicsDirty = true // The notification observation invalidates the old inventory.
	now = now.Add(time.Minute)
	p.frame.id++
	p.planRelics(now)
	if !p.relic.active || !p.export.requested {
		t.Fatal("empty preflight suppressed a later relic drop")
	}
	p.export.requested = false
	if err := p.acceptRelicSave(&ancientcalc.RelicPreview{Snapshot: relicEquipmentFixture()}, now); err != nil {
		t.Fatal(err)
	}
	p.planRelics(now)
	if a, ok := p.queue[handleRelic]; !ok || a.relic.step != relicOpenTab {
		t.Fatal("later nonempty inventory did not restore Relics handling")
	}
}

func TestRelicMissingInventoryDoesNotAuthorizeEmptyPreflight(t *testing.T) {
	for _, preview := range []*ancientcalc.RelicPreview{nil, {}} {
		p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{})
		p.relic = relicPlanner{active: true, step: relicAcquire}
		if err := p.acceptRelicSave(preview, time.Now()); err == nil || p.ascension.relicsChecked || !p.relic.active {
			t.Fatal("missing or invalid inventory counted as a verified empty preflight")
		}
	}
}

func TestRelicEquipmentOutcomePreservesFirstRunStrategy(t *testing.T) {
	now := time.Now()
	for _, verified := range []bool{false, true} {
		p := firstAscensionPipeline(now)
		p.relic = relicPlanner{active: true, changed: true}
		p.finishRelics(now, verified)
		if !p.ascension.firstRun || p.ascension.highestZone != 131 || p.ascension.relicsChecked != verified || p.ascensionCandidate(now) {
			t.Fatal("equipment outcome lost first-run identity or retained old combat/input evidence")
		}
		p.frame.id++
		p.state[progressionAnalysis] = observation{frame: p.frame, progression: progressionState{Known: true, Enabled: true, Zone: 132}}
		p.ascension.observeProgress(p.state[progressionAnalysis].progression, 0, now, false)
		if !p.ascensionCandidate(now) || p.ascension.relicsChecked != verified {
			t.Fatal("fresh progression could not resume first Ascension after relic equipment")
		}
	}
}

func TestRelicEquippedOnlyNotificationHoversWithoutAnalysis(t *testing.T) {
	for _, slot := range []int{1, 4} {
		t.Run(fmt.Sprint(slot), func(t *testing.T) {
			now := time.Now()
			screen := loadTestImage(t, "../../testdata/relic-empty.png")
			var moved []image.Point
			var clicked []image.Point
			p := newGamePipeline(&pauseControl{}, heroInput{
				capture: func() (image.Image, error) { return screen, nil },
				move:    func(point image.Point) error { moved = append(moved, point); return nil },
				click:   func(point image.Point) error { clicked = append(clicked, point); return nil },
			}, pipelineReaders{context: recognizedGame, window: func() string { return "game" }}, pipelineOptions{progression: true, export: &saveExportOptions{}})
			p.startupCheck = false
			p.frame = gameFrame{id: 1, image: screen, context: gameContext{known: true, heroes: true, window: "game", bounds: screen.Bounds()}}
			p.relic.notice, p.relic.previousAlert = true, true
			p.startRelics(now)
			if !p.relic.notice || !p.relic.previousAlert || p.save.relicAlertHandled {
				t.Fatal("notification ownership was lost before acknowledgement")
			}
			s := relicEquipmentFixture()
			s.Items = s.Items[slot-1 : slot]
			s.Items[0].Bonuses = []ancientcalc.RelicBonus{{Type: 2, AncientID: 19, Level: "100"}}
			s.AncientLevels, s.OutsiderLevels = map[int]string{}, map[int]string{}
			p.export.requested = false
			if err := p.acceptRelicSave(&ancientcalc.RelicPreview{Snapshot: s}, now); err != nil {
				t.Fatal(err)
			}
			p.planRelics(now)
			a := p.queue[handleRelic]
			if a.relic.step != relicOpenTab {
				t.Fatal("equipped-only notification did not open Relics")
			}
			p.relic.sent(a, now)
			delete(p.queue, handleRelic)
			jobs := make([]chan analysisJob, analysisCount)
			for i := range jobs {
				jobs[i] = make(chan analysisJob, 1)
			}
			now = now.Add(time.Second)
			if err := p.capture(context.Background(), now, jobs); err != nil {
				t.Fatal(err)
			}
			p.planRelics(now)
			p.planRelics(now)
			a, ok := p.nextAction(now)
			point := relicEquipmentPoint(screen, slot)
			if !ok || a.kind != handleRelic || a.relic.step != relicAcknowledge || a.point != point || len(p.relic.cards) != 1 {
				t.Fatalf("lone equipped item was skipped: action=%+v ok=%v planner=%+v", a, ok, p.relic)
			}
			acted, err := p.execute(context.Background(), a)
			if err != nil || !acted || !reflect.DeepEqual(moved, []image.Point{parkPoint(screen.Bounds()), point}) || len(clicked) != 0 {
				t.Fatal("notification hover did not dismiss tooltip first", moved, clicked, acted, err)
			}
			p.relic.sent(a, now)
			delete(p.queue, handleRelic)
			p.frame.id++
			p.planRelics(now.Add(100 * time.Millisecond))
			if len(p.queue) != 0 || p.save.relicAlertHandled {
				t.Fatal("notification was completed before hover settled")
			}
			screen = loadTestImage(t, "../../testdata/relic-equipped-tooltip.png")
			now = now.Add(time.Second)
			if err := p.capture(context.Background(), now, jobs); err != nil {
				t.Fatal(err)
			}
			p.planRelics(now)
			p.planRelics(now)
			a, ok = p.nextAction(now)
			if !ok || a.kind != handleRelic || a.relic.step != relicReturn || p.export.requested {
				t.Fatal("hover did not return without export", a, ok)
			}
			acted, err = p.execute(context.Background(), a)
			if err != nil || !acted || len(clicked) != 1 || moved[len(moved)-1] != parkPoint(screen.Bounds()) {
				t.Fatal("return did not dismiss tooltip before Heroes click", moved, clicked, acted, err)
			}
			p.relic.sent(a, now)
			delete(p.queue, handleRelic)
			p.frame.id++
			p.frame.context.relics, p.frame.context.heroes = false, true
			p.planRelics(now)
			if p.relic.active || !p.save.relicAlertHandled || p.export.requested {
				t.Fatal("notification did not complete on Heroes")
			}
			if len(jobs[relicAnalysis]) != 0 || len(jobs[exportAnalysis]) != 0 {
				t.Fatal("notification-only visit scheduled unnecessary relic analysis or export")
			}
		})
	}
}
