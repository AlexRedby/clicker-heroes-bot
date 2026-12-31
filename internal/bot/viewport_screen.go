package bot

import (
	"context"
	"fmt"
	"image"
	"time"

	"clicker-heroes-bot/internal/pixels"
)

type viewportImage struct {
	image.Image
	geometry viewportGeometry
	reason   string
	focus    *string // nil for a one-shot capture without a foreground reader.
	taken    time.Time
	// Belongs to this exact immutable crop. Only geometry survives into the
	// next capture, which must recognize the HUD or modal again.
	recognized      gameContext
	recognitionTime time.Duration
}

func (s *viewportImage) verifiedContext() bool {
	return s.reason == "" && s.recognized.known && s.Image != nil && s.geometry.valid() &&
		s.recognized.bounds == s.Image.Bounds() && s.recognized.bounds.Size() == s.geometry.ROI.Size()
}

// Specific modal anchors also establish a viewport when the HUD is covered.
func viewportContext(screen image.Image) gameContext {
	if screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return gameContext{}
	}
	c, err := readGameContext(screen, true)
	if err != nil || !c.known {
		return gameContext{}
	}
	// These dialogs are identified by their title alone. Require a second
	// independent anchor before using their geometry for recovery.
	if c.transcension || c.ancientSummon {
		step := navigationTranscension
		if c.ancientSummon {
			step = navigationSummon
		}
		_, found, err := navigationControl(gameFrame{image: screen, context: c}, step)
		if err != nil || !found {
			return gameContext{}
		}
	}
	return c
}

// A title bar above a letterboxed game shifts the playable area below the
// window center. The bottom band ends exactly at the game's lower edge.
func letterboxedViewport(screen image.Image, window image.Rectangle) image.Rectangle {
	height := window.Dx() * 9 / 16
	extra := window.Dy() - height
	if extra < 2 || height < 360 {
		return image.Rectangle{}
	}
	r, g, b := pixels.RGBAt(screen, window.Min.X+window.Dx()/2, window.Max.Y-1)
	for rows := 0; rows <= extra/2; rows++ {
		y := window.Max.Y - 1 - rows
		for i := 1; i <= 7; i++ {
			rr, gg, bb := pixels.RGBAt(screen, window.Min.X+window.Dx()*i/8, y)
			if r != rr || g != gg || b != bb {
				if rows < 2 {
					return image.Rectangle{}
				}
				return image.Rect(window.Min.X, y+1-height, window.Max.X, y+1)
			}
		}
	}
	return image.Rectangle{}
}

func findViewport(screen image.Image, window image.Rectangle) (image.Rectangle, error) {
	roi, _, err := locateViewport(screen, window)
	return roi, err
}

func locateViewport(screen image.Image, window image.Rectangle) (image.Rectangle, gameContext, error) {
	if window.Empty() || !window.In(screen.Bounds()) {
		return image.Rectangle{}, gameContext{}, fmt.Errorf("game window outside captured display")
	}
	var found image.Rectangle
	var recognized gameContext
	for _, candidate := range viewportCandidates(window) {
		c := viewportContext(viewportView(screen, candidate))
		if !c.known {
			continue
		}
		if !found.Empty() {
			return image.Rectangle{}, gameContext{}, fmt.Errorf("ambiguous game viewport")
		}
		found, recognized = candidate, c
	}
	if found.Empty() {
		if roi := letterboxedViewport(screen, window); !roi.Empty() {
			if c := viewportContext(viewportView(screen, roi)); c.known {
				return roi, c, nil
			}
		}
		return found, gameContext{}, fmt.Errorf("game viewport HUD not recognized; show an unobscured HUD")
	}
	return found, recognized, nil
}

