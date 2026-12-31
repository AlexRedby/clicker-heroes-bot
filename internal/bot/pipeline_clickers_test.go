package bot

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"testing"
	"time"
)

func TestAutoClickerSharedPipeline(t *testing.T) {
	now := time.Now()
	screen := loadTestImage(t, "../../testdata/hero-startup-zero.png")
	c := gameContext{known: true, heroes: true, bounds: screen.Bounds(), window: "game"}
	captures := 0
	p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { captures++; return screen, nil }}, pipelineReaders{context: func(image.Image) (gameContext, error) { return c, nil }, autoClickers: func(context.Context, gameFrame) (autoClickerPool, error) {
		return autoClickerPool{known: true, available: 3, total: 3}, nil
	}}, pipelineOptions{heroes: true, autoClickers: true, fishInterval: time.Second})
	if err := p.capture(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	poolJob := <-p.reads.jobs[autoClickerAnalysis]
	heroJob := <-p.reads.jobs[heroAnalysis]
	fishJob := <-p.reads.jobs[fishAnalysis]
	if captures != 1 || poolJob.frame.image != heroJob.frame.image || poolJob.frame.id != fishJob.frame.id {
		t.Fatal("clicker recognition did not share capture")
	}
	if err := p.accept(context.Background(), p.analyze(context.Background(), autoClickerAnalysis, poolJob), now); err != nil {
		t.Fatal(err)
	}
	p.plan(now)
	a, ok := p.nextAction(now)
	if !ok || a.kind != placeOwnedClicker || a.clicker.target != autoClickerUpgrades {
		t.Fatal("startup blocked the visible footer placement", a, ok)
	}
	// The runtime records ownership before dispatch; acknowledgement uses a newer frame.
	p.clickers.sent(a.clicker, now)
	p.actionCompleted(actionResult{action: a, acted: true}, now)
	p.frame.id++
	p.frame.at = now.Add(time.Second)
	if err := p.accept(context.Background(), observation{kind: autoClickerAnalysis, frame: p.frame, clickerPool: autoClickerPool{known: true, available: 2, total: 3}}, p.frame.at); err != nil {
		t.Fatal(err)
	}
	if p.clickers.pending != nil || p.controls.isPaused() {
		t.Fatal("pool decrement not acknowledged")
	}
	p.plan(p.frame.at)
	next, ok := p.nextAction(p.frame.at)
	if !ok || next.kind != placeOwnedClicker {
		t.Fatal("next spare clicker not queued", next, ok)
	}
	// An open settings/quantity dialog suppresses all placement.
	p.frame.context.saveMenu = true
	p.enqueue(next, p.frame.at)
	if _, ok := p.nextAction(p.frame.at); ok {
		t.Fatal("placement reached menu")
	}
}

func TestAutoClickerFooterPriorityAndF8(t *testing.T) {
	requireOCR(t)
	now := time.Now()
	screen := loadTestImage(t, "../../testdata/hero-startup-zero.png")
	c := gameContext{known: true, heroes: true, bounds: screen.Bounds(), window: "game"}
	frame := gameFrame{id: 3, layout: 1, at: now, image: screen, context: c}
	point, found, err := readHeroUpgradeButton(context.Background(), screen)
	if err != nil || !found {
		t.Fatal(err, found)
	}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true, autoClickers: true})
	p.frame, p.layout, p.startup, p.startupCheck = frame, 1, startupUpgrades, false
	p.reads.latest[autoClickerAnalysis] = observation{frame: frame, clickerPool: autoClickerPool{known: true, available: 1, total: 3}}
	p.reads.latest[heroAnalysis] = observation{frame: frame, startup: startupUpgrades, found: true, point: point}
	p.plan(now)
	a, ok := p.nextAction(now)
	if !ok || a.kind != placeOwnedClicker || a.clicker.target != autoClickerUpgrades {
		t.Fatal("plain bulk purchase displaced footer placement", a, ok)
	}
	p.clickers.sent(a.clicker, now)
	p.controls.toggle()
	p.reset(p.controls.snapshot())
	if p.clickers.pending == nil || p.startup != startupUpgrades {
		t.Fatal("F8 lost submitted placement")
	}
	if acted, err := p.execute(context.Background(), a); acted || err != nil {
		t.Fatal("old input executed", acted, err)
	}
}

