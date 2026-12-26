package bot

import (
	"context"
	"fmt"
	"image"
)

type screenCapture struct {
	windowed bool
	display  displayCapture
	geometry viewportGeometry
}

func viewportHUD(screen image.Image) bool {
	if screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return false
	}
	_, settings, err := saveControl(screen, 2)
	if err != nil || !settings {
		return false
	}
	known, _, err := progressionMode(screen)
	return err == nil && (known || heroQuantityBarPresent(screen))
}

// Specific modal anchors also establish a viewport when the HUD is covered.
func viewportRecognized(screen image.Image) bool {
	if screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return false
	}
	c, err := recognizedGame(screen)
	if err != nil || !c.known {
		return false
	}
	// These dialogs are identified by their title alone. Require a second
	// independent anchor before using their geometry for recovery.
	if c.transcension || c.ancientSummon {
		step := navigationTranscension
		if c.ancientSummon {
			step = navigationSummon
		}
		_, found, err := navigationControl(gameFrame{image: screen, context: c}, step)
		return err == nil && found
	}
	return !gameScreenVisible(c) || viewportHUD(screen)
}

// A title bar above a letterboxed game shifts the playable area below the
// window center. The bottom band ends exactly at the game's lower edge.
func letterboxedViewport(screen image.Image, window image.Rectangle) image.Rectangle {
	height := window.Dx() * 9 / 16
	extra := window.Dy() - height
	if extra < 2 || height < 360 {
		return image.Rectangle{}
	}
	r, g, b := rgb(screen.At(window.Min.X+window.Dx()/2, window.Max.Y-1))
	for rows := 0; rows <= extra/2; rows++ {
		y := window.Max.Y - 1 - rows
		for i := 1; i <= 7; i++ {
			rr, gg, bb := rgb(screen.At(window.Min.X+window.Dx()*i/8, y))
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
	if window.Empty() || !window.In(screen.Bounds()) {
		return image.Rectangle{}, fmt.Errorf("game window outside captured display")
	}
	var found image.Rectangle
	for _, candidate := range viewportCandidates(window) {
		if !viewportRecognized(compactCrop(screen, candidate)) {
			continue
		}
		if !found.Empty() {
			return image.Rectangle{}, fmt.Errorf("ambiguous game viewport")
		}
		found = candidate
	}
	if found.Empty() {
		if roi := letterboxedViewport(screen, window); !roi.Empty() && viewportRecognized(compactCrop(screen, roi)) {
			return roi, nil
		}
		return found, fmt.Errorf("game viewport HUD not recognized; show an unobscured HUD")
	}
	return found, nil
}

func (v *screenCapture) capture(ctx context.Context) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !v.windowed {
		return v.display.read(ctx, nativeScene{})
	}
	currentScene := nativeScene{Window: "!outside-game"}
	unavailable := func(reason string) (image.Image, error) {
		v.geometry = viewportGeometry{}
		return &viewportImage{Image: image.NewRGBA(image.Rect(0, 0, 1, 1)), reason: reason,
			geometry: viewportGeometry{Scene: currentScene}}, nil
	}
	scene, err := readNativeScene()
	if err != nil {
		return unavailable(err.Error())
	}
	currentScene = scene
	screen, err := v.display.read(ctx, scene)
	if err != nil {
		v.geometry = viewportGeometry{}
		return nil, fmt.Errorf("capture game display: %w", err)
	}
	if screen == nil || screen.Bounds().Empty() {
		return unavailable("capture returned no pixels")
	}
	after, err := readNativeScene()
	if err != nil || scene != after {
		return unavailable("window or display changed during capture")
	}
	geometry := viewportGeometry{Scene: scene, Capture: screen.Bounds()}
	if v.geometry.Scene == scene && v.geometry.Capture == geometry.Capture {
		geometry.ROI = v.geometry.ROI
	} else {
		window, err := windowPixels(scene, screen.Bounds())
		if err != nil {
			return unavailable(err.Error())
		}
		geometry.ROI, err = findViewport(screen, window)
		if err != nil {
			return unavailable(err.Error())
		}
	}
	crop := compactCrop(screen, geometry.ROI)
	if !viewportRecognized(crop) {
		return unavailable("game viewport context not recognized")
	}
	if geometry != v.geometry {
		fmt.Printf("viewport: window=%s display=%d desktop=%v capture=%v ROI=%v DPI=%d\n", scene.Window, scene.Display, scene.Desktop, geometry.Capture, geometry.ROI, scene.DPI)
	}
	v.geometry = geometry
	return &viewportImage{Image: crop, geometry: geometry}, nil
}