// Keep foreground identity local to one stream. A native lookup can outlive
// cancellation, so it must run under the same deadline as the pixel read.
func withCaptureFocus(read captureReader, window func() string, windowed bool) captureReader {
	var displayFocus string
	return func(ctx context.Context, afterInput bool) (image.Image, error) {
		if !windowed {
			// The stream can still hold pixels from the previous application.
			if focus := window(); focus != displayFocus {
				displayFocus, afterInput = focus, true
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		img, err := read(ctx, afterInput)
		if err != nil {
			return nil, err
		}
		shot, ok := img.(*viewportImage)
		if !ok || shot == nil || shot.Image == nil {
			return nil, fmt.Errorf("capture returned an empty viewport")
		}
		if !windowed {
			start := time.Now()
			shot.recognized, err = recognizedGame(shot.Image)
			if err != nil {
				return nil, err
			}
			shot.recognitionTime = time.Since(start)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		focus := window()
		if !windowed && focus != displayFocus {
			return nil, fmt.Errorf("%w: foreground changed during display capture", errInputContext)
		}
		shot.focus = &focus
		return shot, ctx.Err()
	}
}

type captureSession struct {
	windowed bool
	display  displayCapture
	geometry viewportGeometry
	epoch    uint64
}

func (v *captureSession) read(ctx context.Context, afterInput bool) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !v.windowed {
		scene, err := primaryDisplayScene()
		if err != nil {
			return nil, err
		}
		screen, taken, err := v.display.read(ctx, scene, afterInput)
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if screen == nil || screen.Bounds().Empty() {
			return nil, fmt.Errorf("primary display capture returned no pixels")
		}
		after, err := primaryDisplayScene()
		if err != nil || scene != after {
			return nil, fmt.Errorf("primary display changed during capture")
		}
		g := viewportGeometry{Scene: scene, Capture: screen.Bounds(), ROI: screen.Bounds(), Epoch: v.epoch}
		return &viewportImage{Image: screen, geometry: g, taken: taken}, nil
	}

	currentScene := nativeScene{Window: "!outside-game"}
	unavailable := func(reason string) (image.Image, error) {
		v.display.close()
		v.geometry = viewportGeometry{}
		return &viewportImage{Image: image.NewRGBA(image.Rect(0, 0, 1, 1)), reason: reason,
			geometry: viewportGeometry{Scene: currentScene}}, nil
	}
	scene, err := readNativeScene()
	if err != nil {
		return unavailable(err.Error())
	}
	currentScene = scene
	screen, taken, err := v.display.read(ctx, scene, afterInput)
	if err != nil {
		return nil, fmt.Errorf("capture game window: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if screen == nil || screen.Bounds().Empty() {
		return unavailable("capture returned no pixels")
	}
	after, err := readNativeScene()
	if err != nil || scene != after {
		return unavailable("window or display changed during capture")
	}
	geometry := viewportGeometry{Scene: scene, Capture: image.Rectangle{Max: scene.Pixels}, Epoch: v.epoch}
	window, err := windowPixels(scene, geometry.Capture)
	if err != nil || screen.Bounds() != window {
		return unavailable("capture does not match the game window and display scale")
	}
	geometry.ROI = v.geometry.ROI
	shot := &viewportImage{taken: taken}
	start := time.Now()
	if geometry != v.geometry {
		geometry.ROI, shot.recognized, err = locateViewport(screen, window)
		if err != nil {
			return unavailable(err.Error())
		}
		fmt.Printf("viewport: window=%s display=%d desktop=%v capture=%v ROI=%v DPI=%d\n", scene.Window, scene.Display, scene.Desktop, geometry.Capture, geometry.ROI, scene.DPI)
	} else {
		shot.recognized = viewportContext(viewportView(screen, geometry.ROI))
		if !shot.recognized.known {
			return unavailable("game viewport context not recognized")
		}
	}
	shot.recognitionTime = time.Since(start)
	shot.Image = viewportCrop(screen, geometry)
	shot.geometry = geometry
	v.geometry = geometry
	return shot, nil
}
