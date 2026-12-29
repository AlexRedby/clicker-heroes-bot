package bot

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"clicker-heroes-bot/internal/vision"

	xdraw "golang.org/x/image/draw"
)

func TestGameNumberAndCroppedOCR(t *testing.T) {
	for input, want := range map[string]float64{"0": math.Inf(-1), "225": 2.3521825, "1.259e71": 71.1000258, "1.168e367": 367.067443} {
		got, ok := parseGameNumber(input)
		if !ok || (math.IsInf(want, -1) && !math.IsInf(got, -1)) || (!math.IsInf(want, -1) && math.Abs(got-want) > 0.001) {
			t.Fatalf("parseGameNumber(%q) = %v, %t", input, got, ok)
		}
	}
	for _, input := range []string{"", "MAX", "1.2e", "1.2e7x", "-5", "91537e69", "9.537069", ".882e201"} {
		if _, ok := parseGameNumber(input); ok {
			t.Fatalf("accepted %q", input)
		}
	}
	if _, err := exec.LookPath("tesseract"); err != nil {
		if os.Getenv("REQUIRE_OCR_TESTS") == "1" {
			t.Fatal("required Tesseract is not installed")
		}
		t.Skip("Tesseract is not installed")
	}
	screen := loadTestImage(t, "../../testdata/no-fish-game-screen.jpg")
	gold, err := readHeroGold(context.Background(), screen)
	if err != nil || math.Abs(gold-71.1000258) > 0.001 {
		t.Fatalf("gold = %v, error = %v", gold, err)
	}
	price, err := readHeroPrice(context.Background(), screen, image.Pt(81, 210))
	if err != nil || math.Abs(price-2.3521825) > 0.001 {
		t.Fatalf("first hero price = %v, error = %v", price, err)
	}
	button, found := findHeroLevelButton(screen)
	if !found {
		t.Fatal("runtime hero button missing")
	}
	terraPrice, err := readHeroPrice(context.Background(), screen, button)
	if err != nil || math.Abs(terraPrice-(69+math.Log10(9.537))) > 0.001 {
		t.Fatalf("runtime Terra price=%v error=%v", terraPrice, err)
	}
	largeScreen := loadTestImage(t, "../../testdata/hero-panel-max.png")
	largeGold, err := readHeroGold(context.Background(), largeScreen)
	if err != nil || math.Abs(largeGold-367.067443) > 0.001 {
		t.Fatalf("large screenshot gold = %v, error = %v", largeGold, err)
	}
	if level, err := readHeroLevel(context.Background(), screen, image.Pt(81, 498)); err != nil || level != 5 {
		t.Fatalf("Terra level = %d, error = %v", level, err)
	}
	if level, err := readHeroLevel(context.Background(), screen, image.Pt(81, 210)); err != nil || level != 1300 {
		t.Fatalf("Frostleaf level = %d, error = %v", level, err)
	}
	if err := checkHeroOCR(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestHeroShortHirePrices(t *testing.T) {
	requireAncientOCR(t)
	screen := loadTestImage(t, "../../testdata/hero-post-transcension-start.png")
	for _, tc := range []struct {
		button image.Point
		price  float64
	}{
		{image.Pt(204, 865), 50},
		{image.Pt(204, 1076), 250},
	} {
		got, err := readHeroPrice(context.Background(), screen, tc.button)
		if err != nil || math.Abs(got-math.Log10(tc.price)) > 0.001 {
			t.Fatalf("button=%v price=%v err=%v, want %v", tc.button, got, err, tc.price)
		}
	}
}

func TestHeroLevelOnRealScreensAndOverlay(t *testing.T) {
	if _, err := exec.LookPath("tesseract"); err != nil {
		if os.Getenv("REQUIRE_OCR_TESTS") == "1" {
			t.Fatal(err)
		}
		t.Skip("Tesseract is not installed")
	}
	ctx := context.Background()
	for _, tc := range []struct {
		path    string
		y, want int
	}{
		{"../../testdata/hero-panel-max.png", 896, 4367},
		{"../../testdata/hero-alabaster-white-artwork.png", 894, 1},
		{"../../testdata/hero-owned-disabled.png", 917, 4695},
		{"../../testdata/hero-tsuchi-x1.png", 894, 11873},
		{"../../testdata/hero-scrollbar-before.png", 894, 1998},
		{"../../testdata/fish-over-scrollbar.png", 894, 2035},
	} {
		screen := loadTestImage(t, tc.path)
		got, err := readHeroLevel(ctx, screen, image.Pt(204, tc.y))
		if err != nil || got != tc.want {
			t.Fatalf("%s level=%d error=%v", tc.path, got, err)
		}
	}
	screen := loadTestImage(t, "../../testdata/no-fish-game-screen.jpg")
	button, _ := findHeroLevelButton(screen)
	fish, err := vision.Template("orange-fish.png")
	if err != nil {
		t.Fatal(err)
	}
	small := image.NewRGBA(image.Rect(0, 0, fish.Bounds().Dx()*50/fish.Bounds().Dy(), 50))
	xdraw.ApproxBiLinear.Scale(small, small.Bounds(), fish, fish.Bounds(), draw.Src, nil)
	after := image.NewRGBA(screen.Bounds())
	draw.Draw(after, after.Bounds(), screen, screen.Bounds().Min, draw.Src)
	pos := image.Pt(screen.Bounds().Dx()*32/100, button.Y-screen.Bounds().Dy()*3/100)
	draw.Draw(after, small.Bounds().Add(pos), small, image.Point{}, draw.Over)
	level, err := readHeroLevel(ctx, after, button)
	if err == nil && level > 5 {
		t.Fatalf("fish overlay falsely increased level: %d", level)
	}
	// A missing/covered level must not be interpreted as zero or a successful purchase.
	draw.Draw(after, image.Rect(266, 480, 390, 510), image.NewUniform(color.Black), image.Point{}, draw.Src)
	if _, err := readHeroLevel(ctx, after, button); err == nil {
		t.Fatal("covered level was accepted")
	}
}

func TestAlabasterWhiteArtworkObservation(t *testing.T) {
	requireAncientOCR(t)
	screen := loadTestImage(t, "../../testdata/hero-alabaster-white-artwork.png")
	frame := gameFrame{image: screen, context: gameContext{known: true, heroes: true, bounds: screen.Bounds()}}
	readers := heroReaders{readHeroGold, readHeroPrice, readHeroLevel}
	out, err := readHeroObservation(context.Background(), frame, readers, nil)
	if err != nil || !out.found || !out.owned || out.button != image.Pt(204, 894) || out.level != 1 {
		t.Fatalf("Alabaster observation=%+v error=%v", out, err)
	}
	confirmed, err := readHeroObservation(context.Background(), frame, readers, &out)
	if err != nil || !confirmed.stable || confirmed.level != 1 {
		t.Fatalf("Alabaster confirmation=%+v error=%v", confirmed, err)
	}
	// Keep the name and white artwork while covering the actual level line.
	covered := image.NewRGBA(screen.Bounds())
	draw.Draw(covered, covered.Bounds(), screen, screen.Bounds().Min, draw.Src)
	b := screen.Bounds()
	draw.Draw(covered, image.Rect(b.Dx()*26/100, out.button.Y-b.Dy()*2/100, b.Dx()*36/100, out.button.Y+b.Dy()/100), image.NewUniform(color.Black), image.Point{}, draw.Src)
	if _, err := readHeroLevel(context.Background(), covered, out.button); err == nil {
		t.Fatal("Alabaster name or artwork accepted as a covered level")
	}
}

func TestOCRCancellationAndDiagnostics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture is Unix only")
	}
	original := tesseractExecutable
	t.Cleanup(func() { tesseractExecutable = original })
	fake := filepath.Join(t.TempDir(), "tesseract")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexec sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	tesseractExecutable = fake
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := runTesseract(ctx, nil)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatalf("slow OCR cancellation: %v elapsed=%s", err, time.Since(start))
	}
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho missing-traineddata >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err = runTesseract(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "missing-traineddata") {
		t.Fatalf("OCR diagnostics lost: %v", err)
	}
	if err := os.WriteFile(fake, []byte("#!/bin/sh\necho 'List of available languages (1):'\necho osd\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := checkHeroOCR(context.Background()); err == nil {
		t.Fatal("missing English data accepted")
	}
}

