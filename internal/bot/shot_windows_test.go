package bot

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"clicker-heroes-bot/internal/windowcapture"

	"github.com/go-vgo/robotgo"
	"golang.org/x/sys/windows"
)

// Keep the known-good HUD, the rendered pixels, and the CLI output separate.
// This test runs only on the disposable desktop of the Windows build job.
func TestWindowsWindowedShot(t *testing.T) {
	exe := os.Getenv("CH_TEST_BOT_EXE")
	if os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || exe == "" {
		t.Skip("requires the built bot on a GitHub-hosted Windows runner")
	}
	if err := capturePreflight(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "hud.png")
	want := exportFixture(t, "hero-panel-max.png", 640)
	if !viewportContext(want).known {
		t.Fatal("unrecognized HUD before display")
	}
	if err := saveImage(path, want); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	script := filepath.Join("..", "..", "scripts", "test-windows-shot.ps1")
	form := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-File", script, "-Fixture", path)
	form.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	var stderr bytes.Buffer
	form.Stderr = &stderr
	output, err := form.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := form.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.WriteFile(path+".done", nil, 0600); err != nil {
			t.Error(err)
			cancel()
		}
		if err := form.Wait(); err != nil {
			t.Errorf("fixture window: %v %s", err, stderr.String())
		}
	}()
	ready := bufio.NewScanner(output)
	if !ready.Scan() || ready.Text() != "ready" {
		t.Fatalf("fixture did not open: %q, %v", ready.Text(), ready.Err())
	}
	scene, err := readNativeScene()
	if err != nil {
		t.Fatal(err)
	}
	_, pid, err := parseWindowKey(scene.Window)
	if err != nil || uint32(form.Process.Pid) != pid {
		t.Fatal("the test form does not own the foreground window")
	}
	// Compare the client before any HUD logic to isolate capture and
	// coordinate errors from recognition or command-line errors.
	var reader displayCapture
	defer reader.close()
	client, _, err := reader.read(ctx, scene, false)
	if err != nil {
		t.Fatal(err)
	}
	reader.close()
	checkShotPixels(t, "WGC client", client, want)
	result := filepath.Join(dir, "shot.png")
	shot := exec.CommandContext(ctx, exe, "-mode", "shot", "-windowed", "-delay", "0", "-out", result)
	shot.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	if out, err := shot.CombinedOutput(); err != nil {
		t.Fatalf("shot -windowed: %v: %s", err, out)
	}
	checkShotPixels(t, "saved viewport", loadTestImage(t, result), want)
	t.Run("pause", func(t *testing.T) { checkWindowsPause(t, ctx, scene, exe, want.Bounds().Size()) })
	t.Run("gestures", func(t *testing.T) { checkWindowsGestures(t, ctx, scene, ready) })
}

func checkWindowsGestures(t *testing.T, ctx context.Context, scene nativeScene, events *bufio.Scanner) {
	t.Helper()
	capture := screenCapture{windowed: true}
	defer capture.close()
	next := func(stage string) *viewportImage {
		t.Helper()
		wait, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		afterInput := stage != "initial"
		capture.afterInput = afterInput
		barrier := time.Now()
		idle := 0
		for {
			img, err := capture.capture(wait)
			if errors.Is(err, windowcapture.ErrNoFreshFrame) {
				idle++
				continue
			}
			if err != nil {
				t.Fatalf("%s capture after %d idle polls: %v", stage, idle, err)
			}
			shot := img.(*viewportImage)
			if !shot.verifiedContext() || shot.geometry.Scene != scene {
				t.Fatalf("lost fixture geometry or HUD: %s", shot.reason)
			}
			if afterInput && !shot.taken.After(barrier) {
				t.Fatal("bot accepted a frame from before the post-input request")
			}
			return shot
		}
	}
	shot := next("initial")
	for _, step := range []struct {
		kind     string
		from, to image.Point
		marker   color.RGBA
	}{
		{"click", image.Pt(389, 192), image.Pt(389, 192), color.RGBA{R: 255, B: 255, A: 255}},
		{"drag", image.Pt(395, 146), image.Pt(443, 194), color.RGBA{G: 255, B: 255, A: 255}},
	} {
		input := bindViewportInput(ctx, heroInput{}, shot.geometry)
		var err error
		if step.kind == "click" {
			err = input.click(step.from)
		} else {
			err = input.drag(step.from, step.to)
		}
		if err != nil {
			t.Fatalf("%s: %v", step.kind, err)
		}
		if !events.Scan() {
			t.Fatalf("no %s event from fixture: %v", step.kind, events.Err())
		}
		var kind string
		var down, up image.Point
		_, err = fmt.Sscan(events.Text(), &kind, &down.X, &down.Y, &up.X, &up.Y)
		if err != nil || kind != step.kind || down != step.from || absDiff(up.X, step.to.X) > 1 || absDiff(up.Y, step.to.Y) > 1 {
			t.Fatalf("fixture received %q, want %s from %v to %v", events.Text(), step.kind, step.from, step.to)
		}
		shot = next(step.kind)
		r, g, b := rgb(shot.At(476, 216))
		if absDiff(r, int(step.marker.R)) > 6 || absDiff(g, int(step.marker.G)) > 6 || absDiff(b, int(step.marker.B)) > 6 {
			t.Fatalf("first frame after %s has marker %v, want %v", step.kind, shot.At(476, 216), step.marker)
		}
	}
}

