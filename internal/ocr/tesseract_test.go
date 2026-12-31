package ocr

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The test executable doubles as Tesseract on every platform. Exercise
// the actual pipes, arguments and cancellation without an OCR installation.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--list-langs":
			fmt.Print(os.Getenv("CH_OCR_TEST_LANGUAGES"))
			return
		case "stdin":
			fakeTesseract()
			return
		}
	}
	os.Exit(m.Run())
}

func fakeTesseract() {
	want := []string{"stdin", "stdout", "-l", "eng", "--psm", "6", "-c", "tessedit_char_whitelist=A B", "tsv"}
	if !slices.Equal(os.Args[1:], want) || os.Getenv("OMP_THREAD_LIMIT") != "1" {
		fmt.Fprintln(os.Stderr, "unexpected arguments or thread limit", os.Args)
		os.Exit(1)
	}
	img, err := png.Decode(os.Stdin)
	if err != nil || img.Bounds().Size() != image.Pt(4, 3) {
		fmt.Fprintln(os.Stderr, "invalid image on stdin", err)
		os.Exit(1)
	}
	switch os.Getenv("CH_OCR_TEST_MODE") {
	case "slow":
		time.Sleep(1100 * time.Millisecond)
	case "stall":
		if path := os.Getenv("CH_OCR_TEST_READY"); path != "" {
			if err := os.WriteFile(path, nil, 0600); err != nil {
				fmt.Fprint(os.Stderr, err)
				os.Exit(1)
			}
		}
		time.Sleep(10 * time.Second)
	case "fail":
		fmt.Fprint(os.Stderr, "missing-traineddata", strings.Repeat("x", 1<<17), "tail")
		os.Exit(1)
	}
	fmt.Print("1\t2\tA B\r\n")
}

func testEngine(t *testing.T) Engine {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Engine{Executable: path}
}

func readFixture(ctx context.Context, e Engine) (string, error) {
	return e.Read(ctx, image.NewGray(image.Rect(0, 0, 4, 3)), 6, "A B", "tsv")
}

func TestEnglishPreflight(t *testing.T) {
	e := testEngine(t)
	t.Setenv("CH_OCR_TEST_LANGUAGES", "List of available languages (1):\nosd\neng_old\n")
	if err := e.CheckEnglish(t.Context()); err == nil || !strings.Contains(err.Error(), "English") {
		t.Fatalf("missing English data: %v", err)
	}
	t.Setenv("CH_OCR_TEST_LANGUAGES", "List of available languages (2):\r\neng\r\nosd\r\n")
	if err := e.CheckEnglish(t.Context()); err != nil {
		t.Fatal(err)
	}
	e.Executable = filepath.Join(t.TempDir(), "missing-tesseract")
	if err := e.CheckEnglish(t.Context()); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("missing binary: %v", err)
	}
}

func TestOCRProcessBudget(t *testing.T) {
	// Inherit unrelated environment settings and override the OpenMP limit.
	t.Setenv("OMP_THREAD_LIMIT", "999")
	t.Setenv("CH_OCR_TEST_MODE", "slow")
	start := time.Now()
	got, err := readFixture(t.Context(), testEngine(t))
	if err != nil || got != "1\t2\tA B\r\n" || time.Since(start) < time.Second {
		t.Fatalf("slow valid OCR or TSV changed: %q, %v", got, err)
	}
}

func TestOCRCancellationAndDiagnostics(t *testing.T) {
	e := testEngine(t)
	t.Setenv("CH_OCR_TEST_MODE", "fail")
	if _, err := readFixture(t.Context(), e); err == nil || !strings.Contains(err.Error(), "missing-traineddata") || len(err.Error()) > 2200 {
		t.Fatalf("expected bounded child diagnostics, got %v", err)
	}
	t.Setenv("CH_OCR_TEST_MODE", "stall")
	e.Timeout = 40 * time.Millisecond
	count := 0
	e.RecordExecution = func(_ time.Duration, timedOut bool) {
		count++
		if !timedOut {
			t.Error("execution budget was not recorded")
		}
	}
	start := time.Now()
	out, err := readFixture(t.Context(), e)
	if !errors.Is(err, context.DeadlineExceeded) || out != "" || count != 1 || time.Since(start) > time.Second {
		t.Fatalf("budget did not stop one execution: output=%q err=%v count=%d elapsed=%s", out, err, count, time.Since(start))
	}
}

func TestCancelRunningOCR(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "started")
	t.Setenv("CH_OCR_TEST_MODE", "stall")
	t.Setenv("CH_OCR_TEST_READY", ready)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Cancel only once the child has decoded the image, independently of
	// test startup time or the load on the machine.
	go func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if _, err := os.Stat(ready); err == nil {
					cancel()
					return
				}
			}
		}
	}()
	e := testEngine(t)
	e.RecordExecution = func(_ time.Duration, timedOut bool) {
		if timedOut {
			t.Error("parent cancellation counted as an OCR timeout")
		}
	}
	if out, err := readFixture(ctx, e); !errors.Is(err, context.Canceled) || out != "" {
		t.Fatalf("canceled child returned %q, %v", out, err)
	}
}

func TestOCRDeadlineAfterExit(t *testing.T) {
	expired, stop := context.WithTimeoutCause(t.Context(), -1, errBudget)
	defer stop()
	if timedOut, err := classifyExit(expired, nil, nil); timedOut || err != nil {
		t.Fatal("late timeout discarded a completed result")
	}
	parent, cancel := context.WithTimeout(t.Context(), -1)
	defer cancel()
	if timedOut, err := classifyExit(parent, errors.New("killed"), nil); timedOut || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("parent deadline counted as an OCR timeout")
	}
}

func TestOCRCanceledSemaphoreWaitIsRecorded(t *testing.T) {
	// Hold both slots at the point where acquisition is reported. A third
	// caller must still observe cancellation and cannot start its child.
	ctx, release := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { release(); wg.Wait() }()
	acquired := make(chan struct{}, 2)
	for range 2 {
		holder := testEngine(t)
		holder.RecordWait = func(time.Duration) {
			acquired <- struct{}{}
			<-ctx.Done()
		}
		wg.Go(func() { _, _ = readFixture(ctx, holder) })
	}
	for range 2 {
		select {
		case <-acquired:
		case <-time.After(3 * time.Second):
			t.Fatal("two OCR reads could not acquire slots concurrently")
		}
	}
	e := testEngine(t)
	e.Timeout = time.Millisecond
	var waited time.Duration
	e.RecordWait = func(d time.Duration) { waited = d }
	e.RecordExecution = func(time.Duration, bool) { t.Error("a queued read started execution") }
	waitCtx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if err := e.CheckEnglish(waitCtx); !errors.Is(err, context.DeadlineExceeded) || waited < 10*time.Millisecond {
		t.Fatalf("queued cancellation: %v, wait=%s", err, waited)
	}
}