func TestHeroEconomyOnUserScreens(t *testing.T) {
	if _, err := exec.LookPath("tesseract"); err != nil {
		if os.Getenv("REQUIRE_OCR_TESTS") == "1" {
			t.Fatal(err)
		}
		t.Skip("Tesseract is not installed")
	}
	ctx := context.Background()
	for _, tc := range []struct {
		path     string
		mantissa float64
		exponent int
	}{
		{"../../testdata/hero-gog-before.png", 2.730, 227},
		{"../../testdata/hero-gog-tooltip.png", 1.710, 226},
		{"../../testdata/hero-economy-x1.png", 1.651, 449},
		{"../../testdata/hero-tsuchi-x1.png", 8.465, 848},
		{"../../testdata/hero-gold-leading-digit.png", 8.882, 201},
		{"../../testdata/hero-owned-disabled.png", 5.190, 372},
		{"../../testdata/hero-scrollbar-before.png", 1.113, 560},
		{"../../testdata/fish-over-scrollbar.png", 5.003, 562},
	} {
		screen := loadTestImage(t, tc.path)
		gold, err := readHeroGold(ctx, screen)
		if err != nil || math.Abs(gold-(float64(tc.exponent)+math.Log10(tc.mantissa))) > 0.001 {
			t.Fatalf("%s gold=%v error=%v", tc.path, gold, err)
		}
	}
	screen := loadTestImage(t, "../../testdata/hero-economy-x1.png")
	current, found := findHeroLevelButton(screen)
	if !found {
		t.Fatal("current hero not found")
	}
	next, found := findNextHeroButton(screen, current)
	if !found {
		t.Fatal("locked next hero not found")
	}
	for _, tc := range []struct {
		button   image.Point
		mantissa float64
		exponent int
	}{
		{current, 2.955, 414},
		{next, 3.828, 499},
	} {
		price, err := readHeroPrice(ctx, screen, tc.button)
		if err != nil || math.Abs(price-(float64(tc.exponent)+math.Log10(tc.mantissa))) > 0.001 {
			t.Fatalf("button=%v price=%v error=%v", tc.button, price, err)
		}
	}
	if level, err := readHeroLevel(ctx, screen, current); err != nil || level != 6122 {
		t.Fatalf("Wepwawet level=%d error=%v", level, err)
	}
	// A fully covered price must remain unreadable rather than turn into a purchase decision.
	covered := image.NewRGBA(screen.Bounds())
	draw.Draw(covered, covered.Bounds(), screen, screen.Bounds().Min, draw.Src)
	b := screen.Bounds()
	draw.Draw(covered, image.Rect(b.Dx()*52/1000, next.Y, b.Dx()*15/100, next.Y+b.Dy()*6/100), image.NewUniform(color.Black), image.Point{}, draw.Src)
	if _, err := readHeroPrice(ctx, covered, next); err == nil {
		t.Fatal("covered price was accepted")
	}
}

