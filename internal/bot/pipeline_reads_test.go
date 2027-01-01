package bot

import (
	"context"
	"errors"
	"image"
	"testing"
	"testing/synctest"
	"time"

	"clicker-heroes-bot/internal/ocr"
	"clicker-heroes-bot/internal/vision"
	"clicker-heroes-bot/internal/windowcapture"
)

func TestProgressionModeAndZoneShareFrameWithoutSharingCompletion(t *testing.T) {
	for _, order := range []string{"mode already received", "mode still running"} {
		t.Run(order, func(t *testing.T) {
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{
				progression: func(_ context.Context, _ gameFrame, _ [9]skillState, modeOnly bool) (progressionState, error) {
					state := progressionState{Known: true, Enabled: true}
					if !modeOnly {
						state.Zone = 198
					}
					return state, nil
				},
			}, pipelineOptions{progression: true})
			p.frame = testPipelineFrame()
			p.layout = p.frame.layout
			now := p.frame.at
			submit := func(modeOnly bool) analysisJob {
				t.Helper()
				p.scheduleProgressionRead(now, analysisJob{frame: p.frame, modeOnly: modeOnly}, 150*time.Millisecond)
				select {
				case job := <-p.reads.jobs[progressionAnalysis]:
					return job
				default:
					t.Fatal("no progression read scheduled")
					return analysisJob{}
				}
			}
			accept := func(job analysisJob) {
				t.Helper()
				if err := p.accept(t.Context(), p.analyze(t.Context(), progressionAnalysis, job), now); err != nil {
					t.Fatal(err)
				}
			}
			mode := submit(true)
			if order == "mode already received" {
				accept(mode)
			}
			now = now.Add(time.Second)
			zone := submit(false)
			if order == "mode still running" {
				accept(mode)
				if p.reads.pending[progressionAnalysis] == 0 {
					t.Fatal("mode completion released the numeric read for the same frame")
				}
			}
			accept(zone)
			if p.reads.pending[progressionAnalysis] != 0 || p.reads.latest[progressionAnalysis].progression.Zone != 198 {
				t.Fatal("the mode result hid a complete zone reading for the same frame")
			}
		})
	}
}

func TestLatestReadsReleasePixelsAfterHandoff(t *testing.T) {
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{
		skills: true, progression: true, mercenaries: true,
	})
	f := testPipelineFrame()
	f.context.heroes = true
	p.frame, p.layout = f, f.layout
	accept := func(out observation) {
		t.Helper()
		if err := p.accept(t.Context(), out, out.frame.at); err != nil {
			t.Fatal(err)
		}
		cached := &p.reads.latest[out.kind]
		if cached.frame.image != nil || cached.mercenary.frame.image != nil {
			t.Errorf("%s cache retained the screenshot", pipelineAnalyzerNames[out.kind])
		}
		if cached.frame.id != out.frame.id || cached.frame.at != out.frame.at || cached.frame.context != out.frame.context {
			t.Fatal("lost the original frame identity")
		}
	}
	target := image.Pt(12, 13)
	accept(observation{kind: fishAnalysis, frame: f, found: true, point: target})
	accept(observation{kind: skillAnalysis, frame: f, skills: skillsReady(1)})
	var job analysisJob
	select {
	case job = <-p.reads.jobs[progressionAnalysis]:
	default:
		t.Fatal("skill read did not schedule zone recognition")
	}
	if job.frame.image != f.image || job.skills != skillsReady(1) {
		t.Fatal("dependent zone read lost its immutable source")
	}
	accept(observation{kind: progressionAnalysis, frame: job.frame, readID: job.readID,
		progression: progressionState{Known: true, Enabled: true, Zone: 170}})
	if p.fishTarget == nil || *p.fishTarget != target || p.reads.latest[progressionAnalysis].progression.Zone != 170 ||
		p.reads.latest[skillAnalysis].skills != job.skills || p.frame.image != f.image {
		t.Fatal("caching changed the current frame or discarded planning data")
	}
	accept(observation{kind: mercenaryAnalysis, frame: f, mercenary: mercenaryObservation{frame: f, notify: true}})
	if p.mercenary.latest.frame.image != nil {
		t.Error("unconfirmed notification retained the Heroes screen")
	}
	f.id++
	p.frame = f
	accept(observation{kind: mercenaryAnalysis, frame: f, mercenary: mercenaryObservation{frame: f, notify: true}})
	if !p.mercenary.tabConfirmed || p.mercenary.latest.frame.image != f.image {
		t.Fatal("notification confirmation lost its source or previous evidence")
	}

	f.id++
	f.context.heroes, f.context.mercenaries = false, true
	p.frame = f
	accept(observation{kind: mercenaryAnalysis, frame: f, mercenary: mercenaryObservation{frame: f, readable: true}})
	if p.mercenary.latest.frame.image != f.image || p.mercenary.roster == nil || p.mercenary.roster.frame.image != f.image {
		t.Fatal("mercenary planner lost roster pixels needed before input")
	}
}

