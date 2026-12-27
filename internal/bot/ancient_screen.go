package bot

import (
	"context"
	"image"
	"regexp"
	"strings"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/vision"

	"gocv.io/x/gocv"
	xdraw "golang.org/x/image/draw"
)

var ancientLevelLabel = regexp.MustCompile(`(?i)^[li]?v[li1][li]*\s*`)

func ancientControl(screen image.Image, which int) (image.Point, bool, error) {
	regions := [...]image.Rectangle{image.Rect(475, 265, 805, 295), image.Rect(581, 370, 695, 420)}
	names := [...]string{"ancients/quantity-title.png", "ancients/quantity-okay.png"}
	found, err := vision.MatchControl(screen, regions[which], names[which])
	r := vision.Rect(screen, regions[which])
	return r.Min.Add(r.Size().Div(2)), found, err
}
func ancientQuantityDialog(screen image.Image) bool {
	if screen == nil || screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return false
	}
	// The title belongs to this quantity window, not another cream game modal.
	r := vision.Rect(screen, image.Rect(410, 310, 411, 311))
	red, g, b := rgb(screen.At(r.Min.X, r.Min.Y))
	if red < 230 || g < 220 || b < 150 {
		return false
	}
	_, found, err := ancientControl(screen, 0)
	return found && err == nil
}
func ancientTabSelected(screen image.Image) bool {
	if screen == nil {
		return false
	}
	b := screen.Bounds()
	r := vision.Rect(screen, image.Rect(260, 129, 299, 156))
	gold, total := 0, 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			red, g, blue := rgb(screen.At(x, y))
			total++
			if red >= 160 && g >= 100 && g <= 145 && blue <= 60 {
				gold++
			}
		}
	}
	return b.Dx() >= 640 && total > 0 && gold*4 >= total
}
func ancientTabPoint(screen image.Image, heroes bool) image.Point {
	x := 286
	if heroes {
		x = 80
	}
	r := vision.Rect(screen, image.Rect(x, 145, x+1, 146))
	return r.Min
}
func ancientButtons(screen image.Image) []image.Point {
	if screen == nil {
		return nil
	}
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	var rows []image.Point
	first, last := -1, -1
	gap := max(3, h/100)
	top, bottom := b.Min.Y+h*275/720, b.Min.Y+h*718/720
	for y := top; y < bottom+gap; y++ {
		blue, n := 0, 0
		if y < bottom {
			for x := b.Min.X + w*65/1000; x < b.Min.X+w*70/1000; x += max(1, w/500) {
				r, g, bl := rgb(screen.At(x, y))
				n++
				if bl > 150 && bl > r+40 && bl >= g-10 && g > 90 {
					blue++
				}
			}
		}
		if n > 0 && blue*10 > n*3 {
			if first < 0 {
				first = y
			}
			last = y
			continue
		}
		if first >= 0 && y-last > gap {
			if first > top+gap && last < bottom-gap && last-first > h*75/1000 && last-first < h/7 {
				point := image.Pt(b.Min.X+w*95/1000, (first+last)/2)
				// A complete button can still have its level clipped by the list header.
				if ancientLevelRegion(screen, point).Min.Y >= top {
					rows = append(rows, point)
				}
			}
			first = -1
		}
	}
	return rows
}
func ancientLevelRegion(screen image.Image, p image.Point) image.Rectangle {
	b := screen.Bounds()
	return image.Rect(b.Min.X+b.Dx()*35/1280, p.Y-b.Dy()*100/1000, b.Min.X+b.Dx()*195/1280, p.Y-b.Dy()*58/1000)
}

// Preserve antialiased yellow strokes on small panels. Both gray
// backgrounds and the purple outline have little or no green excess.
func smallAncientLevelMask(screen image.Image, region image.Rectangle) *image.Gray {
	mask := image.NewGray(image.Rect(0, 0, region.Dx(), region.Dy()))
	for y := 0; y < region.Dy(); y++ {
		for x := 0; x < region.Dx(); x++ {
			_, g, b := rgb(screen.At(region.Min.X+x, region.Min.Y+y))
			mask.Pix[y*mask.Stride+x] = byte(255 - max(g-b, 0))
		}
	}
	return mask
}