func TestOCRProcessBudget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture is Unix only")
	}
	original, originalTimeout := tesseractExecutable, ocrTimeout
	t.Cleanup(func() { tesseractExecutable, ocrTimeout = original, originalTimeout })
	t.Setenv("OMP_THREAD_LIMIT", "999")
	t.Setenv("CH_OCR_TEST_ENV", "preserved")
	fake := filepath.Join(t.TempDir(), "tesseract")
	tesseractExecutable = fake
	write := func(script string) {
		t.Helper()
		if err := os.WriteFile(fake, []byte("#!/bin/sh\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("printf '%s:%s' \"$OMP_THREAD_LIMIT\" \"$CH_OCR_TEST_ENV\"\n")
	out, err := runTesseract(context.Background(), nil)
	if err != nil || out != "1:preserved" {
		t.Fatalf("child environment: %q %v", out, err)
	}
	// A valid slow execution must survive the old one-second deadline.
	write("sleep 1.1\necho done\n")
	out, err = runTesseract(context.Background(), nil)
	if err != nil || strings.TrimSpace(out) != "done" {
		t.Fatalf("slow valid OCR: %q %v", out, err)
	}
	write("exec sleep 10\n")
	ocrTimeout = 30 * time.Millisecond
	start := time.Now()
	_, err = runTesseract(context.Background(), nil)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Fatalf("execution budget not honored: %v", err)
	}
	// Cancellation remains effective before an execution slot is available.
	ocrSlots <- struct{}{}
	ocrSlots <- struct{}{}
	defer func() { <-ocrSlots; <-ocrSlots }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	_, err = runTesseract(ctx, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("queued cancellation: %v", err)
	}
}

