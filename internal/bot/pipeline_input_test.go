package bot

import (
	"errors"
	"image"
	"testing"
)

func TestCompoundInputStopsAtFirstFailure(t *testing.T) {
	failure := errors.New("button release failed")
	for _, tc := range []struct {
		name   string
		step   mercenaryStep
		failAt int
		want   string
	}{
		{"collect and start", claimAndOpenMercenaryQuest, 0, "CCP"},
		{"collect failed", claimAndOpenMercenaryQuest, 1, "C"},
		{"start failed", claimAndOpenMercenaryQuest, 2, "CC"},
		{"confirm once without parking", confirmMercenaryRecovery, 0, "C"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			controls := &pauseControl{}
			a := gameAction{kind: handleMercenary, frame: testPipelineFrame(), point: image.Pt(17, 26), mercenary: mercenaryCommand{step: tc.step}}
			var events string
			record := func(event string, got, want image.Point) error {
				t.Helper()
				if got != want {
					t.Fatalf("point %v, want %v", got, want)
				}
				if controls.mu.TryLock() {
					controls.mu.Unlock()
					t.Fatal("gesture escaped the pause guard")
				}
				events += event
				if len(events) == tc.failAt {
					return failure
				}
				return nil
			}
			input := heroInput{
				click: func(pt image.Point) error { return record("C", pt, a.point) },
				move:  func(pt image.Point) error { return record("P", pt, parkPoint(a.frame.context.bounds)) },
			}
			p := newGamePipeline(controls, input, pipelineReaders{}, pipelineOptions{})
			p.frame = a.frame
			acted, err := p.execute(t.Context(), a)
			if events != tc.want || acted != (tc.failAt == 0) || errors.Is(err, failure) != (tc.failAt != 0) {
				t.Fatalf("events %q, acted %v, error %v", events, acted, err)
			}
		})
	}
}
