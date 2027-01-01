package bot

import (
	"image"
	"time"

	"clicker-heroes-bot/internal/vision"
)

// Both pickups can cover controls on any tab. Dialogs cover the pickups.
func (p *gamePipeline) schedulePickups(now time.Time) {
	if p.fishTarget != nil || p.baubleTarget != nil || !gameScreenVisible(p.frame.context) || now.Before(p.nextFish) {
		return
	}

	// Only an accepted negative scan allows shortcuts. Keep its original
	// deadline across filtered frames, even if a waiting job is replaced.
	// After a click the tracker needs three real misses before rearming.
	job := analysisJob{frame: p.frame}
	last := &p.reads.latest[fishAnalysis]
	if !p.fish.clicked && last.frame.layout == p.frame.layout && now.Before(last.nextFullFish) {
		job.fishScan = vision.ColorFilteredFishScan
		job.nextFullFish = last.nextFullFish
	} else {
		job.nextFullFish = now.Add(3 * min(p.options.fishInterval, time.Second))
	}
	p.reads.submit(fishAnalysis, job)
	p.nextFish = now.Add(p.options.fishInterval)
}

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