func TestHeroGoldWithBrightScenery(t *testing.T) {
	requireAncientOCR(t)
	source := loadTestImage(t, "../../testdata/hero-economy-x1.png")
	b := source.Bounds()
	screen := image.NewRGBA(b)
	draw.Draw(screen, b, source, b.Min, draw.Src)
	// Bright scenery intrudes from the right edge of the translucent gold panel.
	right := b.Dx() * 34 / 100
	draw.Draw(screen, image.Rect(right-b.Dx()/95, 0, right, b.Dy()/8), image.White, image.Point{}, draw.Src)
	gold, err := readHeroGold(t.Context(), screen)
	if err != nil || math.Abs(gold-(449+math.Log10(1.651))) > 0.001 {
		t.Fatalf("gold with bright scenery = %v, error = %v", gold, err)
	}
}

func TestGoldTimeoutDoesNotRetryMask(t *testing.T) {
	screen := loadTestImage(t, "../../testdata/hero-tsuchi-x1.png")
	original, originalTimeout := tesseractExecutable, ocrTimeout
	t.Cleanup(func() { tesseractExecutable, ocrTimeout = original, originalTimeout })
	// Expire the execution budget after acquiring the slot. Count attempts
	// at the caller, even if the child never gets scheduled.
	tesseractExecutable = filepath.Join(t.TempDir(), "unused-tesseract")
	ocrTimeout = 0
	var wait, execution timingSamples
	_, err := readHeroGold(withTimingCollector(t.Context(), &wait, &execution), screen)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if attempts, rate := wait.Snapshot().Count, execution.timeoutRate(); attempts != 1 || rate != "ocr-timeouts=1/1 (100.00%)" {
		t.Fatalf("expected one timed-out mask, got %d attempts, %s", attempts, rate)
	}
}

