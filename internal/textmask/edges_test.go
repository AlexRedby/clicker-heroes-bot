package textmask

import (
	"bytes"
	"image"
	"testing"
)

func TestClearEdges(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   []string
		want []string
	}{
		{
			name: "diagonal from corner",
			in:   []string{"#.....", ".#....", "..#...", "...#..", "......"},
			want: []string{"......", "......", "......", "......", "......"},
		},
		{
			name: "interior island",
			in:   []string{"...#..", "...#..", "......", "..##..", "...#..", "......"},
			want: []string{"......", "......", "......", "..##..", "...#..", "......"},
		},
		{
			name: "right edge does not reach next row's interior",
			in:   []string{".......", ".....##", ".#.....", "..#....", "......."},
			want: []string{".......", ".......", ".#.....", "..#....", "......."},
		},
		{name: "one pixel", in: []string{"#"}, want: []string{"."}},
		{name: "one row", in: []string{"#..##"}, want: []string{"....."}},
		{name: "one column", in: []string{"#", ".", "#"}, want: []string{".", ".", "."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mask, want := edgeTestMask(tc.in), edgeTestMask(tc.want)
			clearEdges(mask)
			if !bytes.Equal(mask.Pix, want.Pix) {
				t.Fatalf("cleared %v: got %v, want %v", tc.in, mask.Pix, want.Pix)
			}
		})
	}
}

func edgeTestMask(rows []string) *image.Gray {
	mask := image.NewGray(image.Rect(0, 0, len(rows[0]), len(rows)))
	for y, row := range rows {
		for x := range row {
			if row[x] == '#' {
				mask.Pix[mask.PixOffset(x, y)] = 255
			}
		}
	}
	return mask
}

func TestClearEdgesAllSmallMasks(t *testing.T) {
	mask := image.NewGray(image.Rect(0, 0, 4, 4))
	for bits := 0; bits < 1<<len(mask.Pix); bits++ {
		for i := range mask.Pix {
			mask.Pix[i] = byte(bits>>i&1) * 255
		}
		want := referenceClearEdges(mask)
		clearEdges(mask)
		if !bytes.Equal(mask.Pix, want) {
			t.Fatalf("mask %016b: got %v, want %v", bits, mask.Pix, want)
		}
	}
}

// Clear the border, then scan the interior until no more pixels can be cleared.
func referenceClearEdges(mask *image.Gray) []byte {
	w, h := mask.Rect.Dx(), mask.Rect.Dy()
	result := bytes.Clone(mask.Pix)
	for y := range h {
		for x := range w {
			if x == 0 || y == 0 || x == w-1 || y == h-1 {
				result[y*w+x] = 0
			}
		}
	}
	for {
		changed := false
		for y := 1; y < h-1; y++ {
			for x := 1; x < w-1; x++ {
				i := y*w + x
				if result[i] == 0 {
					continue
				}
				touchesCleared := false
				for ny := y - 1; ny <= y+1; ny++ {
					for nx := x - 1; nx <= x+1; nx++ {
						neighbor := ny*w + nx
						touchesCleared = touchesCleared || mask.Pix[neighbor] != result[neighbor]
					}
				}
				if touchesCleared {
					result[i] = 0
					changed = true
				}
			}
		}
		if !changed {
			return result
		}
	}
}
