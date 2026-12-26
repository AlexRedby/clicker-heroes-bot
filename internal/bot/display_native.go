//go:build darwin || windows

package bot

import (
	"context"
	"fmt"
	"image"
	"strconv"
	"strings"
	"time"

	"clicker-heroes-bot/internal/windowcapture"
)

// Both targets use the same in-process stream. A display frame uses the
// primary display's backing pixels. Window pixels are rebased onto the
// selected display without copying the rest of the desktop.
type displayCapture struct {
	stream windowcapture.Stream
	scene  nativeScene
}

func (d *displayCapture) close() {
	if d.stream != nil {
		d.stream.Close()
		*d = displayCapture{}
	}
}

func openCapture(ctx context.Context, scene nativeScene) (windowcapture.Stream, error) {
	if scene.Window == "" {
		return windowcapture.OpenDisplay(ctx, scene.Display, scene.Desktop, scene.Pixels)
	}
	pidText, handleText, ok := strings.Cut(scene.Window, ":")
	pid, pidErr := strconv.ParseUint(pidText, 10, 32)
	window, handleErr := strconv.ParseInt(handleText, 10, 64)
	if !ok || pidErr != nil || handleErr != nil || pid == 0 || window <= 0 {
		return nil, fmt.Errorf("invalid native game window %q", scene.Window)
	}
	pixels, err := windowPixels(scene, image.Rectangle{Max: scene.Pixels})
	if err != nil {
		return nil, err
	}
	return windowcapture.OpenWindow(ctx, uint32(pid), window, scene.Bounds, pixels.Size())
}

func (d *displayCapture) read(ctx context.Context, scene nativeScene, afterInput bool) (image.Image, time.Time, error) {
	if d.scene != scene {
		d.close()
	}
	if d.stream == nil {
		stream, err := openCapture(ctx, scene)
		if err != nil {
			return nil, time.Time{}, err
		}
		d.stream, d.scene = stream, scene
	}
	frame, err := d.stream.Capture(ctx, afterInput)
	if err != nil {
		return nil, time.Time{}, err
	}
	bounds := image.Rectangle{Max: scene.Pixels}
	if scene.Window != "" {
		bounds, err = windowPixels(scene, bounds)
		if err != nil {
			return nil, time.Time{}, err
		}
	}
	if frame.Image == nil || frame.Taken.IsZero() || frame.Image.Bounds() != (image.Rectangle{Max: bounds.Size()}) ||
		frame.Image.Stride != 4*bounds.Dx() || len(frame.Image.Pix) != frame.Image.Stride*bounds.Dy() {
		return nil, time.Time{}, fmt.Errorf("native capture returned an unexpected frame")
	}
	view := *frame.Image
	view.Rect = bounds
	return &view, frame.Taken, nil
}