func ancientLevelOne(screen image.Image, point image.Point) (bool, error) {
	reference, err := vision.Template("ancients/level-one.png")
	if err != nil {
		return false, err
	}
	region := ancientLevelRegion(screen, point)
	width := screen.Bounds().Dx()
	size := region.Size()
	var mask *image.Gray
	if width < 1280 {
		// In the 2560-wide reference the common Lvl prefix dominates
		// at small scales. Keep the final stroke, digit and trailing space.
		const prefix = 98
		region.Min.X += prefix * width / 2560
		digits := image.NewRGBA(image.Rect(0, 0, reference.Bounds().Dx()-prefix, reference.Bounds().Dy()))
		xdraw.Draw(digits, digits.Bounds(), reference, image.Pt(prefix, 0), xdraw.Src)
		reference = digits
		ink := smallAncientLevelMask(screen, region.Inset(-2))
		mask = image.NewGray(image.Rectangle{Max: ink.Bounds().Size().Mul(2)})
		xdraw.CatmullRom.Scale(mask, mask.Bounds(), ink, ink.Bounds(), xdraw.Src, nil)
		size = region.Size().Mul(2)
	} else {
		mask, err = gameTextMask(screen, region.Inset(-max(2, width/640)), 0)
		if err != nil {
			return false, err
		}
	}
	scene, err := gocv.ImageToMatRGB(mask)
	if err != nil {
		return false, err
	}
	defer scene.Close()
	score, err := vision.ControlScore(scene, reference, size)
	return score >= 0.90, err
}

func ancientNameRegion(screen image.Image, p image.Point) image.Rectangle {
	b := screen.Bounds()
	return image.Rect(b.Min.X+b.Dx()*170/1280, p.Y-b.Dy()*100/1000, b.Min.X+b.Dx()*570/1280, p.Y-b.Dy()*58/1000)
}

type ancientScreenRow struct {
	name, level string
	point       image.Point
}
type ancientNameAnchor struct {
	name string
	y    int
}
type ancientObservation struct {
	frame     gameFrame
	rows      []ancientScreenRow
	anchors   []ancientNameAnchor
	namesOnly bool
	okay      bool
}

func ancientScrollArrow(screen image.Image, direction int) (image.Point, bool, error) {
	r, name := image.Rect(576, 276, 596, 294), "ancients/scroll-up.png"
	if direction > 0 {
		r, name = image.Rect(576, 699, 596, 717), "ancients/scroll-down.png"
	}
	found, err := vision.MatchControl(screen, r, name)
	box := vision.Rect(screen, r)
	if err == nil && !found && direction > 0 && box.Dy() <= 12 {
		// Rounding the compact lower arrow can include the surrounding rail.
		found, err = vision.MatchTrimmedControl(screen, r, name, image.Pt(0, 1))
	}
	return box.Min.Add(box.Size().Div(2)), found, err
}

func readAncientTitle(ctx context.Context, screen image.Image, crop image.Rectangle) (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ ,'"
	width := screen.Bounds().Dx()
	// Resize the color crop first. Binarizing a small title first erases
	// the distinction between rounded letters such as o and e.
	if width < 1920 {
		screen = scaleTextCrop(screen, crop, crop.Size().Mul(2560).Div(width))
		crop = screen.Bounds()
	}
	read := func(threshold int) (string, error) {
		raw, err := readGameText(ctx, screen, crop, 1, 7, threshold, alphabet)
		if err != nil {
			return "", err
		}
		// Purple artwork can produce a standalone letter between card titles.
		name, subtitle, ok := strings.Cut(raw, ",")
		if !ok || strings.TrimSpace(subtitle) == "" {
			return "", nil
		}
		return strings.TrimSpace(name), nil
	}
	if width < 1280 {
		// Preserve thin strokes. Retry a missing or unknown name with the
		// standard threshold to separate letters joined by antialiasing.
		name, err := read(-180)
		if err != nil || ancientcalc.KnownAncientName(name) {
			return name, err
		}
	}
	return read(-205)
}