// Drive the shipped process through its real Windows F8 hook. The fixture
// must still own the foreground before each key. A second viewport log
// proves that resume opened a fresh capture session.
func checkWindowsPause(t *testing.T, ctx context.Context, scene nativeScene, exe string, size image.Point) {
	t.Helper()
	run := exec.CommandContext(ctx, exe, "-mode", "run", "-windowed", "-duration", "7s",
		"-stats", "-fish-interval", "750ms", "-ocr-timeout", "6s")
	run.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	out, err := run.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	run.Stderr = &stderr
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	viewport := "viewport: window=" + scene.Window + " "
	steps := []struct {
		prefix string
		toggle bool
	}{
		{"paused; press F8", true},
		{"resumed", false}, {viewport, true}, {"paused: F8", true},
		{"resumed", false}, {viewport, true}, {"paused: F8", false},
	}
	lines := bufio.NewScanner(out)
	var log strings.Builder
	var report string
	stage := 0
	for lines.Scan() {
		line := lines.Text()
		fmt.Fprintln(&log, line)
		if strings.HasPrefix(line, "pipeline: ") {
			report = line
		}
		if stage == len(steps) || !strings.HasPrefix(line, steps[stage].prefix) {
			continue
		}
		toggle := steps[stage].toggle
		stage++
		if toggle {
			// hook.Start returns before the Windows hook thread is ready.
			if err := waitInput(ctx, 250*time.Millisecond); err != nil {
				t.Error(err)
				break
			}
			if current, err := readNativeScene(); err != nil || current != scene {
				t.Error("test form lost foreground before F8")
				break
			}
			if err := robotgo.KeyTap("f8"); err != nil {
				t.Error(err)
				break
			}
		}
	}
	if err := run.Wait(); err != nil || lines.Err() != nil || stage != len(steps) {
		t.Fatalf("F8 sequence stopped at step %d: %v %v %s %s", stage, err, lines.Err(), log.String(), stderr.String())
	}
	requirePipelineStats(t, report, "pipeline: captures=", "source-age={count=",
		fmt.Sprintf("resolution=%dx%d resizes=0", size.X, size.Y),
		"windowed=true fish-interval=750ms ocr-timeout=6s")
	if strings.Contains(report, "captures=0 ") || strings.Contains(report, "source-age={count=0 ") || strings.Contains(report, scene.Window) {
		t.Fatal("expected native frame measurements without the window identity")
	}
}

func checkShotPixels(t *testing.T, name string, got, want image.Image) {
	t.Helper()
	if got.Bounds().Size() != want.Bounds().Size() {
		t.Fatalf("%s size %v, want %v", name, got.Bounds(), want.Bounds())
	}
	for y := 12; y < want.Bounds().Dy(); y += 31 {
		for x := 12; x < want.Bounds().Dx(); x += 37 {
			p := image.Pt(x, y).Add(got.Bounds().Min)
			r, g, b := rgb(got.At(p.X, p.Y))
			wr, wg, wb := rgb(want.At(x, y))
			if absDiff(r, wr) > 6 || absDiff(g, wg) > 6 || absDiff(b, wb) > 6 {
				t.Fatalf("%s pixel (%d,%d) = %v, want %v", name, x, y, got.At(p.X, p.Y), want.At(x, y))
			}
		}
	}
}
