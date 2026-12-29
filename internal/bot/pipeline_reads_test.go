package bot

import (
	"context"
	"errors"
	"image"
	"testing"
	"testing/synctest"
	"time"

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

func TestPipelineSlowClicksYieldToFinishedReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := testPipelineFrame()
		started, clicked := make(chan struct{}), make(chan struct{})
		fish := image.Pt(20, 20)
		collected := errors.New("collected fish")
		clicks := 0
		p := newGamePipeline(&pauseControl{}, heroInput{
			capture: func() (image.Image, error) { return f.image, nil },
			bind: func(viewportGeometry) heroInput {
				<-started
				return heroInput{
					monsterClick: func(image.Point) error {
						clicks++
						if clicks > 1 {
							return errors.New("repeated input before processing the ready observation")
						}
						close(clicked)
						time.Sleep(250 * time.Millisecond)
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
			pickups: func(image.Image) (vision.Pickups, error) {
				close(started)
				<-clicked
				return vision.Pickups{Fish: &fish}, nil
			},
		}, pipelineOptions{monster: true, monsterPoint: image.Pt(75, 50), clickInterval: 100 * time.Millisecond, fishInterval: time.Second})
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := p.run(ctx); !errors.Is(err, collected) || clicks != 1 || p.metrics.actions != 1 {
			t.Fatalf("scan must be consumed after acknowledgement and before the next gesture: err=%v clicks=%d acknowledged=%d", err, clicks, p.metrics.actions)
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
		}, pipelineOptions{skills: true})
		p.reads.latest[skillAnalysis] = observation{frame: f, skills: skillsReady(1)}
		f.id++
		p.frame, p.layout, p.nextCapture = f, f.layout, f.at.Add(time.Second)
		p.reads.submit(skillAnalysis, analysisJob{frame: f})
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := p.run(ctx); err != nil {
			t.Fatal(err)
		}
		if p.skill.pending == nil || !p.awaitingFrame || p.metrics.actions != 1 || p.metrics.dropped != 1 {
			t.Fatalf("early reply changed the pending key before a fresh frame: pending=%v awaiting=%v actions=%d dropped=%d", p.skill.pending, p.awaitingFrame, p.metrics.actions, p.metrics.dropped)
		}
	})
}
