package bot

import (
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPipelineOCRTimeoutRetriesFreshFrameOnce(t *testing.T) {
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true, progression: true})
	p.frame = testPipelineFrame()
	p.frame.context.heroes, p.layout, p.startupCheck = true, p.frame.layout, false
	now := p.frame.at
	accept := func(kind analysisKind, err error) time.Duration {
		t.Helper()
		p.frame.id++
		p.frame.at = now
		out := observation{kind: kind, frame: p.frame, hero: heroObservation{frame: p.frame}, err: err}
		if e := p.accept(t.Context(), out, now); e != nil {
			t.Fatal(e)
		}
		next := p.nextProgression
		if kind == heroAnalysis {
			next = p.hero.nextScan
		}
		if err != nil && (p.reads.latest[kind].frame.id != 0 || p.reads.minFrame[kind] <= p.frame.id) {
			t.Fatalf("failed %v result allowed a stale read", kind)
		}
		return next.Sub(now)
	}
	timeout := errors.Join(errors.New("hero gold"), context.DeadlineExceeded)
	p.progression.wantAction = true
	p.queue[enableProgression] = gameAction{kind: enableProgression, frame: p.frame}
	p.queue[buyHero] = gameAction{kind: buyHero, frame: p.frame}
	for _, kind := range []analysisKind{heroAnalysis, progressionAnalysis} {
		if delay := accept(kind, timeout); delay != 2*time.Second {
			t.Fatalf("first %v timeout delayed by %s", kind, delay)
		}
	}
	if len(p.queue) != 0 || p.progression.wantAction || p.hero.latest.frame.id != 0 {
		t.Fatal("actions survived a failed read")
	}
	now = now.Add(2 * time.Second)
	for _, kind := range []analysisKind{heroAnalysis, progressionAnalysis} {
		if delay := accept(kind, timeout); delay != 30*time.Second {
			t.Fatalf("repeated %v timeout delayed by %s", kind, delay)
		}
		now = now.Add(30 * time.Second)
		accept(kind, nil)
		if delay := accept(kind, timeout); delay != 2*time.Second {
			t.Fatalf("retry not restored after successful %v read: %s", kind, delay)
		}
		now = now.Add(2 * time.Second)
		if delay := accept(kind, errUnreadableGameNumber); delay != 30*time.Second {
			t.Fatalf("invalid number used a short timeout retry for %v", kind)
		}
	}
}