func TestAutoClickerFooterStartupHandoff(t *testing.T) {
	requireOCR(t)
	for _, tc := range []struct {
		name      string
		confirmed bool
		resumeF8  bool
	}{
		{name: "confirmed", confirmed: true},
		{name: "confirmed after F8", confirmed: true, resumeF8: true},
		{name: "occupied footer", confirmed: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			now := time.Now()
			screen := loadTestImage(t, "../../testdata/hero-startup-zero.png")
			t.Chdir(t.TempDir())
			c := gameContext{known: true, heroes: true, bounds: screen.Bounds(), window: "game"}
			available := 1
			p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { return screen, nil }}, pipelineReaders{
				context: func(image.Image) (gameContext, error) { return c, nil },
				autoClickers: func(context.Context, gameFrame) (autoClickerPool, error) {
					return autoClickerPool{known: true, available: available, total: 3}, nil
				},
				progression: func(context.Context, gameFrame, [9]skillState, bool) (progressionState, error) {
					return progressionState{Known: true, Enabled: true}, nil
				},
			}, pipelineOptions{heroes: true, autoClickers: true, progression: true, export: &saveExportOptions{}, fishInterval: time.Second})
			p.startup, p.startupCheck, p.startupPassive = startupUpgrades, false, true
			p.export.requested = false
			if err := p.capture(ctx, now); err != nil {
				t.Fatal(err)
			}
			poolJob, heroJob := <-p.reads.jobs[autoClickerAnalysis], <-p.reads.jobs[heroAnalysis]
			if poolJob.frame.id != heroJob.frame.id {
				t.Fatal("pool and footer used different frames")
			}
			for _, result := range []observation{p.analyze(ctx, autoClickerAnalysis, poolJob), p.analyze(ctx, heroAnalysis, heroJob)} {
				if err := p.accept(ctx, result, now); err != nil {
					t.Fatal(err)
				}
			}
			p.plan(now)
			a, ok := p.nextAction(now)
			if !ok || a.kind != placeOwnedClicker || a.clicker.target != autoClickerUpgrades {
				t.Fatalf("footer clicker not selected: %+v %t", a, ok)
			}
			p.clickers.sent(a.clicker, now)
			p.actionCompleted(actionResult{action: a, acted: true}, now)
			if tc.resumeF8 {
				p.controls.toggle()
				p.controls.toggle()
				p.reset(p.controls.snapshot())
			}
			p.plan(now.Add(250 * time.Millisecond))
			if _, queued := p.queue[buyHeroUpgrades]; queued {
				t.Fatal("ordinary upgrade click ran before placement acknowledgement")
			}
			ackAt := now.Add(time.Second)
			if tc.confirmed {
				available = 0
			} else {
				ackAt = now.Add(6 * time.Second)
			}
			if err := p.capture(ctx, ackAt); err != nil {
				t.Fatal(err)
			}
			if !tc.resumeF8 && len(p.reads.jobs[heroAnalysis]) != 0 {
				t.Fatal("stale footer unexpectedly scheduled a hero read")
			}
			poolJob = <-p.reads.jobs[autoClickerAnalysis]
			if err := p.accept(ctx, p.analyze(ctx, autoClickerAnalysis, poolJob), ackAt); err != nil {
				t.Fatal(err)
			}
			p.plan(ackAt)
			if tc.confirmed {
				if p.startup != startupProgression || !p.clickers.upgrades || p.export.requested {
					t.Fatal("confirmed footer clicker did not advance to fresh progression")
				}
			} else {
				if p.startup != startupUpgrades || p.clickers.upgrades || !p.clickers.footerAttempted {
					t.Fatal("unconfirmed footer clicker skipped ordinary upgrade fallback")
				}
				if a, ok := p.nextAction(ackAt); ok && a.kind != clickMonster {
					t.Fatal("stale footer action ran before a fresh footer read")
				}
				readAt := ackAt.Add(time.Second)
				if err := p.capture(ctx, readAt); err != nil {
					t.Fatal(err)
				}
				heroJob = <-p.reads.jobs[heroAnalysis]
				if err := p.accept(ctx, p.analyze(ctx, heroAnalysis, heroJob), readAt); err != nil {
					t.Fatal(err)
				}
				p.plan(readAt)
				a, ok = p.nextAction(readAt)
				if !ok || a.kind != buyHeroUpgrades {
					t.Fatalf("unconfirmed placement did not retry ordinary footer: %+v %t", a, ok)
				}
				p.actionCompleted(actionResult{action: a, acted: true}, readAt)
				ackAt = readAt
			}
			if p.startup != startupProgression || p.export.requested {
				t.Fatal("footer pass did not wait for progression")
			}
			modeAt := ackAt.Add(time.Second)
			if err := p.capture(ctx, modeAt); err != nil {
				t.Fatal(err)
			}
			modeJob := <-p.reads.jobs[progressionAnalysis]
			if modeJob.frame.id != p.frame.id {
				t.Fatal("progression was not read from a fresh frame")
			}
			if err := p.accept(ctx, p.analyze(ctx, progressionAnalysis, modeJob), modeAt); err != nil {
				t.Fatal(err)
			}
			p.plan(modeAt)
			if p.startup != noStartup || !p.export.requested || p.controls.isPaused() {
				t.Fatal("startup did not hand off to export")
			}
		})
	}
}

