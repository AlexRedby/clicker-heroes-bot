// Package ocr runs Tesseract on prepared images without depending on a desktop or OpenCV.
package ocr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const DefaultTimeout = 3 * time.Second

// All callers share the process limit, including concurrent reads of one frame.
var slots = make(chan struct{}, 2)
var errBudget = errors.New("OCR execution budget exceeded")

// Engine is copied by value. Its zero value uses tesseract from PATH and
// DefaultTimeout. The optional callbacks can run concurrently.
type Engine struct {
	Executable      string
	Timeout         time.Duration
	RecordWait      func(time.Duration)
	RecordExecution func(elapsed time.Duration, timedOut bool)
}

// CheckEnglish verifies the executable and the language used by Read.
func (e Engine) CheckEnglish(ctx context.Context) error {
	out, err := e.run(ctx, nil, "--list-langs")
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("tesseract not found: %w", err)
		}
		return fmt.Errorf("tesseract language check: %w", err)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "eng" {
			return nil
		}
	}
	return errors.New("tesseract English traineddata is unavailable")
}

// Read returns the unmodified output, including TSV coordinates and whitespace.
func (e Engine) Read(ctx context.Context, input image.Image, psm int, characters string, formats ...string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, input); err != nil {
		return "", err
	}
	args := []string{"stdin", "stdout", "-l", "eng", "--psm", strconv.Itoa(psm), "-c", "tessedit_char_whitelist=" + characters}
	out, err := e.run(ctx, encoded.Bytes(), append(args, formats...)...)
	if err != nil {
		return "", fmt.Errorf("tesseract: %w", err)
	}
	return out, nil
}

func (e Engine) run(ctx context.Context, data []byte, args ...string) (string, error) {
	start := time.Now()
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
	}
	if e.RecordWait != nil {
		e.RecordWait(time.Since(start))
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}

	// Queue time never consumes the execution budget. A parent deadline
	// still stops both stages and is not an OCR timeout.
	if e.Timeout == 0 {
		e.Timeout = DefaultTimeout
	}
	if e.Executable == "" {
		e.Executable = "tesseract"
	}
	start = time.Now()
	ctx, cancel := context.WithTimeoutCause(ctx, e.Timeout, errBudget)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.Executable, args...)
	cmd.Env = append(cmd.Environ(), "OMP_THREAD_LIMIT=1")
	cmd.Stdin = bytes.NewReader(data)
	// A wrapper may leave a pipe open in a descendant after cancellation.
	cmd.WaitDelay = 250 * time.Millisecond
	var stderr diagnostics
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	timedOut, err := classifyExit(ctx, err, stderr)
	if e.RecordExecution != nil {
		e.RecordExecution(time.Since(start), timedOut)
	}
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// A successful exit stands even if the deadline expires just after Wait.
// On failure, derive the returned error and timeout metric together.
func classifyExit(ctx context.Context, err error, stderr diagnostics) (timedOut bool, result error) {
	if err == nil {
		return false, nil
	}
	if stopped := ctx.Err(); stopped != nil {
		return context.Cause(ctx) == errBudget, stopped
	}
	if message := strings.TrimSpace(string(stderr)); message != "" {
		return false, fmt.Errorf("%w: %s", err, message)
	}
	return false, err
}

// Drain stderr in full while retaining only the first diagnostic bytes.
type diagnostics []byte

func (d *diagnostics) Write(p []byte) (int, error) {
	const limit = 2048
	*d = append(*d, p[:min(len(p), limit-len(*d))]...)
	return len(p), nil
}
