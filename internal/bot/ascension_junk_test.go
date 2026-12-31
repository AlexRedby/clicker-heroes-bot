package bot

import (
	"context"
	"errors"
	"image"
	"testing"
	"testing/synctest"
	"time"
)

func TestAscensionDialogDeadline(t *testing.T) {
	for _, tc := range []struct {
		file   string
		step   ascensionStep
		cancel navigationStep
	}{
		{"ascension-junk.png", salvageAscensionJunk, navigationJunk},
		{"ascension-confirm.png", confirmAscension, navigationAscension},
	} {
		t.Run(tc.file, func(t *testing.T) {
			screen := loadTestImage(t, "../../testdata/"+tc.file)
			c, err := recognizedGame(screen)
			if err != nil || !c.known {
				t.Fatal("dialog not recognized", err)
			}
			frame := gameFrame{id: 2, image: screen, context: c}
			dialog, err := readAscensionObservation(t.Context(), frame)
			if err != nil || !dialog.confirm || !dialog.no {
				t.Fatal("expected both dialog buttons", err)
			}
			t.Run("late recognition", func(t *testing.T) {
				p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{ascension: true})
				p.ascension.firstRun, p.ascension.highestZone = true, 131
				p.ascension.sent(openAscension, 1, time.Now())
				now := p.ascension.deadline
				out := dialog
				out.frame.at = now.Add(-time.Millisecond)
				p.frame = out.frame
				p.acceptAscension(observation{ascension: out, frame: out.frame}, now)
				p.plan(now)
				a, ok := p.nextAction(now)
				if p.ascension.active || !ok || a.kind != navigateGame || a.navigation != tc.cancel {
					t.Fatal("late dialog renewed permission instead of recovering through No")
				}
				if !p.ascension.firstRun || p.ascension.highestZone != 131 || !p.ascension.nextCheck.Equal(now.Add(time.Minute)) {
					t.Fatal("late dialog lost run identity or retry delay")
				}
			})
			synctest.Test(t, func(t *testing.T) {
				now := time.Now()
				p := newGamePipeline(&pauseControl{}, heroInput{click: func(image.Point) error {
					t.Error("expired dialog reached input")
					return nil
				}}, pipelineReaders{}, pipelineOptions{ascension: true, windowed: true})
				out := dialog
				out.frame.at = now
				p.frame = out.frame
				p.ascension.sent(openAscension, 1, now.Add(-time.Second))
				p.ascension.observe(out, nil, now)
				p.plan(now)
				a, ok := p.nextAction(now)
				if !ok || a.kind != handleAscension || a.ascension != tc.step {
					t.Fatal("owned dialog did not authorize the expected step")
				}
				// The frame itself stays fresh while permission to confirm expires.
				p.ascension.deadline = now.Add(time.Millisecond)
				time.Sleep(time.Millisecond)
				p.enqueue(a)
				if _, ok := p.nextAction(time.Now()); ok {
					t.Error("expired confirmation left the queue")
				}
				if acted, err := p.execute(t.Context(), a); acted || !errors.Is(err, errInputContext) {
					t.Errorf("expired input: acted=%t err=%v", acted, err)
				}
			})
		})
	}
}