func TestAutoClickerPlacementWaitsForFreshPool(t *testing.T) {
	now := time.Now()
	screen := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	frame := gameFrame{id: 10, at: now, image: screen, context: gameContext{known: true, heroes: true, bounds: screen.Bounds()}}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{autoClickers: true})
	p.frame = frame
	read := func() observation {
		t.Helper()
		if !p.reads.submit(autoClickerAnalysis, analysisJob{frame: p.frame}) {
			t.Fatal("pool read was not scheduled")
		}
		job := <-p.reads.jobs[autoClickerAnalysis]
		return observation{kind: autoClickerAnalysis, frame: job.frame, readID: job.readID, clickerPool: autoClickerPool{known: true, total: 1}}
	}
	before := read()
	cmd := autoClickerCommand{frame: frame, pool: autoClickerPool{known: true, available: 1, total: 1}, target: autoClickerMonster, point: image.Pt(960, 360)}
	p.clickers.sent(cmd, now)
	p.actionCompleted(actionResult{action: gameAction{kind: placeOwnedClicker, frame: frame, point: cmd.point, clicker: cmd}, acted: true}, now)

	observe := func(out observation) {
		t.Helper()
		if err := p.accept(t.Context(), out, p.frame.at); err != nil {
			t.Fatal(err)
		}
	}
	observe(before)
	if p.reads.pending[autoClickerAnalysis] != 0 || p.reads.latest[autoClickerAnalysis].frame.id != 0 || p.clickers.lastPoolFrame.id != 0 || !p.nextClickerRead.IsZero() {
		t.Errorf("pre-placement result affected the pool or the next check: frame=%d, next=%v", p.clickers.lastPoolFrame.id, p.nextClickerRead)
	}
	p.frame.id++
	p.frame.at = p.clickers.afterAt.Add(-time.Millisecond)
	observe(read())
	if p.clickers.pending == nil || p.nextClickerRead.After(p.frame.at.Add(time.Second)) {
		t.Errorf("an unsettled frame delayed placement confirmation: pending=%v, next=%v", p.clickers.pending != nil, p.nextClickerRead)
	}
	p.frame.id++
	p.frame.at = now.Add(time.Second)
	observe(read())
	if p.clickers.pending != nil || p.nextClickerRead != p.frame.at.Add(5*time.Minute) {
		t.Fatal("fresh empty pool did not confirm the last placement and resume periodic checks")
	}
}