func TestLatestReadsKeepHeroPixelsWithTheirOwner(t *testing.T) {
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true})
	p.frame = testPipelineFrame()
	p.frame.context.heroes = true
	p.layout, p.startupCheck = p.frame.layout, false
	row := heroObservation{frame: p.frame, found: true, owned: true, gold: 100, nextPrice: 101}
	if err := p.accept(t.Context(), observation{kind: heroAnalysis, frame: p.frame, hero: row}, p.frame.at); err != nil {
		t.Fatal(err)
	}
	last := &p.reads.latest[heroAnalysis]
	if p.hero.latest.frame.id != 0 || last.hero.gold != row.gold || last.frame.image != nil || last.hero.frame.image != nil {
		t.Fatal("saving for a hero should keep the numbers without pinning the screen")
	}

	p.frame.id++
	row.frame, row.nextPrice = p.frame, 110
	if err := p.accept(t.Context(), observation{kind: heroAnalysis, frame: p.frame, hero: row}, p.frame.at); err != nil {
		t.Fatal(err)
	}
	if p.hero.latest.frame.image != row.frame.image {
		t.Fatal("the unconfirmed row needs its original pixels")
	}

	for _, stage := range []startupPhase{noStartup, startupUpgrades} {
		p.startup = stage
		p.frame.id++
		footer := observation{
			kind: heroAnalysis, frame: p.frame, hero: heroObservation{frame: p.frame},
			startup: stage, upgrades: stage == noStartup, upgradesKnown: true, found: true, point: image.Pt(5, 6),
		}
		if err := p.accept(t.Context(), footer, p.frame.at); err != nil {
			t.Fatal(err)
		}
		if last.frame.id != p.frame.id || last.frame.image != p.frame.image {
			t.Fatal("footer stability requires the original image")
		}
	}
}

func TestClickerReadCannotCrossPlacement(t *testing.T) {
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{
		autoClickers: func(context.Context, gameFrame) (autoClickerPool, error) {
			return autoClickerPool{known: true, available: 2, total: 3}, nil
		},
	}, pipelineOptions{autoClickers: true})
	p.frame = testPipelineFrame()
	p.frame.context.heroes, p.layout = true, p.frame.layout
	now := p.frame.at
	p.scheduleClickerRead(now)
	if len(p.reads.jobs[autoClickerAnalysis]) == 0 {
		t.Fatal("missing initial pool read")
	}
	job := <-p.reads.jobs[autoClickerAnalysis]
	p.actionCompleted(actionResult{action: gameAction{kind: placeOwnedClicker, frame: p.frame}, acted: true}, now)
	if err := p.accept(t.Context(), p.analyze(t.Context(), autoClickerAnalysis, job), now); err != nil {
		t.Fatal(err)
	}
	if p.reads.latest[autoClickerAnalysis].clickerPool.known {
		t.Fatal("accepted a pre-placement clicker count")
	}
}

func TestPendingHeroReadRevokedWithScreen(t *testing.T) {
	for _, reason := range []string{"failed capture", "pause", "layout change", "skill sent"} {
		t.Run(reason, func(t *testing.T) {
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true})
			p.frame = testPipelineFrame()
			p.frame.context.heroes, p.layout, p.startupCheck = true, p.frame.layout, false
			now := p.frame.at
			p.scheduleHeroRead(now)
			if p.reads.pending[heroAnalysis] == 0 || len(p.reads.jobs[heroAnalysis]) == 0 {
				t.Fatal("missing initial hero read")
			}
			switch reason {
			case "failed capture":
				p.captureFailed(now)
			case "pause":
				p.controls.toggle()
				p.reset(p.controls.snapshot())
			case "layout change":
				c := p.frame.context
				c.heroes, c.ancients = false, true
				p.changeScreen(c, now)
			case "skill sent":
				p.actionCompleted(actionResult{action: gameAction{kind: castSkill, frame: p.frame, key: 1, skills: skillsReady(1)}, acted: true}, now)
			}
			if p.reads.pending[heroAnalysis] != 0 || len(p.reads.jobs[heroAnalysis]) != 0 {
				t.Fatal("obsolete read kept a reservation or queued frame")
			}
		})
	}
}

