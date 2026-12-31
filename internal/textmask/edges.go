package textmask

import "image"

// clearEdges floods white pixels from the border of a packed mask. Diagonal
// neighbors belong to the same component. Mark pixels when discovered so
// each is queued at most once, even on a completely white frame.
func clearEdges(mask *image.Gray) {
	w, h := mask.Rect.Dx(), mask.Rect.Dy()
	pix := mask.Pix
	var frontier, next []int
	visit := func(i int) {
		if pix[i] != 0 {
			pix[i] = 0
			next = append(next, i)
		}
	}
	for x := range w {
		visit(x)
		visit((h-1)*w + x)
	}
	for y := 1; y < h-1; y++ {
		visit(y * w)
		visit(y*w + w - 1)
	}
	for len(next) > 0 {
		frontier, next = next, frontier[:0]
		for _, i := range frontier {
			x, y := i%w, i/w
			for r := max(0, y-1); r <= min(h-1, y+1); r++ {
				for c := max(0, x-1); c <= min(w-1, x+1); c++ {
					visit(r*w + c)
				}
			}
		}
	}
}