func TestAutoClickerReadErrorExpiresPlacement(t *testing.T) {
	now := time.Now()
	screen := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{autoClickers: true})
	p.frame = gameFrame{id: 1, at: now, image: screen, context: gameContext{known: true, heroes: true, bounds: screen.Bounds()}}
	pool := autoClickerPool{known: true, available: 1, total: 1}
	p.clickers.sent(autoClickerCommand{frame: p.frame, pool: pool, target: autoClickerMonster}, now)
	read := func(at time.Time, err error) {
		t.Helper()
		p.frame.id++
		p.frame.at = at
		if e := p.accept(t.Context(), observation{kind: autoClickerAnalysis, frame: p.frame, clickerPool: pool, err: err}, at); e != nil {
			t.Fatal(e)
		}
	}
	read(now.Add(time.Second), context.DeadlineExceeded)
	if p.clickers.pending == nil || p.clickers.lastPool.known {
		t.Fatal("an OCR error must not confirm or authorize a placement")
	}
	read(p.clickers.deadline.Add(time.Second), context.DeadlineExceeded)
	if p.clickers.pending != nil || !p.clickers.blocked {
		t.Fatal("unreadable pool left a submitted placement pending past the deadline")
	}
	read(now.Add(8*time.Second), nil)
	p.planAutoClickers(p.frame.at)
	if _, ok := p.queue[placeOwnedClicker]; ok {
		t.Fatal("a late reading replayed an uncertain placement before periodic recovery")
	}
}

func TestAutoClickerPeriodicPoolRecovery(t *testing.T) {
	now := time.Now()
	s := loadTestImage(t, "../../testdata/hero-startup-zero.png")
	f := gameFrame{id: 10, at: now, image: s, context: gameContext{known: true, heroes: true, bounds: s.Bounds()}}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true, autoClickers: true})
	p.frame, p.startupCheck = f, false
	p.clickers.blocked = true
	p.clickers.footerAttempted = true
	p.clickers.rememberPool(f, autoClickerPool{known: true, available: 0, total: 3})
	p.nextClickerRecovery = now.Add(5 * time.Minute)
	f.id++
	f.at = now.Add(time.Minute)
	p.frame = f
	pool := autoClickerPool{known: true, available: 0, total: 3}
	if err := p.accept(context.Background(), observation{kind: autoClickerAnalysis, frame: f, clickerPool: pool}, f.at); err != nil {
		t.Fatal(err)
	}
	if !p.clickers.blocked || p.nextClickerRead != f.at.Add(5*time.Minute) {
		t.Fatal("recovery ran early or exhausted pool was polled rapidly")
	}
	f.id++
	f.at = now.Add(6 * time.Minute)
	p.frame = f
	pool.available = 2
	if err := p.accept(context.Background(), observation{kind: autoClickerAnalysis, frame: f, clickerPool: pool}, f.at); err != nil {
		t.Fatal(err)
	}
	if p.clickers.blocked || p.clickers.footerAttempted || p.clickerFooterUntil != f.at.Add(10*time.Second) {
		t.Fatal("fresh free pool did not start bounded recovery")
	}
	p.plan(f.at)
	a, ok := p.nextAction(f.at)
	if !ok || a.kind != placeOwnedClicker || a.clicker.target != autoClickerMonster {
		t.Fatal("free clicker restoration was not queued", a, ok)
	}
	p.frame.context.saveMenu = true
	p.enqueue(a, f.at)
	if _, ok := p.nextAction(f.at); ok {
		t.Fatal("restoration reached covering menu")
	}
}

func TestStartupSavedSkillsWaitForCurrentClickerPool(t *testing.T) {
	f := clickerPreparationFrame(t)
	for _, tc := range []struct {
		name   string
		change func(*gameFrame)
	}{
		{"generation", func(f *gameFrame) { f.generation-- }},
		{"layout", func(f *gameFrame) { f.layout-- }},
		{"future frame", func(f *gameFrame) { f.id++ }},
		{"missing frame", func(f *gameFrame) { f.id = 0 }},
		{"context", func(f *gameFrame) { f.context.window = "another window" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true, autoClickers: true})
			p.frame, p.generation, p.layout = f, f.generation, f.layout
			p.startup, p.startupCheck, p.startupSkillsReady = startupUpgrades, false, true
			p.hero.latest = heroObservation{frame: f}
			pool := observation{frame: f, clickerPool: autoClickerPool{known: true, total: 3}}
			tc.change(&pool.frame)
			p.reads.latest[autoClickerAnalysis] = pool
			p.planStartup(f.at)
			if p.startup != startupUpgrades || p.hero.latest.frame.id != f.id {
				t.Fatalf("stale pool affected startup: phase=%v, hero frame=%v", p.startup, p.hero.latest.frame.id)
			}
			pool.frame = f
			pool.frame.id--
			p.reads.latest[autoClickerAnalysis] = pool
			p.planStartup(f.at)
			if p.startup != startupProgression {
				t.Fatal("empty pool on a stable frame delayed startup handoff")
			}
		})
	}
}

