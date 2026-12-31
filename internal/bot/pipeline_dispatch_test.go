package bot

import (
	"context"
	"image"
	"testing"
	"testing/synctest"
	"time"
)

func TestPipelineStatsQueueStartsAfterPlanning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{
			stats: true, monster: true, clickInterval: time.Millisecond,
		})
		p.frame = testPipelineFrame()
		planning := time.Now()
		time.Sleep(100 * time.Millisecond)
		queued := time.Now()
		p.planMonsterAssist(planning)
		time.Sleep(20 * time.Millisecond)
		p.frame.id++
		p.planMonsterAssist(time.Now())
		a := p.queue[clickMonster]
		if a.frame.id != p.frame.id || a.queuedAt != queued {
			t.Errorf("replacement has frame %d and wait %v, want latest frame and 20ms", a.frame.id, time.Since(a.queuedAt))
		}
		// Tree input goes straight to dispatch, without a map entry.
		p.treeActive = true
		p.nextCapture = time.Now().Add(time.Second)
		p.nextMonster = time.Time{}
		tree, ok := p.nextAction(planning)
		if !ok || tree.kind != clickTree || tree.queuedAt != time.Now() {
			t.Errorf("direct dispatch measured planning as a wait: %v", time.Since(tree.queuedAt))
		}
	})
}

func TestSkillExpiryIndependentOfPickups(t *testing.T) {
	for _, tc := range []struct {
		name                string
		interval, detection time.Duration
	}{
		{"normal", time.Second, 0},
		{"infrequent", 10 * time.Second, 0},
		{"slow", time.Second, 4 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{skills: true, fishInterval: tc.interval})
			now := time.Now()
			p.frame = testPipelineFrame()
			p.frame.context.heroes = true
			p.frame.id = 10
			p.layout = p.frame.layout
			p.reads.latest[fishAnalysis].elapsed = tc.detection
			// A delayed read is still the newest skill result. All other
			// observations are current and the tab has not changed.
			accept := func(id uint64, age time.Duration) {
				t.Helper()
				f := p.frame
				f.id, f.at = id, now.Add(-age)
				if err := p.accept(t.Context(), observation{kind: skillAnalysis, frame: f, skills: skillsReady(1)}, now); err != nil {
					t.Fatal(err)
				}
				p.plan(now)
			}
			accept(1, 4*time.Second)
			if a, ok := p.nextAction(now); ok {
				t.Fatalf("dispatched action %d from a stale skill reading", a.kind)
			}
			accept(2, time.Second)
			if a, ok := p.nextAction(now); !ok || a.kind != castSkill || a.key != 1 || a.frame.id != 2 {
				t.Fatal("fresh skill reading did not recover")
			}
		})
	}
}

func TestDelayedHeroReadNeedsCurrentRow(t *testing.T) {
	frame := startupFrame(t, "../../testdata/hero-tsuchi-x1.png")
	readers := heroReaders{
		gold:  func(context.Context, image.Image) (float64, error) { return 100, nil },
		price: func(context.Context, image.Image, image.Point) (float64, error) { return 102, nil },
		level: func(context.Context, image.Image, image.Point) (int, error) { return 100, nil },
	}
	hero, err := readHeroObservation(t.Context(), frame, readers, nil)
	if err != nil || !hero.found || !hero.owned {
		t.Fatalf("missing hero in reference row: %v", err)
	}
	for _, tc := range []struct {
		name                     string
		age, read                time.Duration
		noRefresh, changed, want bool
	}{
		{name: "slow read", age: 4 * time.Second, read: 4 * time.Second, want: true},
		{name: "slow queue", age: 4 * time.Second, read: 50 * time.Millisecond},
		{name: "expired read", age: 6 * time.Second, read: 6 * time.Second},
		{name: "no fresh capture", age: 4 * time.Second, read: 4 * time.Second, noRefresh: true},
		{name: "hidden row", age: 4 * time.Second, read: 4 * time.Second, changed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := frame.at.Add(tc.age)
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true})
			p.startupCheck = false
			p.frame = frame
			if !tc.noRefresh {
				p.frame.at = now
				p.frame.id++
			}
			if tc.changed {
				p.frame.image = image.NewRGBA(frame.image.Bounds())
			}
			out := observation{kind: heroAnalysis, frame: frame, hero: hero, elapsed: tc.read}
			if err := p.accept(t.Context(), out, now); err != nil {
				t.Fatal(err)
			}
			p.plan(now)
			a, ok := p.nextAction(now)
			if (ok && a.kind == buyHero) != tc.want {
				t.Fatalf("hero purchase=%t, want %t", ok && a.kind == buyHero, tc.want)
			}
		})
	}
}

