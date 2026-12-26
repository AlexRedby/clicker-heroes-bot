package bot

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Use real OS pipes and a separate process, but never access the desktop.
func TestDisplayWorkerFixture(t *testing.T) {
	mode := os.Getenv("CH_TEST_DISPLAY_WORKER")
	if mode == "" {
		return
	}
	if mode == "partial" || mode == "oversized" {
		var req displayRequest
		if err := binary.Read(os.Stdin, binary.LittleEndian, &req); err != nil {
			os.Exit(1)
		}
		header := displayFrame{3, 2, 16}
		if mode == "oversized" {
			header.Height = 1 << 31
		}
		if err := binary.Write(os.Stdout, binary.LittleEndian, header); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	frame := byte(0)
	err := serveDisplay(os.Stdin, os.Stdout, func(args ...int) (image.Image, error) {
		frame++
		if mode == "stall" && frame > 1 {
			// A second request stalls after a successful frame.
			if err := os.WriteFile(os.Getenv("CH_TEST_DISPLAY_STARTED"), nil, 0600); err != nil {
				return nil, err
			}
			time.Sleep(10 * time.Second)
		}
		if frame == 1 && len(args) != 0 || frame == 2 && !reflect.DeepEqual(args, []int{0, 0, 1704, 1080, 17}) {
			return nil, errors.New("changed display selection or logical dimensions")
		}
		return &image.RGBA{Rect: image.Rect(0, 0, 3, 2), Stride: 16, Pix: bytes.Repeat([]byte{frame}, 32)}, nil
	})
	if err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func startDisplayFixture(t *testing.T, d *displayCapture, mode string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestDisplayWorkerFixture$")
	cmd.Env = append(os.Environ(), "CH_TEST_DISPLAY_WORKER="+mode)
	if err := d.start(cmd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.close)
	return cmd
}

func TestDisplayWorkerReuse(t *testing.T) {
	var d displayCapture
	cmd := startDisplayFixture(t, &d, "frames")
	defer d.close()
	first, err := d.read(t.Context(), nativeScene{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := d.read(t.Context(), nativeScene{Desktop: image.Rect(-1704, 20, 0, 1100), Display: 17})
	if err != nil {
		t.Fatal(err)
	}
	if d.cmd != cmd {
		t.Fatal("started a second worker")
	}
	for i, img := range []image.Image{first, second} {
		got := img.(*image.RGBA)
		if got.Stride != 16 || got.Bounds() != image.Rect(0, 0, 3, 2) || !bytes.Equal(got.Pix, bytes.Repeat([]byte{byte(i + 1)}, 32)) {
			t.Fatalf("frame %d lost row padding or ownership: %+v", i, got)
		}
	}
	d.close()
	if cmd.ProcessState == nil {
		t.Fatal("worker was not reaped")
	}
}

func TestDisplayWorkerRejectsBrokenFrames(t *testing.T) {
	for _, mode := range []string{"partial", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			var d displayCapture
			cmd := startDisplayFixture(t, &d, mode)
			img, err := d.read(t.Context(), nativeScene{})
			if err == nil || img != nil || d.cmd != nil || cmd.ProcessState == nil {
				t.Fatalf("broken frame accepted or child left alive: %v %v", img, err)
			}
			if mode == "partial" && !errors.Is(err, io.EOF) {
				t.Fatalf("unexpected read error: %v", err)
			}
		})
	}
}

func TestDisplayWorkerInterrupt(t *testing.T) {
	for _, mode := range []string{"timeout", "F8", "stop"} {
		t.Run(mode, func(t *testing.T) {
			started := filepath.Join(t.TempDir(), "started")
			t.Setenv("CH_TEST_DISPLAY_STARTED", started)
			var d displayCapture
			cmd := startDisplayFixture(t, &d, "stall")
			if _, err := d.read(t.Context(), nativeScene{}); err != nil {
				t.Fatal(err)
			}
			control := &pauseControl{}
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			ctx := control.captureContext(parent, 0)
			done := make(chan error, 1)
			begin := time.Now()
			clicks := 0
			go func() {
				done <- captureOnce(ctx, func(ctx context.Context) (image.Image, error) {
					img, err := d.read(ctx, nativeScene{})
					return &viewportImage{Image: img}, err
				}, "click", "", image.Pt(1, 1), func(viewportGeometry, image.Point) error { clicks++; return nil })
			}()
			for {
				if _, err := os.Stat(started); err == nil {
					break
				}
				if time.Since(begin) > 2*time.Second {
					cancel()
					t.Fatalf("fixture did not start its second capture: %v", <-done)
				}
				time.Sleep(5 * time.Millisecond)
			}
			want := context.Canceled
			switch mode {
			case "F8":
				control.toggle()
				control.toggle()
			case "stop":
				cancel()
			case "timeout":
				want = context.DeadlineExceeded
			}
			err := <-done
			elapsed := time.Since(begin)
			if !errors.Is(err, want) || d.cmd != nil || cmd.ProcessState == nil || clicks != 0 {
				t.Fatalf("error=%v process=%v clicks=%d", err, cmd.ProcessState, clicks)
			}
			if elapsed > displayTimeout+time.Second || (mode != "timeout" && elapsed >= displayTimeout) {
				t.Fatalf("%s failed to interrupt stalled capture: %s", mode, elapsed)
			}
			startDisplayFixture(t, &d, "frames")
			img, err := d.read(t.Context(), nativeScene{})
			if err != nil || img.(*image.RGBA).Pix[0] != 1 {
				t.Fatalf("did not recover from %s: %v", mode, err)
			}
		})
	}
}