func TestStartupBulkWaitsForFooterPool(t *testing.T) {
	requireOCR(t)
	screen := loadTestImage(t, "../../testdata/hero-startup-zero.png")
	point, found, err := readHeroUpgradeButton(context.Background(), screen)
	if err != nil || !found {
		t.Fatal("native footer", found, err)
	}
	for _, tc := range []struct {
		name                              string
		pool                              autoClickerPool
		stale, changedMask, hold, timeout bool
	}{
		{name: "pending pool then footer", hold: true},
		{name: "stale empty pool then footer", pool: autoClickerPool{known: true, total: 3}, stale: true, hold: true},
		{name: "changed empty pool mask then footer", pool: autoClickerPool{known: true, total: 3}, changedMask: true, hold: true},
		{name: "unreadable pool bounded fallback", hold: true, timeout: true},
		{name: "fresh empty pool", pool: autoClickerPool{known: true, total: 3}},
		{name: "sole clicker", pool: autoClickerPool{known: true, available: 1, total: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now()
			f := gameFrame{id: 3, generation: 1, layout: 1, at: now, image: screen, context: gameContext{known: true, heroes: true, bounds: screen.Bounds()}}
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true, autoClickers: true})
			p.frame, p.layout, p.generation = f, f.layout, f.generation
			p.startup, p.startupCheck, p.startupPassive = startupUpgrades, false, true
			footer := observation{frame: f, startup: startupUpgrades, found: true, upgradesKnown: true, point: point}
			p.reads.latest[heroAnalysis] = footer
			p.plan(now)
			a, ok := p.nextAction(now)
			if !ok || a.kind != buyHeroUpgrades {
				t.Fatal("bulk purchase before pool completion", a.kind, ok)
			}
			deadline := p.startupDeadline
			poolFrame := f
			if tc.stale {
				poolFrame.generation--
			}
			if tc.changedMask {
				s := image.NewRGBA(screen.Bounds())
				draw.Draw(s, s.Bounds(), screen, s.Bounds().Min, draw.Src)
				draw.Draw(s, autoClickerCountRegion(s), image.NewUniform(color.Black), image.Point{}, draw.Src)
				poolFrame.image = s
			}
			p.reads.latest[autoClickerAnalysis] = observation{frame: poolFrame, clickerPool: tc.pool}
			p.actionCompleted(actionResult{action: a, acted: true}, now)
			if !tc.hold {
				if p.startup != startupProgression {
					t.Fatal("ineligible fresh pool delayed handoff", p.startup)
				}
				return
			}
			if p.startup != startupUpgrades || p.clickers.footerPasses != 0 {
				t.Fatal("bulk purchase released footer reservation", p.startup, p.clickers.footerPasses)
			}
			// New footer reads cannot reset the deadline or repeat the ordinary input.
			for i := 1; i <= 2; i++ {
				f.id++
				f.at = now.Add(time.Duration(i) * time.Second)
				p.frame, footer.frame = f, f
				p.reads.latest[heroAnalysis] = footer
				p.plan(f.at)
				if a, ok := p.nextAction(f.at); ok && a.kind != clickMonster || p.startupDeadline != deadline || p.startup != startupUpgrades {
					t.Fatal("waiting pool repeated upgrade input or changed deadline")
				}
			}
			pool := autoClickerPool{known: true, available: 1, total: 3}
			if tc.timeout {
				p.plan(deadline.Add(time.Nanosecond))
				if p.startup != startupProgression || p.clickers.footerPasses != 1 {
					t.Fatal("footer fallback exceeded its bounded pass")
				}
				monster := image.Pt(screen.Bounds().Dx()*3/4, screen.Bounds().Dy()/2)
				if _, ok := p.clickers.command(f, pool, autoClickerMonster, monster); !ok {
					t.Fatal("bounded fallback retained the last spare")
				}
				return
			}
			p.reads.latest[autoClickerAnalysis] = observation{frame: f, clickerPool: pool}
			p.reads.latest[heroAnalysis] = footer
			p.plan(f.at)
			a, ok = p.nextAction(f.at)
			if !ok || a.kind != placeOwnedClicker || a.clicker.target != autoClickerUpgrades || a.point != point {
				t.Fatal("late known pool did not place footer before handoff", a.kind, a.clicker.target, ok)
			}
		})
	}
}