func TestNonGildedSuccessorPurchaseDecision(t *testing.T) {
	if _, err := exec.LookPath("tesseract"); err != nil {
		if os.Getenv("REQUIRE_OCR_TESTS") == "1" {
			t.Fatal(err)
		}
		t.Skip("Tesseract is not installed")
	}
	screen := loadTestImage(t, "../../testdata/hero-nongilded-successor.jpg")
	now := time.Now()
	frame := gameFrame{id: 1, layout: 1, at: now, image: screen, context: gameContext{known: true, heroes: true, bounds: screen.Bounds()}}
	out, err := readHeroObservation(context.Background(), frame, heroReaders{readHeroGold, readHeroPrice, readHeroLevel}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !out.found || !out.owned || out.level != 99 || math.Abs(out.gold-(1016+math.Log10(9.485))) > 0.001 || math.Abs(out.nextPrice-(1999+math.Log10(2.039))) > 0.001 {
		t.Fatalf("incorrect decision inputs: %+v", out)
	}
	p := heroRunner{enabled: true}
	p.observe(out, observation{}, now)
	a, ok := p.action(now)
	if !ok || a.kind != buyHero || a.point != out.button {
		t.Fatalf("Skogur purchase missing: %+v %t", a, ok)
	}
}

func TestSkogurHirePriceAndTsuchiDecision(t *testing.T) {
	if _, err := exec.LookPath("tesseract"); err != nil {
		if os.Getenv("REQUIRE_OCR_TESTS") == "1" {
			t.Fatal(err)
		}
		t.Skip("Tesseract is not installed")
	}
	screen := loadTestImage(t, "../../testdata/hero-skogur-hire.png")
	now := time.Now()
	c, err := recognizedGame(screen)
	if err != nil || !c.heroes {
		t.Fatalf("context=%+v err=%v", c, err)
	}
	frame := gameFrame{id: 1, layout: 1, at: now, image: screen, context: c}
	out, err := readHeroObservation(context.Background(), frame, heroReaders{readHeroGold, readHeroPrice, readHeroLevel}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !out.found || !out.owned || out.level != 16014 || math.Abs(out.gold-(996+math.Log10(3.742))) > 0.001 || math.Abs(out.nextPrice-(999+math.Log10(2.039))) > 0.001 {
		t.Fatalf("incorrect inputs: %+v", out)
	}
	p := heroRunner{enabled: true}
	p.observe(out, observation{}, now)
	a, ok := p.action(now)
	if !ok || a.kind != buyHero || a.point != out.button {
		t.Fatalf("Tsuchi purchase missing: %+v %t", a, ok)
	}
	// Readability cannot turn a fully hidden successor price into a purchase decision.
	next, found := findNextHeroButton(screen, out.button)
	if !found {
		t.Fatal("successor missing")
	}
	covered := image.NewRGBA(screen.Bounds())
	draw.Draw(covered, covered.Bounds(), screen, screen.Bounds().Min, draw.Src)
	b := screen.Bounds()
	draw.Draw(covered, image.Rect(b.Dx()*74/1000, next.Y+b.Dy()*7/1000, b.Dx()*137/1000, next.Y+b.Dy()*35/1000), image.NewUniform(color.Black), image.Point{}, draw.Src)
	if _, err := readHeroPrice(context.Background(), covered, next); !errors.Is(err, errUnreadableGameNumber) {
		t.Fatalf("covered price=%v", err)
	}
}

func TestGoldOCRSingleProcessAndObstruction(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("process-count wrapper is Unix only")
	}
	realTesseract, err := exec.LookPath("tesseract")
	if err != nil {
		if os.Getenv("REQUIRE_OCR_TESTS") == "1" {
			t.Fatal(err)
		}
		t.Skip("Tesseract is not installed")
	}
	original := tesseractExecutable
	t.Cleanup(func() { tesseractExecutable = original })
	calls := filepath.Join(t.TempDir(), "calls")
	t.Setenv("CH_OCR_TEST_CALLS", calls)
	t.Setenv("CH_OCR_REAL_TESSERACT", realTesseract)
	tesseractExecutable = filepath.Join(t.TempDir(), "tesseract")
	wrapper := "#!/bin/sh\necho call >> \"$CH_OCR_TEST_CALLS\"\nexec \"$CH_OCR_REAL_TESSERACT\" \"$@\"\n"
	if err := os.WriteFile(tesseractExecutable, []byte(wrapper), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path string
		want float64
	}{
		{"../../testdata/no-fish-game-screen.jpg", 71 + math.Log10(1.259)},
		{"../../testdata/hero-tsuchi-x1.png", 848 + math.Log10(8.465)},
	} {
		if err := os.WriteFile(calls, nil, 0600); err != nil {
			t.Fatal(err)
		}
		screen := loadTestImage(t, tc.path)
		gold, err := readHeroGold(context.Background(), screen)
		if err != nil || math.Abs(gold-tc.want) > 0.001 {
			t.Fatalf("%s gold=%v error=%v", tc.path, gold, err)
		}
		data, err := os.ReadFile(calls)
		if err != nil || string(data) != "call\n" {
			t.Fatalf("%s required an extra OCR process: %q %v", tc.path, data, err)
		}
	}
	screen := loadTestImage(t, "../../testdata/hero-tsuchi-x1.png")
	covered := image.NewRGBA(screen.Bounds())
	draw.Draw(covered, covered.Bounds(), screen, screen.Bounds().Min, draw.Src)
	header := image.Rect(0, 0, covered.Bounds().Dx(), covered.Bounds().Dy()/5)
	draw.Draw(covered, header, image.NewUniform(color.Black), image.Point{}, draw.Src)
	if _, err := readHeroGold(context.Background(), covered); !errors.Is(err, errUnreadableGameNumber) {
		t.Fatalf("covered gold was accepted: %v", err)
	}
}
