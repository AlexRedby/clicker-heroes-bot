package bot

import (
	"context"
	"errors"
	"image"
	"image/color"
	"os"
	"testing"
	"time"
)

type pauseProbeImage struct {
	image.Image
	controls        *pauseControl
	encoded, locked bool
}

func (im *pauseProbeImage) ColorModel() color.Model {
	if !im.encoded {
		im.encoded = true
		if im.controls.mu.TryLock() {
			im.controls.mu.Unlock()
		} else {
			im.locked = true
		}
	}
	return im.Image.ColorModel()
}

func TestSkillDiagnosticDefersEncodingPastPauseGuard(t *testing.T) {
	t.Chdir(t.TempDir())
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{skills: true})
	p.frame = testPipelineFrame()
	p.layout = p.frame.layout
	probe := &pauseProbeImage{Image: p.frame.image, controls: p.controls}
	p.frame.image = probe
	p.skill.sent(1, skillsReady(1), p.frame.id, time.Now())
	for range 3 {
		p.frame.id++
		if err := p.accept(t.Context(), observation{kind: skillAnalysis, frame: p.frame, skills: skillsReady(1)}, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if probe.encoded || len(p.diagnostics) != 1 {
		t.Fatalf("diagnostic encoded on coordinator=%t, pause guard held=%t, queued=%d", probe.encoded, probe.locked, len(p.diagnostics))
	}
	const path = "artifacts/skill-1-unconfirmed.png"
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected file before background work: %v", err)
	}

	p.frame = testPipelineFrame()
	close(p.diagnostics)
	p.diagnostics.run()
	if !probe.encoded || probe.locked {
		t.Fatal("original frame was not encoded outside the pause guard")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

// A slow disk may fill the queue. The coordinator must keep accepting F8 and
// drain the one waiting job on shutdown without starting parallel encoders.
func TestDiagnosticsDoNotBlockInputOrShutdown(t *testing.T) {
	p := newGamePipeline(&pauseControl{paused: true}, heroInput{}, pipelineReaders{}, pipelineOptions{})
	started, release, drained := make(chan struct{}), make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p.diagnostics.submit(func() { close(started); <-release })
	done := make(chan error, 1)
	go func() { done <- p.run(ctx) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("encoder never started")
	}
	if !p.diagnostics.submit(func() { close(drained) }) || p.diagnostics.submit(func() {}) {
		t.Error("queue did not retain exactly one waiting job")
	}
	// Use the same lock as F8. A concurrent timer poll may also take it,
	// so a transient TryLock failure would not prove the encoder holds it.
	responsive := make(chan struct{})
	go func() { p.controls.snapshot(); close(responsive) }()
	select {
	case <-responsive:
	case <-time.After(5 * time.Second):
		t.Error("blocked encoder held the F8 guard")
	}
	cancel()
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pipeline did not shut down")
	}
	select {
	case <-drained:
	default:
		t.Fatal("shutdown lost the pending diagnostic")
	}
}