func TestAutoClickerFooterPendingAfterMonsterFailure(t *testing.T) {
	requireOCR(t)
	s := loadTestImage(t, "../../testdata/hero-startup-zero.png")
	point, found, err := readHeroUpgradeButton(context.Background(), s)
	if err != nil || !found {
		t.Fatal(err, found)
	}
	now := time.Now()
	c := gameContext{known: true, heroes: true, bounds: s.Bounds()}
	f := gameFrame{id: 3, at: now, image: s, context: c}
	pool := autoClickerPool{known: true, available: 1, total: 3}
	p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { return s, nil }}, pipelineReaders{
		context:      func(image.Image) (gameContext, error) { return c, nil },
		autoClickers: func(context.Context, gameFrame) (autoClickerPool, error) { return pool, nil },
	}, pipelineOptions{heroes: true, autoClickers: true})
	p.frame, p.startup, p.startupCheck = f, startupUpgrades, false
	p.clickers.blocked = true
	p.reads.latest[autoClickerAnalysis] = observation{frame: f, clickerPool: pool}
	p.reads.latest[heroAnalysis] = observation{frame: f, startup: startupUpgrades, found: true, upgradesKnown: true, point: point}
	p.plan(now)
	a, ok := p.nextAction(now)
	if !ok || a.kind != placeOwnedClicker || a.clicker.target != autoClickerUpgrades {
		t.Fatal("monster failure blocked footer queue", a.kind, ok)
	}
	p.clickers.sent(a.clicker, now)
	p.actionCompleted(actionResult{action: a, acted: true}, now)
	readAt := now.Add(time.Second)
	if err := p.capture(context.Background(), readAt); err != nil {
		t.Fatal(err)
	}
	job := <-p.reads.jobs[autoClickerAnalysis]
	if err := p.accept(context.Background(), p.analyze(context.Background(), autoClickerAnalysis, job), readAt); err != nil {
		t.Fatal(err)
	}
	if p.clickers.pending == nil || p.nextClickerRead != readAt.Add(300*time.Millisecond) {
		t.Fatal("monster backoff delayed pending footer acknowledgement")
	}
	p.frame.id++
	p.frame.at = readAt.Add(time.Second)
	pool.available = 0
	if err := p.accept(context.Background(), observation{kind: autoClickerAnalysis, frame: p.frame, clickerPool: pool}, p.frame.at); err != nil {
		t.Fatal(err)
	}
	if p.clickers.pending != nil || !p.clickers.upgrades || !p.clickers.blocked || p.startup != startupProgression {
		t.Fatal("footer acknowledgement lost monster failure ownership")
	}
}

