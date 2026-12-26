package windowcapture

import (
	"errors"
	"fmt"
	"image"
	"time"
)

var errTargetChanged = errors.New("Windows capture target or layout changed")

// Match the DWM surface, WGC item and physical client exactly. Never scale
// native pixels or round an invalid client into an actionable rectangle.
func wgcCrop(surface, client image.Rectangle, content image.Point) (image.Rectangle, error) {
	const maxTextureSide = 16384 // D3D11_REQ_TEXTURE2D_U_OR_V_DIMENSION
	if content.X <= 0 || content.Y <= 0 || content.X > maxTextureSide || content.Y > maxTextureSide ||
		content.X > maxFrameBytes/4/content.Y || surface.Size() != content ||
		client.Empty() || !client.In(surface) {
		return image.Rectangle{}, fmt.Errorf("%w: surface %v, client %v, content %v", errTargetChanged, surface, client, content)
	}
	return client.Sub(surface.Min), nil
}

// WGC reports compositor time in 100 ns units on the performance counter
// timeline. Dequeuing a frame after input does not date its pixels.
type wgcTiming struct {
	barrier, delivered float64
	lastRefresh        time.Time
}

func (t *wgcTiming) accepts(source, now float64) bool {
	return source > t.barrier && source > t.delivered && frameAgeOK(now, source)
}

func (t *wgcTiming) shouldRefresh(started, now time.Time) bool {
	return now.Sub(started) >= idleRefreshDelay && now.Sub(t.lastRefresh) >= time.Second
}
