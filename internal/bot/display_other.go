//go:build !darwin && !windows

package bot

import (
	"context"
	"image"
	"time"

	"github.com/go-vgo/robotgo"
)

type displayCapture struct{}

func capturePreflight() error  { return nil }
func (*displayCapture) close() {}

func primaryDisplayScene() (nativeScene, error) {
	width, height := robotgo.GetScreenSize()
	bounds := image.Rect(0, 0, width, height)
	return nativeScene{Desktop: bounds, Bounds: bounds, Pixels: bounds.Size()}, nil
}

func (*displayCapture) read(ctx context.Context, _ nativeScene, _ bool) (image.Image, time.Time, error) {
	if err := ctx.Err(); err != nil {
		return nil, time.Time{}, err
	}
	img, err := robotgo.CaptureImg()
	return img, time.Time{}, err
}
