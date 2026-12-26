//go:build !darwin

package bot

import (
	"context"
	"image"

	"github.com/go-vgo/robotgo"
)

type displayCapture struct{}

func runDisplayWorker() bool   { return false }
func (*displayCapture) close() {}

func (*displayCapture) read(ctx context.Context, scene nativeScene) (image.Image, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if scene == (nativeScene{}) {
		return robotgo.CaptureImg()
	}
	return captureNativeDisplay(scene)
}