func TestFirstAscensionDispatchUsesUnlockDeadline(t *testing.T) {
	f := ascensionUnlockFixture(t, "../../testdata/hero-startup-fisherman-after.png", 943, true)
	hero := heroObservation{frame: f, button: image.Pt(f.image.Bounds().Dx()*8/100, 943), found: true, owned: true, x1: true, level: 149}
	if !ascensionUnlockHeroStable(hero, f) {
		t.Fatal("missing Amenhotep control")
	}
	for _, age := range []time.Duration{4 * time.Second, 6 * time.Second} {
		now := f.at.Add(age)
		p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{ascension: true, fishInterval: 2 * time.Second})
		p.ascension.firstRun, p.ascension.highestZone = true, 131
		p.ascension.unlock.hero = hero
		p.frame = f
		p.frame.id++
		p.frame.at = now
		p.planFirstAscension(now)
		a, ok := p.nextAction(now)
		if (ok && a.kind == buyHero && a.unlock) != (age < 5*time.Second) {
			t.Errorf("unlock action at %v: kind=%v, allowed=%t", age, a.kind, ok)
		}
	}
}

func TestExpiredAscensionConfirmationRequestsFreshRead(t *testing.T) {
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{ascension: true})
	now := time.Now()
	p.frame = testPipelineFrame()
	p.frame.context.ascension = true
	p.layout = p.frame.layout
	old := p.frame
	old.at = now.Add(-4 * time.Second)
	p.frame.id++
	p.ascension = ascensionPlanner{
		active: true, step: confirmAscension, latest: ascensionObservation{frame: old},
		nextRead: now.Add(time.Second), deadline: now.Add(10 * time.Second),
	}
	p.enqueue(gameAction{kind: handleAscension, frame: old, ascension: confirmAscension})
	if _, ok := p.nextAction(now); ok {
		t.Fatal("sent a stale confirmation")
	}
	p.scheduleTransactionReads(now)
	select {
	case job := <-p.reads.jobs[ascensionAnalysis]:
		if job.frame.id != p.frame.id || p.ascension.latest.frame.id != 0 || p.ascension.step != confirmAscension {
			t.Fatal("lost the transaction or reused an expired observation")
		}
	default:
		t.Fatal("stale confirmation blocked a new dialog read")
	}
}

func TestPipelineLateReadKeepsReplacementSlot(t *testing.T) {
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true})
	p.frame = testPipelineFrame()
	p.layout = p.frame.layout
	submit := func(kind analysisKind) observation {
		t.Helper()
		if !p.reads.submit(kind, analysisJob{frame: p.frame}) {
			t.Fatal("read blocked", kind)
		}
		job := <-p.reads.jobs[kind]
		return observation{kind: kind, readID: job.readID, frame: job.frame}
	}
	old := submit(heroAnalysis)
	p.invalidateReads(heroAnalysis)
	p.frame.id++
	fresh, other := submit(heroAnalysis), submit(ascensionAnalysis)
	if err := p.accept(t.Context(), old, time.Now()); err != nil {
		t.Fatal(err)
	}
	if p.reads.pending[heroAnalysis] != fresh.readID || p.hero.latest.frame.id != 0 {
		t.Fatal("old result replaced the current hero scan")
	}
	if !p.reads.finish(&fresh, p.generation, p.layout) || p.reads.pending[heroAnalysis] != 0 || p.reads.pending[ascensionAnalysis] != other.readID {
		t.Fatal("completion must release only the matching reader")
	}
}