func readAncientNames(ctx context.Context, frame gameFrame) (ancientObservation, error) {
	out := ancientObservation{frame: frame, namesOnly: true}
	if !frame.context.ancients {
		return out, nil
	}
	b := frame.image.Bounds()
	region := vision.Rect(frame.image, image.Rect(170, 275, 570, 699))
	// Titles extend to the left of the portrait. Scan only that part for
	// purple outlines, but keep the full width when reading the title.
	scanEnd := region.Min.X + region.Dx()*2/3
	first, last := -1, -1
	gap := max(2, b.Dy()/200)
	for y := region.Min.Y; y < region.Max.Y+gap; y++ {
		pink := 0
		if y < region.Max.Y {
			for x := region.Min.X; x < scanEnd; x++ {
				r, g, bl := rgb(frame.image.At(x, y))
				if r > 150 && bl > 150 && g < 140 {
					pink++
				}
			}
		}
		if pink >= max(3, b.Dx()/1000) {
			if first < 0 {
				first = y
			}
			last = y
			continue
		}
		if first < 0 || y-last <= gap {
			continue
		}
		if last-first >= b.Dy()/100 && last-first < b.Dy()/25 {
			padding := max(gap, b.Dy()/100)
			crop := image.Rect(region.Min.X, first-padding, region.Max.X, last+padding+1).Intersect(b)
			name, err := readAncientTitle(ctx, frame.image, crop)
			if err != nil {
				return out, err
			}
			if name != "" {
				out.anchors = append(out.anchors, ancientNameAnchor{name, (first + last) / 2})
			}
		}
		first = -1
	}
	return out, nil
}

func readAncientLevel(ctx context.Context, screen image.Image, point image.Point) (string, error) {
	const alphabet = "0123456789.eElLvViI"
	region := ancientLevelRegion(screen, point)
	width := screen.Bounds().Dx()
	if width >= 1280 {
		return readGameText(ctx, screen, region, 2, 7, 0, alphabet)
	}
	// Leave space above and below the small Lvl prefix before scaling.
	listTop := screen.Bounds().Min.Y + screen.Bounds().Dy()*275/720
	region.Min.Y = max(listTop, region.Min.Y-1)
	region.Max.Y++
	region = region.Intersect(screen.Bounds())
	mask := smallAncientLevelMask(screen, region)
	scaled := image.NewGray(image.Rect(0, 0, region.Dx()*2560/width, region.Dy()*2560/width))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), mask, mask.Bounds(), xdraw.Src, nil)
	return readTextImage(ctx, scaled, 7, alphabet)
}

func readAncientObservation(ctx context.Context, frame gameFrame) (ancientObservation, error) {
	out := ancientObservation{frame: frame}
	screen := frame.image
	if frame.context.ancientDialog {
		_, out.okay, _ = ancientControl(screen, 1)
		return out, nil
	}
	if !frame.context.ancients {
		return out, nil
	}
	names, err := readAncientNames(ctx, frame)
	if err != nil {
		return out, err
	}
	out.anchors = names.anchors
	for _, point := range ancientButtons(screen) {
		var name string
		for _, anchor := range out.anchors {
			if anchor.y >= ancientNameRegion(screen, point).Min.Y && anchor.y < ancientNameRegion(screen, point).Max.Y {
				name = anchor.name
				break
			}
		}
		if name == "" {
			continue
		}
		// Short Lvl1 text loses its final digit in OCR; match the complete level crop.
		one, err := ancientLevelOne(screen, point)
		if err != nil {
			return out, err
		}
		if one {
			out.rows = append(out.rows, ancientScreenRow{name, "1", point})
			continue
		}
		raw, err := readAncientLevel(ctx, screen, point)
		if err != nil {
			return out, err
		}
		raw = ancientLevelLabel.ReplaceAllString(strings.TrimSpace(raw), "")
		if _, err := ancientcalc.Value(raw); err != nil {
			raw = ""
		}
		out.rows = append(out.rows, ancientScreenRow{name, raw, point})
	}
	return out, nil
}