func TestPipelineTimeoutReschedulesSameRead(t *testing.T) {
	f := testPipelineFrame()
	f.context.heroes = true
	p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { return f.image, nil }},
		pipelineReaders{context: func(image.Image) (gameContext, error) { return f.context, nil }},
		pipelineOptions{heroes: true, progression: true, fishInterval: time.Second})
	p.startupCheck = false
	capture := func(now time.Time) {
		t.Helper()
		if err := p.capture(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		if len(p.reads.jobs[skillAnalysis]) == 0 {
			t.Fatal("missing shared skill frame")
		}
		skill := <-p.reads.jobs[skillAnalysis]
		if err := p.accept(t.Context(), observation{kind: skillAnalysis, frame: skill.frame}, now); err != nil {
			t.Fatal(err)
		}
	}
	now := f.at
	capture(now)
	if len(p.reads.jobs[heroAnalysis]) == 0 || len(p.reads.jobs[progressionAnalysis]) == 0 {
		t.Fatal("initial reads not scheduled")
	}
	hero, zone := <-p.reads.jobs[heroAnalysis], <-p.reads.jobs[progressionAnalysis]
	if !hero.upgrades || zone.modeOnly {
		t.Fatal("expected ordinary upgrade and numeric zone reads")
	}
	capture(now.Add(2500 * time.Millisecond))
	if len(p.reads.jobs[progressionAnalysis]) != 0 {
		t.Error("queued duplicate zone OCR while the worker was busy")
	}
	now = now.Add(3 * time.Second)
	for _, out := range []observation{
		{kind: heroAnalysis, frame: hero.frame, readID: hero.readID, upgrades: true, err: context.DeadlineExceeded},
		{kind: progressionAnalysis, frame: zone.frame, readID: zone.readID, err: context.DeadlineExceeded},
	} {
		if err := p.accept(t.Context(), out, now); err != nil {
			t.Fatal(err)
		}
	}
	capture(now.Add(time.Second))
	if len(p.reads.jobs[heroAnalysis]) != 0 || len(p.reads.jobs[progressionAnalysis]) != 0 {
		t.Error("scheduled OCR before the retry delay")
	}
	capture(now.Add(2 * time.Second))
	if len(p.reads.jobs[heroAnalysis]) == 0 || len(p.reads.jobs[progressionAnalysis]) == 0 {
		t.Fatal("missing fresh retry")
	}
	hero, zone = <-p.reads.jobs[heroAnalysis], <-p.reads.jobs[progressionAnalysis]
	if !hero.upgrades || zone.modeOnly || hero.frame.id != p.frame.id || zone.frame.id != p.frame.id {
		t.Fatalf("wrong retry job: upgrades=%v modeOnly=%v hero=%d zone=%d now=%d", hero.upgrades, zone.modeOnly, hero.frame.id, zone.frame.id, p.frame.id)
	}
	// Discard the outstanding retry on F8. A late reply cannot mark the
	// next session as timed out or release a job from its new generation.
	p.controls.toggle()
	p.controls.toggle()
	p.reset(p.controls.snapshot())
	capture(now.Add(3 * time.Second))
	if len(p.reads.jobs[progressionAnalysis]) != 1 {
		t.Fatal("a cancelled zone read blocked the next run")
	}
	fresh := <-p.reads.jobs[progressionAnalysis]
	if err := p.accept(t.Context(), observation{kind: progressionAnalysis, frame: zone.frame, readID: zone.readID, err: context.DeadlineExceeded}, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if fresh.frame.generation == zone.frame.generation || p.reads.pending[progressionAnalysis] != fresh.readID || p.reads.latest[progressionAnalysis].err != nil {
		t.Fatal("late timeout affected the new read after resume")
	}
}

func TestHeroUnreadableDiagnosticsUseSharedFrame(t *testing.T) {
	screen := loadTestImage(t, "../../testdata/hero-startup-gold.png")
	now := time.Now()
	captures := 0
	p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { captures++; return screen, nil }}, pipelineReaders{}, pipelineOptions{heroes: true})
	p.startup, p.layout = startupHeroes, 1
	frame := gameFrame{id: 1, layout: 1, at: now, image: screen, context: gameContext{known: true, heroes: true, bounds: screen.Bounds()}}
	readError := errors.New("startup HIRE caption unreadable")
	accept := func(err error) {
		t.Helper()
		p.frame = frame
		if e := p.accept(context.Background(), observation{kind: heroAnalysis, startup: startupHeroes, frame: frame, hero: heroObservation{frame: frame, startup: true}, err: err}, frame.at); e != nil {
			t.Fatal(e)
		}
		frame.id++
		frame.at = frame.at.Add(time.Second)
	}
	accept(readError)
	if len(p.diagnostics) != 1 || captures != 0 {
		t.Fatalf("diagnostics=%d captures=%d", len(p.diagnostics), captures)
	}
	diagnostic := <-p.diagnostics
	if p.hero.lastReadError != readError.Error() {
		t.Fatal("diagnostic lost the read error")
	}
	// The queued writer must retain the original pixels even after more observations.
	frame.image = image.NewRGBA(screen.Bounds())
	accept(readError)
	p.hero.interrupt()
	accept(readError)
	if len(p.diagnostics) != 0 {
		t.Fatal("unchanged read failure saved repeatedly or after F8")
	}
	accept(nil)
	accept(readError)
	if len(p.diagnostics) != 1 || captures != 0 {
		t.Fatal("recovered reader did not start a new failure episode")
	}
	<-p.diagnostics
	accept(errors.New("startup hero name unreadable"))
	if len(p.diagnostics) != 1 {
		t.Fatal("changed read failure was not recorded")
	}
	blocked := errors.New("startup caption crop unreadable")
	accept(blocked)
	<-p.diagnostics
	accept(blocked)
	if len(p.diagnostics) != 1 {
		t.Fatal("busy worker permanently suppressed new failure evidence")
	}

	t.Chdir(t.TempDir())
	diagnostic()
	paths, err := filepath.Glob("artifacts/hero-unreadable-*.png")
	if err != nil || len(paths) != 1 {
		t.Fatalf("saved failure frames: %v %v", paths, err)
	}
	f, err := os.Open(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	saved, err := png.Decode(f)
	if err != nil || saved.Bounds() != screen.Bounds() {
		t.Fatalf("saved frame bounds: %v", err)
	}
	r, g, b, a := screen.At(204, 655).RGBA()
	sr, sg, sb, sa := saved.At(204, 655).RGBA()
	if r != sr || g != sg || b != sb || a != sa {
		t.Fatal("diagnostic changed the screenshot")
	}
}