func TestAutoClickerVisibleFooterBeforeHeroSetup(t *testing.T) {
	requireOCR(t)
	s := loadTestImage(t, "../../testdata/hero-post-transcension-start.png")
	c, err := recognizedGame(s)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	f := gameFrame{id: 1, at: now, image: s, context: c}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{autoClickers: readAutoClickerPool}, pipelineOptions{heroes: true, autoClickers: true})
	p.frame, p.startup, p.startupCheck = f, startupHeroes, false
	out := p.analyze(context.Background(), autoClickerAnalysis, analysisJob{frame: f, upgrades: true})
	if out.err != nil || !out.found || out.clickerPool.available != 2 {
		t.Fatalf("shared pool/footer read: %+v", out)
	}
	p.reads.latest[autoClickerAnalysis] = out
	p.planAutoClickers(now)
	a, ok := p.nextAction(now)
	if !ok || a.kind != placeOwnedClicker || a.clicker.target != autoClickerUpgrades {
		t.Fatalf("visible footer not assigned during hero setup: %+v %t", a, ok)
	}
	// Disabled upgrades still have a valid placement target.
	disabled := image.NewRGBA(s.Bounds())
	draw.Draw(disabled, disabled.Bounds(), s, s.Bounds().Min, draw.Src)
	region := heroUpgradeButtonRegion(s, out.point)
	for y := region.Min.Y; y < region.Max.Y; y++ {
		for x := region.Min.X; x < region.Max.X; x++ {
			r, g, b := rgb(s.At(x, y))
			if g > 100 && g > r+50 && g > b+50 {
				disabled.Set(x, y, color.RGBA{45, 60, 70, 255})
			}
		}
	}
	disabledFrame := f
	disabledFrame.image = disabled
	disabledOut := p.analyze(context.Background(), autoClickerAnalysis, analysisJob{frame: disabledFrame, upgrades: true})
	if disabledOut.err != nil || !disabledOut.found || absDiff(disabledOut.point.Y, out.point.Y) > 4 {
		t.Fatalf("disabled footer missed during hero setup: %+v", disabledOut)
	}
	p.clickers.upgrades, p.clickers.footerAttempted = true, true
	out.found, out.clickerPool.available = false, 1
	p.reads.latest[autoClickerAnalysis] = out
	p.planAutoClickers(now)
	a, ok = p.nextAction(now)
	if !ok || a.kind != placeOwnedClicker || a.clicker.target != autoClickerMonster {
		t.Fatalf("last remaining clicker left unused: %+v %t", a, ok)
	}
}

func TestAutoClickerReserveRevalidatesQueuedPlacements(t *testing.T) {
	f := clickerPreparationFrame(t)
	footer, found, err := readHeroUpgradeButton(context.Background(), f.image)
	if err != nil || !found {
		t.Fatal("native footer missing", found, err)
	}
	monster := image.Pt(f.context.bounds.Dx()*3/4, f.context.bounds.Dy()/2)
	for _, target := range []autoClickerTarget{autoClickerMonster, autoClickerUpgrades} {
		for _, available := range []int{1, 2} {
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true, autoClickers: true})
			p.frame, p.generation, p.layout = f, f.generation, f.layout
			p.startup, p.startupCheck = noStartup, false
			point := footer
			if target == autoClickerMonster {
				point = monster
				p.clickers.footerAttempted = true
			}
			pool := autoClickerPool{known: true, available: available, total: 3}
			a, ok := p.clickers.command(f, pool, target, point)
			if !ok {
				t.Fatal("ordinary assignment was not planned", target, available)
			}
			p.enqueue(gameAction{kind: placeOwnedClicker, frame: f, point: point, clicker: a}, f.at)
			p.clickers.beginIdlePreparation(f)
			if _, ok := p.clickers.command(f, pool, target, point); ok != (available > 1) {
				t.Fatal("newly planned input did not honor the reserve", target, available, ok)
			}
			if _, ok := p.nextAction(f.at); ok != (available > 1) {
				t.Fatal("queued input did not honor the newly activated reserve", target, available, ok)
			}
			if _, exists := p.queue[placeOwnedClicker]; exists {
				t.Fatal("submitted or rejected placement remained queued")
			}
		}
	}
}

func TestAutoClickerPlanningRejectsStalePoolContext(t *testing.T) {
	f := clickerPreparationFrame(t)
	for _, mutation := range []func(*gameFrame){
		func(f *gameFrame) { f.generation++ },
		func(f *gameFrame) { f.layout++ },
		func(f *gameFrame) { f.id++ },
		func(f *gameFrame) { f.id = 0 },
		func(f *gameFrame) { f.context.window = "another window" },
	} {
		p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{autoClickers: true})
		p.frame = f
		before := f
		mutation(&before)
		p.reads.latest[autoClickerAnalysis] = observation{frame: before, clickerPool: autoClickerPool{known: true, available: 3, total: 3}}
		p.planAutoClickers(f.at)
		if _, exists := p.queue[placeOwnedClicker]; exists {
			t.Fatal("pool OCR from another frame context authorized placement")
		}
	}
}
