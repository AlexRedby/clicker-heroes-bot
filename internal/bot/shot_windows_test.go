package bot

import (
	"bufio"
	"bytes"
	"context"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Keep the known-good HUD, the rendered pixels, and the CLI output separate.
// This test runs only on the disposable desktop of the Windows build job.
func TestWindowsWindowedShot(t *testing.T) {
	exe := os.Getenv("CH_TEST_BOT_EXE")
	if os.Getenv("GITHUB_ACTIONS") != "true" || exe == "" {
		t.Skip("requires the built bot on a Windows Actions runner")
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

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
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
