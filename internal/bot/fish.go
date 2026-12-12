package bot

import (
	"image"
	"time"
)

type pickupClickTracker struct {
	last        image.Point
	clicked     bool
	misses      int
	lastClickAt time.Time
}

func (tracker *pickupClickTracker) shouldClick(point image.Point, found bool) bool {
	if !found {
		tracker.misses++
		if tracker.misses >= 3 {
			tracker.clicked = false
		}
		return false
	}
	tracker.misses = 0
	// Allow for rotation and small shifts in the detected center.
	delta := point.Sub(tracker.last)
	// Only a fresh detection can retry a missed click.
	return !tracker.clicked || delta.X*delta.X+delta.Y*delta.Y > 150*150 || time.Since(tracker.lastClickAt) >= 5*time.Second
}

func (tracker *pickupClickTracker) recordClick(point image.Point) {
	tracker.last = point
	tracker.lastClickAt = time.Now()
	tracker.clicked = true
	tracker.misses = 0
}