func TestAscensionJunkOwnedContinuation(t *testing.T) {
	now := time.Now()
	screen := loadTestImage(t, "../../testdata/ascension-junk.png")
	frame := gameFrame{id: 2, image: screen, context: gameContext{known: true, bounds: screen.Bounds()}}
	out, err := readAscensionObservation(context.Background(), frame)
	if err != nil || !out.junk || !out.confirm || !out.no {
		t.Fatalf("junk observation: %+v %v", out, err)
	}
	for _, initialStep := range []ascensionStep{openAscension, confirmAscension, waitAscensionReset} {
		for _, directDialog := range []bool{false, true} {
			p := ascensionPlanner{}
			p.sent(openAscension, 1, now)
			p.step = initialStep
			p.observe(out, nil, now)
			if p.step != salvageAscensionJunk {
				t.Fatal("owned blocker not salvaged")
			}
			point, found, err := ascensionActionPoint(screen, p.step)
			if err != nil || !found || point != image.Pt(1040, 871) {
				t.Fatalf("native Yes: %v %v %v", point, found, err)
			}
			action := gameAction{kind: handleAscension, frame: frame, ascension: p.step, point: point}
			if !ascensionActionStable(action, frame) {
				t.Fatal("native salvage action rejected")
			}
			p.sent(salvageAscensionJunk, frame.id, now)
			for i := 0; i < 3; i++ {
				out.frame.id++
				p.observe(out, nil, now)
				if p.step != waitAscensionJunk {
					t.Fatal("unchanged prompt replayed Yes")
				}
				if _, found, err := ascensionActionPoint(screen, p.step); found || err != nil {
					t.Fatal("waiting state has input")
				}
			}
			p.observe(ascensionObservation{frame: gameFrame{id: 7}}, errors.New("unreadable"), now)
			if p.step != waitAscensionJunk {
				t.Fatal("unknown frame advanced salvage")
			}
			if !directDialog {
				heroes := gameFrame{id: 8, context: gameContext{known: true, heroes: true}}
				p.observe(ascensionObservation{frame: heroes, zone: 19059}, nil, now)
				if p.step != openAscension || !p.junkReopened || !p.junkSalvaged {
					t.Fatal("did not reopen while retaining salvage ownership")
				}
				p.sent(openAscension, heroes.id, now)
			}
			dialog := gameFrame{id: 9, context: gameContext{known: true, ascension: true}}
			p.observe(ascensionObservation{frame: dialog, confirm: true, no: true}, nil, now)
			if p.step != confirmAscension {
				t.Fatal("normal controls not independently verified after salvage")
			}
			p.sent(confirmAscension, dialog.id, now)
			reset := gameFrame{id: 10, context: gameContext{known: true, heroes: true}}
			if !p.observe(ascensionObservation{frame: reset, zone: 1}, nil, now) {
				t.Fatal("post-salvage Ascension not completed")
			}
		}
	}
}

func TestAscensionJunkOrphanPauseAndSecondBlocker(t *testing.T) {
	now := time.Now()
	screen := loadTestImage(t, "../../testdata/ascension-junk.png")
	frame := gameFrame{id: 2, image: screen, context: gameContext{known: true, bounds: screen.Bounds()}}
	out, err := readAscensionObservation(context.Background(), frame)
	if err != nil {
		t.Fatal(err)
	}
	p := ascensionPlanner{}
	p.sent(openAscension, 1, now)
	p.observe(out, nil, now)
	yes, found, err := ascensionActionPoint(screen, p.step)
	if err != nil || !found {
		t.Fatal("salvage point missing")
	}
	action := gameAction{kind: handleAscension, frame: frame, point: yes, ascension: salvageAscensionJunk}
	afterPause := frame
	afterPause.generation++
	if ascensionActionStable(action, afterPause) {
		t.Fatal("F8 kept stale salvage Yes")
	}
	controls := &pauseControl{}
	pipeline := newGamePipeline(controls, heroInput{click: func(image.Point) error { t.Fatal("F8 clicked salvage Yes"); return nil }}, pipelineReaders{}, pipelineOptions{})
	controls.toggle()
	if acted, err := pipeline.execute(context.Background(), action); acted || err != nil {
		t.Fatal("F8 allowed stale salvage input")
	}
	p.interrupt()
	p.observe(out, nil, now)
	if p.step != cancelAscension || !p.active {
		t.Fatal("orphan blocker was not cancelled")
	}
	no, found, err := ascensionActionPoint(screen, p.step)
	if err != nil || !found || no == yes {
		t.Fatal("orphan chose Yes")
	}
	p.sent(cancelAscension, frame.id, now)
	out.frame.id++
	p.observe(out, nil, now)
	if !p.active || p.latest.frame.id != 0 {
		t.Fatal("delayed orphan No replayed")
	}
	p.observe(ascensionObservation{frame: gameFrame{id: 4, context: gameContext{known: true, heroes: true}}, zone: 19059}, nil, now)
	if p.active {
		t.Fatal("closed orphan retained ownership")
	}
	p = ascensionPlanner{junkSalvaged: true, junkReopened: true}
	p.sent(openAscension, 4, now)
	out.frame.id = 5
	p.observe(out, nil, now)
	if p.step != cancelAscension {
		t.Fatal("second blocker allowed another salvage")
	}
}