func TestPipelineResumeInterruptsOldRecognition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := testPipelineFrame()
		started := make(chan context.Context, 1)
		p := newGamePipeline(&pauseControl{}, heroInput{
			capture: func() (image.Image, error) { return f.image, nil },
		}, pipelineReaders{
			context: func(image.Image) (gameContext, error) { return f.context, nil },
			pickups: func(image.Image, vision.FishScan) (vision.Pickups, error) { return vision.Pickups{}, nil },
			skills: func(ctx context.Context, _ image.Image) ([9]skillState, error) {
				started <- ctx
				// Stand in for a slow OCR process or a wait for a free OCR slot.
				return skillsReady(), waitInput(ctx, ocrFor(ctx).Timeout)
			},
		}, pipelineOptions{stats: true, skills: true, fishInterval: time.Second})
		const timeout = 5 * time.Second
		ctx, cancel := context.WithCancel(withOCR(t.Context(), ocr.Engine{Timeout: timeout}))
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- p.run(ctx) }()
		next := func() context.Context {
			t.Helper()
			select {
			case read := <-started:
				return read
			case <-time.After(time.Second):
				t.Fatal("no fresh read before the old OCR deadline")
				return nil
			}
		}
		old := next()
		p.controls.toggle()
		p.controls.toggle() // resume before the next coordinator tick
		fresh := next()
		if old.Err() != context.Canceled || fresh.Err() != nil {
			t.Fatalf("unexpected contexts after resume: old=%v new=%v", old.Err(), fresh.Err())
		}
		if engine := ocrFor(fresh); engine.Timeout != timeout || engine.RecordWait == nil || engine.RecordExecution == nil {
			t.Fatal("resumed reader lost OCR configuration or timing")
		}
		cancel()
		if err := <-done; err != nil || fresh.Err() != context.Canceled || p.actions != 0 {
			t.Fatalf("stop: err=%v read=%v actions=%d", err, fresh.Err(), p.actions)
		}
	})
}

func TestPipelineSlowClicksYieldToFinishedReads(t *testing.T) {
	t.Run("fish at capture boundary", func(t *testing.T) { testSlowClick(t, 250*time.Millisecond, false) })
	t.Run("skills before fish", func(t *testing.T) { testSlowClick(t, 215*time.Millisecond, true) })
}

func testSlowClick(t *testing.T, duration time.Duration, withSkills bool) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		f := testPipelineFrame()
		fishStarted, skillsStarted := make(chan struct{}), make(chan struct{})
		clicked := make(chan struct{})
		fish := image.Pt(20, 20)
		collected := errors.New("collected fish")
		clicks := 0
		p := newGamePipeline(&pauseControl{}, heroInput{
			capture: func() (image.Image, error) { return f.image, nil },
			bind: func(viewportGeometry) heroInput {
				<-fishStarted
				if withSkills {
					<-skillsStarted
				}
				return heroInput{
					monsterClick: func(image.Point) error {
						clicks++
						if clicks > 1 {
							return errors.New("repeated input before processing the ready observation")
						}
						close(clicked)
						time.Sleep(duration)
						return nil
					},
					click: func(pt image.Point) error {
						if pt != fish {
							return errors.New("unexpected target")
						}
						return collected
					},
				}
			},
		}, pipelineReaders{
			context: func(image.Image) (gameContext, error) { return f.context, nil },
			skills: func(context.Context, image.Image) ([9]skillState, error) {
				close(skillsStarted)
				<-clicked
				return skillsReady(), nil
			},
			pickups: func(image.Image, vision.FishScan) (vision.Pickups, error) {
				close(fishStarted)
				<-clicked
				if withSkills {
					time.Sleep(65 * time.Millisecond) // Both results wait behind the same gesture.
				}
				return vision.Pickups{Fish: &fish}, nil
			},
		}, pipelineOptions{skills: withSkills, monster: true, monsterPoint: image.Pt(75, 50), clickInterval: 100 * time.Millisecond, fishInterval: time.Second})
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := p.run(ctx); !errors.Is(err, collected) || clicks != 1 || p.actions != 1 {
			t.Fatalf("scan must be consumed after acknowledgement and before the next gesture: err=%v clicks=%d acknowledged=%d", err, clicks, p.actions)
		}
	})
}

func TestPipelineSkillReadDuringInputCannotUndoAcknowledgement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := testPipelineFrame()
		started, pressed := make(chan struct{}), make(chan struct{})
		p := newGamePipeline(&pauseControl{}, heroInput{
			capture:    func() (image.Image, error) { return nil, windowcapture.ErrNoFreshFrame },
			afterInput: func() {},
			bind: func(viewportGeometry) heroInput {
				<-started
				return heroInput{keyToggle: func(key, state string) error {
					if state == "down" {
						close(pressed)
					}
					return nil
				}}
			},
		}, pipelineReaders{
			skills: func(context.Context, image.Image) ([9]skillState, error) {
				close(started)
				<-pressed
				return [9]skillState{}, errors.New("pre-input read must be discarded")
			},
		}, pipelineOptions{skills: true, stats: true})
		p.reads.latest[skillAnalysis] = observation{frame: f, skills: skillsReady(1)}
		f.id++
		p.frame, p.layout, p.nextCapture = f, f.layout, f.at.Add(time.Second)
		p.reads.submit(skillAnalysis, analysisJob{frame: f})
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := p.run(ctx); err != nil {
			t.Fatal(err)
		}
		if p.skill.pending == nil || !p.awaitingFrame || p.actions != 1 || p.metrics.dropped != 1 {
			t.Fatalf("early reply changed the pending key before a fresh frame: pending=%v awaiting=%v actions=%d dropped=%d", p.skill.pending, p.awaitingFrame, p.actions, p.metrics.dropped)
		}
	})
}
