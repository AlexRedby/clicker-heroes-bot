package vision

import "image"

const fishColorCell = 12

// The orange and yellow spots on the fish share nearly the same red and
// blue. A cluster of these transitions warrants a full SIFT scan. The
// colors alone never give us a click position.
func mayContainFish(frame *image.RGBA) bool {
	// A strip of the dimmed fish remains beside the reward dialog at 1280x720.
	// Count transitions close enough together to catch even this strip.
	const cell, gap, minTransitions = fishColorCell, 8, 24
	size := frame.Bounds().Size()

	// Each 24 px window spans two cells per axis. Overlap the windows so a
	// small or partly covered fish can straddle a cell boundary.
	cols, rows := (size.X+cell-1)/cell+1, (size.Y+cell-1)/cell+1
	hits := make([]uint8, cols*rows)
	for y := range size.Y {
		row := frame.Pix[y*frame.Stride:]
		for x := range size.X {
			p := row[4*x:]
			r, g, b := int(p[0]), int(p[1]), int(p[2])
			if r-b < 110 {
				continue
			}
			transition := x+gap < size.X && fishGradient(r, g, b, p[4*gap:]) ||
				y+gap < size.Y && fishGradient(r, g, b, p[frame.Stride*gap:])
			if !transition {
				continue
			}

			i := y/cell*cols + x/cell
			for _, j := range [...]int{i, i + 1, i + cols, i + cols + 1} {
				hits[j]++
				if hits[j] >= minTransitions {
					return true
				}
			}
		}
	}
	return false
}

func fishGradient(r, g, b int, other []byte) bool {
	r2, g2, b2 := int(other[0]), int(other[1]), int(other[2])
	if max(r, r2)-min(r, r2) > 6 || max(b, b2)-min(b, b2) > 6 {
		return false
	}
	// In the red-to-yellow sector, hue is 60*(G-B)/(R-B) degrees.
	// Keep both hues within 15..55 degrees and at least 15 degrees apart.
	chroma := r - b
	lo, hi := 60*(min(g, g2)-b), 60*(max(g, g2)-b)
	return lo >= 15*chroma && hi <= 55*chroma && hi-lo >= 15*chroma
}
