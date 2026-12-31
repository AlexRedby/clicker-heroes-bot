package bot

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/planfile"
	"clicker-heroes-bot/internal/timelapse"
	"clicker-heroes-bot/internal/vision"

	xdraw "golang.org/x/image/draw"
)

func TestCompactHUDTextRequiresIdenticalSource(t *testing.T) {
	bounds := image.Rect(-20, 10, 940, 550)
	hud := image.NewRGBA(bounds)
	for _, tc := range []struct {
		name   string
		region image.Rectangle
		same   func(image.Image, image.Image) bool
		stroke uint8
	}{
		{"zone", progressionZoneRegion(hud), sameOfferZone, 181},
		{"wallet", vision.Rect(hud, chooserWallet.region), chooserWallet.same, 231},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.region
			a, b := image.NewRGBA(bounds), image.NewRGBA(bounds)
			if tc.same(a, b) {
				t.Fatal("empty compact text accepted")
			}
			// A lone pixel just above the cutoff can disappear when resampled.
			// It must not pass as a complete label in the original resolution.
			a.Set(r.Min.X+4, r.Min.Y+4, color.Gray{Y: tc.stroke})
			if tc.same(a, a) {
				t.Fatal("accepted a stroke removed by color scaling")
			}
			draw.Draw(a, r.Inset(3), image.White, image.Point{}, draw.Src)
			draw.Draw(b, r.Inset(3), image.White, image.Point{}, draw.Src)
			if !tc.same(a, b) {
				t.Fatal("unchanged compact text rejected")
			}
			// A dim neighbor can affect a thin digit after color interpolation.
			b.Set(r.Min.X+2, r.Min.Y+3, color.Gray{Y: 70})
			if tc.same(a, b) {
				t.Fatal("reused compact text after a sub-threshold change")
			}
		})
	}
}

func TestTimelapseOfferChooserEvidence(t *testing.T) {
	hud := image.NewRGBA(image.Rect(0, 0, 2560, 1440))
	icon := vision.Rect(hud, image.Rect(1197, 368, 1257, 409))
	poolTemplate, err := vision.Template("ui/autoclicker-pool.png")
	if err != nil {
		t.Fatal(err)
	}
	draw.Draw(hud, icon, poolTemplate, poolTemplate.Bounds().Min, draw.Src)
	draw.Draw(hud, icon, image.NewUniform(color.RGBA{A: 100}), image.Point{}, draw.Over)
	wallet, counter := vision.Rect(hud, chooserWallet.region), autoClickerCountRegion(hud)
	for _, region := range []image.Rectangle{wallet, counter} {
		draw.Draw(hud, region.Inset(5), image.White, image.Point{}, draw.Src)
	}
	row := timelapse.Row{Hours: 8, Rubies: 100}
	count := timelapse.ClickerPool{Free: 1, Owned: 3}
	estimate := &timelapse.NogardnitPreview{StartZone: 41, Observed: count, Offers: []timelapse.NogardnitProjection{{
		Hours: 8, Rubies: 90, NoBonusZones: 151, ObservedPoolZones: 153, AllFreeZones: 156, DistinctPartial: &timelapse.PartialPool{Free: 1, Zones: 153},
	}}}
	for _, tc := range []string{"new count", "hidden", "changed counter", "covered icon", "changed balance", "changed balance without counter", "no distinct gain", "unavailable"} {
		t.Run(tc, func(t *testing.T) {
			visit := timelapseOfferVisit{preview: &timelapsePreview{}, free: 3}
			visit.preview.State.Rubies, visit.preview.State.AutoClickers = 700, 3
			ui := rubyShopObservation{Dialog: "timelapse", TimelapsePrices: map[int]int{8: 90}, Rubies: 700, Clickers: &count}
			after := compactCrop(hud, hud.Bounds())
			projection := *estimate
			switch tc {
			case "hidden":
				ui.Clickers = nil
			case "changed counter":
				draw.Draw(after, counter, image.Black, image.Point{}, draw.Src)
			case "covered icon":
				draw.Draw(after, icon, image.Black, image.Point{}, draw.Src)
			case "changed balance", "changed balance without counter":
				if tc == "changed balance without counter" {
					ui.Clickers = nil
				}
				draw.Draw(after, wallet, image.Black, image.Point{}, draw.Src)
			case "no distinct gain":
				projection.Offers = []timelapse.NogardnitProjection{{Hours: 8, Rubies: 90, NoBonusZones: 151, ObservedPoolZones: 151, AllFreeZones: 152}}
			case "unavailable":
				projection.Unavailable = "saved damage unavailable"
			}
			out := observation{frame: gameFrame{id: 1, image: hud}, rubyShop: ui, nogardnit: &projection}
			got := visit.chooserObservation(out, gameFrame{id: 2, image: after})
			report := timelapseOfferReport(visit.preview, row, got, "")
			if !strings.Contains(report, "displayed price 90 rubies") {
				t.Fatal(report)
			}
			switch tc {
			case "new count":
				if visit.free != -1 || !strings.Contains(report, "1 free / 3 owned") || !strings.Contains(report, "from zone 41") ||
					strings.Count(report, "+153") != 1 || !strings.Contains(report, "+151 zones without Nogardnit and +156") {
					t.Fatal(report)
				}
			case "hidden":
				if visit.free != 3 || got.Clickers != nil || visit.preview.NogardnitPreview != nil {
					t.Fatal(report)
				}
			case "changed counter", "covered icon":
				if visit.free != -1 || got.Rubies != 700 || got.Clickers != nil || visit.preview.NogardnitPreview != nil {
					t.Fatal(report)
				}
			case "changed balance", "changed balance without counter":
				if got.Rubies >= 0 || got.Clickers != nil || strings.Contains(report, "both balances cover") || !strings.Contains(report, "current ruby balance unavailable") {
					t.Fatal(report)
				}
			case "no distinct gain":
				if !strings.Contains(report, "no distinct gain") {
					t.Fatal(report)
				}
			case "unavailable":
				if strings.Contains(report, "no distinct gain") || strings.Contains(report, "Saved setup") {
					t.Fatal(report)
				}
			}
		})
	}
}

func TestTimelapseOfferChooserReplay(t *testing.T) {
	dir := os.Getenv("RUBY_DIALOG_FIXTURES")
	if dir == "" {
		t.Skip("local Ruby Shop frames unavailable")
	}
	requireOCR(t)
	screen, err := planfile.ReadScreenshot(filepath.Join(dir, "tl-offer.png"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := viewportContext(screen)
	ctx.window = "game"
	base := gameFrame{id: 10, context: ctx, image: screen}
	data := steamOfferSave(t, 5233)
	save := ancientcalc.DecodeSave(t.Context(), data)
	original, err := calculateTimelapsePreview(t.Context(), save, ancientcalc.BuildOptions{Reserve: "50%"}, 0)
	if err != nil || len(original.Forecast.Rows) == 0 || original.Forecast.Rows[0].Hours == 0 {
		t.Fatal(err, original.Forecast.Rows)
	}
	for _, tc := range []string{"match", "changed clickers", "changed wallet", "covered", "wrong wallet", "wrong total", "no run zone", "optional timeout"} {
		t.Run(tc, func(t *testing.T) {
			preview := original
			f := base
			now := time.Now()
			switch tc {
			case "covered":
				covered := compactCrop(screen, screen.Bounds())
				draw.Draw(covered, autoClickerCountRegion(screen), image.Black, image.Point{}, draw.Src)
				f.image = covered
			case "wrong wallet":
				preview.State.Rubies++
			case "wrong total":
				preview.State.AutoClickers++
			case "no run zone":
				preview.State.RunHighestFinished = nil
			}
			visit := &timelapseOfferVisit{preview: &preview, row: preview.Forecast.Rows[0], free: 1, step: readTimelapsePrice}
			tl := &timelapseRun{check: &timelapseCheck{
				source: f, save: save, wallet: preview.State, deadline: now.Add(12 * time.Second), visit: visit,
			}}
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{timelapse: tl})
			p.frame = f
			p.scheduleTimelapseOfferRead()
			if len(p.reads.jobs[timelapseAnalysis]) != 1 {
				t.Fatal("missing scheduled chooser read")
			}
			job := <-p.reads.jobs[timelapseAnalysis]
			if tc == "optional timeout" {
				job.chooser.deadline = now
			}
			out := p.analyze(t.Context(), timelapseAnalysis, job)
			if out.err != nil || out.rubyShop.TimelapsePrices[8] != 100 || out.rubyShop.Rubies != 5233 {
				t.Fatal("lost chooser prices", out.rubyShop, out.err)
			}
			p.frame.id++
			if tc == "changed clickers" || tc == "changed wallet" {
				region := autoClickerCountRegion(screen)
				if tc == "changed wallet" {
					region = vision.Rect(screen, chooserWallet.region)
				}
				changed := compactCrop(screen, screen.Bounds())
				draw.Draw(changed, region, image.Black, image.Point{}, draw.Src)
				p.frame.image = changed
			}
			p.acceptTimelapseOffer(out, time.Now())
			if tl.check != nil || p.export.requested || len(p.queue) != 0 || p.controls.isPaused() {
				t.Fatal("comparison retained the visit or requested input")
			}
			got := preview.NogardnitPreview
			if tc != "match" {
				if got != nil {
					t.Fatal("reported stale or incomplete evidence", got)
				}
				return
			}
			if got == nil || got.Unavailable != "" || got.StartZone != 41 || got.Observed != (timelapse.ClickerPool{Free: 3, Owned: 3}) || len(got.Offers) != 1 || got.Offers[0].Hours != visit.row.Hours {
				t.Fatal("expected the chooser count and saved run zone", got)
			}
			if offer := got.Offers[0]; offer.Rubies != out.rubyShop.TimelapsePrices[offer.Hours] {
				t.Fatal("forecast price used instead of the observed price", offer)
			}
		})
	}
}

func TestTimelapseOfferNativeReplay(t *testing.T) {
	dir := os.Getenv("CH_OFFER_SCREEN_DIR")
	if dir == "" {
		t.Skip("set CH_OFFER_SCREEN_DIR to replay local Timelapse shop captures")
	}
	requireOCR(t)
	now := time.Now()
	var screen image.Image
	var clicks []image.Point
	tl := &timelapseRun{}
	p := newGamePipeline(&pauseControl{}, heroInput{
		capture: func() (image.Image, error) { return screen, nil },
		click:   func(point image.Point) error { clicks = append(clicks, point); return nil },
	}, pipelineReaders{context: recognizedGame, window: func() string { return "game" }}, pipelineOptions{timelapse: tl, fishInterval: time.Second})
	load := func(name string) {
		t.Helper()
		raw, err := planfile.ReadScreenshot(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		roi, err := findViewport(raw, raw.Bounds())
		if err != nil {
			t.Fatal(err)
		}
		screen = compactCrop(raw, roi)
		now = time.Now()
		if err := p.capture(t.Context(), now); err != nil {
			t.Fatal(err)
		}
	}
	submit := func(want actionKind, r image.Rectangle) {
		t.Helper()
		p.plan(now)
		a, ok := p.nextAction(now)
		if !ok || a.kind != want || !a.point.In(vision.Rect(screen, r)) {
			t.Fatalf("expected %d in %v, got %+v (queued %t)", want, r, a, ok)
		}
		if acted, err := p.execute(t.Context(), a); err != nil || !acted {
			t.Fatalf("input refused %t %v", acted, err)
		}
		p.actionCompleted(actionResult{action: a, acted: true}, now)
		p.settleUntil = time.Time{}
		p.navigation.nextAction = time.Time{}
	}
	accept := func(kind analysisKind) observation {
		t.Helper()
		select {
		case job := <-p.reads.jobs[kind]:
			out := p.analyze(t.Context(), kind, job)
			if out.err != nil {
				t.Fatal(out.err)
			}
			if err := p.accept(t.Context(), out, time.Now()); err != nil {
				t.Fatal(err)
			}
			return out
		default:
			t.Fatal("visit failed to schedule OCR")
			return observation{}
		}
	}
	load("offer-before")
	pool, err := readAutoClickerPool(t.Context(), p.frame)
	if err != nil || pool != (autoClickerPool{known: true, available: 3, total: 3}) {
		t.Fatalf("pre-Shop free clicker pool = %+v, %v", pool, err)
	}
	wallet := rubyBudgetState("1/1", 2109)
	wallet.Rubies, wallet.AutoClickers = 5679, 3
	wallet.Build, wallet.HighestZone = timelapse.SteamBuild, 2109
	wallet.Ancients, wallet.Outsiders = map[string]string{"32": "1"}, map[string]string{"1": "0.0"}
	preview := &timelapsePreview{Strategy: timelapse.Strategy{State: wallet}, steamReference: "42500289255561", Nogardnit: timelapse.EstimateNogardnit(wallet)}
	row := timelapse.Row{Hours: 8, StartZone: 2109, Zone: 23000, Rubies: 100}
	tl.check = &timelapseCheck{source: p.frame, wallet: wallet, exportedAt: now, deadline: now.Add(30 * time.Second),
		visit: &timelapseOfferVisit{preview: preview, row: row, free: pool.available}}
	load("offer-before")
	accept(timelapseAnalysis)
	submit(inspectTimelapseOffer, image.Rect(891, 651, 1028, 686))
	load("offer-shop")
	covered := p.frame
	modified := compactCrop(covered.image, covered.image.Bounds())
	marker := vision.Rect(modified, image.Rect(351, 389, 371, 404))
	draw.Draw(modified, marker, image.NewUniform(color.RGBA{R: 86, G: 218, B: 38, A: 255}), image.Point{}, draw.Src)
	covered.image = modified
	if _, ok := timelapseOfferPoint(covered, openTimelapseChooser); ok {
		t.Fatal("accepted a Timelapse button with no free-entry marker")
	}
	submit(inspectTimelapseOffer, image.Rect(218, 383, 423, 420))
	// Delay both workers through the layout change to exercise the real
	// capture queues. The chooser must already have its own pending job.
	load("offer-durations")
	// Even a fresh action for the current step must never reach a priced row.
	paid := vision.Rect(screen, image.Rect(675, 225, 840, 252))
	attempt := gameAction{kind: inspectTimelapseOffer, frame: p.frame, offer: readTimelapsePrice, point: paid.Min.Add(paid.Size().Div(2))}
	if acted, err := p.execute(t.Context(), attempt); acted || err != nil || len(clicks) != 2 {
		t.Fatalf("paid duration dispatch: acted=%v, err=%v, clicks=%v", acted, err, clicks)
	}
	if len(p.reads.jobs[timelapseAnalysis]) != 1 || len(p.reads.jobs[quickOfferAnalysis]) != 1 {
		t.Fatal("optional Shop read was lost or delayed the duration request")
	}
	if out := accept(quickOfferAnalysis); out.rubyShop.QuickAscensionReward != "4.250e13" || out.rubyShop.QuickAscensionPrice != 500 {
		t.Fatal("wrong Shop observation", out.rubyShop)
	}
	if q := preview.QuickComparison; q == nil || !q.ReferenceOnly || !q.MatchesDisplay || preview.QuickAscension != nil {
		t.Fatalf("unexpected Steam comparison: %+v", q)
	}
	if out := accept(timelapseAnalysis); out.rubyShop.Rubies != 5679 || out.rubyShop.TimelapsePrices[8] != 100 {
		t.Fatal("wrong wallet or price", out.rubyShop)
	}
	submit(navigateGame, image.Rect(927, 51, 951, 75))
	load("offer-shop-restored")
	submit(navigateGame, image.Rect(1153, 36, 1177, 60))
	load("offer-return")
	if tl.check != nil || !gameScreenVisible(p.frame.context) || len(clicks) != 4 || p.export.requested || p.controls.isPaused() {
		t.Fatal("shop visit did not return to ordinary play", clicks)
	}
}

func TestCompactShopRequiresFreeEntry(t *testing.T) {
	screen := image.NewRGBA(image.Rect(0, 0, 640, 360))
	drawIcon := func(name string, r image.Rectangle) {
		t.Helper()
		icon, err := vision.Template("ui/" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		xdraw.CatmullRom.Scale(screen, r, icon, icon.Bounds(), draw.Src, nil)
	}
	// The close control and marker are one physical pixel smaller than the
	// reference bounds on some compact renderings.
	drawIcon("menu-close", image.Rect(575, 17, 589, 30))
	drawIcon("timelapse-chooser-entry", image.Rect(109, 191, 211, 210))
	screen.SetRGBA(331, 77, color.RGBA{235, 105, 129, 255})
	screen.SetRGBA(430, 197, color.RGBA{114, 212, 72, 255})
	screen.SetRGBA(115, 204, color.RGBA{114, 212, 72, 255})
	green := image.NewUniform(color.RGBA{114, 212, 72, 255})
	marker := image.Rect(175, 194, 185, 202)
	draw.Draw(screen, marker, green, image.Point{}, draw.Src)
	drawIcon("timelapse-free-marker", image.Rect(175, 194, 184, 202))
	ui, ok := rubyShopControls(screen)
	if !ok || ui.Dialog != "shop" {
		t.Fatalf("missed compact Shop: %+v", ui)
	}
	f := gameFrame{image: screen, context: gameContext{known: true, overlayClose: ui.Close}}
	if point, ok := timelapseOfferPoint(f, openTimelapseChooser); !ok || point != image.Pt(160, 200) {
		t.Fatalf("free chooser entry at %v, recognized=%t", point, ok)
	}
	for name, rect := range map[string]image.Rectangle{
		"missing marker":  marker.Inset(-1),
		"missing caption": image.Rect(119, 192, 172, 210),
		"missing close":   image.Rect(575, 17, 589, 31),
	} {
		covered := compactCrop(screen, screen.Bounds())
		draw.Draw(covered, rect, green, image.Point{}, draw.Src)
		f.image = covered
		if point, ok := timelapseOfferPoint(f, openTimelapseChooser); ok {
			t.Errorf("%s allowed entry at %v", name, point)
		}
	}
}

func TestCompactTimelapseOffer(t *testing.T) {
	dir := os.Getenv("CH_OFFER_SCREEN_DIR")
	if dir == "" {
		t.Skip("set CH_OFFER_SCREEN_DIR to replay local Timelapse shop captures")
	}
	requireOCR(t)
	for _, name := range []string{"offer-shop", "offer-durations"} {
		raw := loadTestImage(t, filepath.Join(dir, name+".png"))
		roi, err := findViewport(raw, raw.Bounds())
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range []int{640, 960} {
			frame := image.NewRGBA(image.Rect(0, 0, w, w*9/16))
			xdraw.CatmullRom.Scale(frame, frame.Bounds(), raw, roi, draw.Src, nil)
			ctx := viewportContext(frame)
			ui, err := readRubyShop(t.Context(), frame)
			if err != nil || ui.Rubies != 5679 || ui.Close != ctx.overlayClose || gameScreenVisible(ctx) {
				t.Fatalf("%s width=%d: %+v, %v", name, w, ui, err)
			}
			_, entry := timelapseOfferPoint(gameFrame{context: ctx, image: frame}, openTimelapseChooser)
			if name == "offer-shop" {
				if !entry || ui.Dialog != "shop" || ui.QuickAscensionPrice != 500 || ui.QuickAscensionReward != "4.250e13" {
					t.Fatalf("width=%d: free entry=%t, Shop=%+v", w, entry, ui)
				}
			} else if entry || ui.Dialog != "timelapse" || !maps.Equal(ui.TimelapsePrices, map[int]int{8: 100, 24: 200, 48: 300, 168: 500}) {
				t.Fatalf("width=%d: free entry=%t, chooser=%+v", w, entry, ui)
			}
			draw.Draw(frame, vision.Rect(frame, image.Rect(658, 141, 790, 181)), image.Black, image.Point{}, draw.Src)
			if ui, err := readRubyShop(t.Context(), frame); err == nil || ui.Dialog != "" {
				t.Fatalf("%s width=%d: accepted hidden wallet", name, w)
			}
		}
	}
}

func TestTimelapseOfferRefusesStaleAndPaidTargets(t *testing.T) {
	now := time.Now()
	hud := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	button, err := vision.Template("ui/ruby-shop-entry.png")
	if err != nil {
		t.Fatal(err)
	}
	draw.Draw(hud, image.Rect(891, 651, 1028, 686), button, button.Bounds().Min, draw.Src)
	base := gameFrame{id: 10, at: now, image: hud, context: gameContext{known: true, heroes: true, window: "game", bounds: hud.Bounds()}}
	point, ok := timelapseOfferPoint(base, openRubyShop)
	if !ok {
		t.Fatal("test Shop entry unavailable")
	}
	for _, name := range []string{"changed HUD", "wrong target", "expired", "F8", "movement", "missing entry"} {
		t.Run(name, func(t *testing.T) {
			c := &timelapseCheck{source: base, deadline: now.Add(time.Minute),
				visit: &timelapseOfferVisit{preview: &timelapsePreview{}, step: openRubyShop, zoneFrame: base}}
			opt := &timelapseRun{check: c}
			p := newGamePipeline(&pauseControl{}, heroInput{click: func(point image.Point) error { t.Fatalf("clicked %v", point); return nil }}, pipelineReaders{}, pipelineOptions{timelapse: opt})
			p.frame = base
			a := gameAction{kind: inspectTimelapseOffer, frame: base, point: point, offer: openRubyShop}
			switch name {
			case "changed HUD":
				p.frame.context.window = "!outside-game"
			case "wrong target":
				a.point = image.Pt(760, 240)
			case "expired":
				c.deadline = now.Add(-time.Second)
			case "F8":
				p.reset(1)
			case "movement":
				changed := image.NewRGBA(hud.Bounds())
				draw.Draw(changed, changed.Bounds(), hud, image.Point{}, draw.Src)
				draw.Draw(changed, image.Rect(925, 95, 948, 105), image.White, image.Point{}, draw.Src)
				p.frame.image = changed
			case "missing entry":
				p.frame.image = image.NewRGBA(hud.Bounds())
			}
			if p.timelapseOfferActionCurrent(a, now) {
				t.Fatal("accepted invalid shop action")
			}
			if acted, err := p.execute(t.Context(), a); acted || err != nil {
				t.Fatalf("stale dispatch %t %v", acted, err)
			}
		})
	}
}

func TestTimelapseOfferExportIsIsolated(t *testing.T) {
	now := time.Now()
	f := testPipelineFrame()
	f.at = now
	f.context.heroes, f.context.window = true, "game"
	opt := &timelapseRun{nextOfferExport: now, nextOfferZone: 41}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{timelapse: opt, export: &saveExportOptions{}})
	p.export.requested = false
	p.frame, p.layout, p.generation = f, f.layout, f.generation
	p.reads.latest[progressionAnalysis] = observation{frame: f, progression: progressionState{Zone: 41}}
	if !p.planTimelapseOfferExport(now) || p.export.purpose != exportOffer || !p.export.requested || p.export.reason == "" {
		t.Fatal("fresh proposal did not request a scoped export")
	}
	p.exportFailed(errors.New("simulated failure"))
	if p.export.requested || p.controls.isPaused() || p.planTimelapseOfferExport(now) {
		t.Fatal("failed optional export blocked or retried immediately")
	}
	save := ancientcalc.DecodeSave(t.Context(), steamOfferSave(t, 700))
	wallet, err := save.ReadRubyState(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	p.export = saveExporter{purpose: exportOffer, active: true, step: exportReadFile, window: "game", jobFrame: f.id, requested: true}
	if err := p.accept(t.Context(), observation{kind: exportAnalysis, frame: f, export: exportResult{at: now, forecast: &timelapseSource{
		wallet: wallet, save: save,
	}}}, now); err != nil {
		t.Fatal(err)
	}
	if opt.check == nil || len(p.reads.jobs[timelapseAnalysis]) != 1 || p.ancient.plan != nil || p.export.requested || p.startup != noStartup || p.save.ascension != nil || p.save.relics != nil {
		t.Fatal("offer-only export leaked into normal gameplay")
	}
}

func TestQuickOfferReadIsOptionalDuringChooserTransition(t *testing.T) {
	for _, tc := range []string{"delayed", "unreadable", "changed window", "changed balance", "old frame", "closed", "F8"} {
		t.Run(tc, func(t *testing.T) {
			base := testPipelineFrame()
			wallet := rubyBudgetState("1/1", 40)
			wallet.Build = timelapse.SteamBuild
			preview := &timelapsePreview{Strategy: timelapse.Strategy{State: wallet}, steamReference: "1000"}
			v := &timelapseOfferVisit{preview: preview, row: timelapse.Row{Hours: 8}, step: openTimelapseChooser}
			tl := &timelapseRun{
				check: &timelapseCheck{source: base, wallet: wallet, deadline: base.at.Add(time.Minute), visit: v}}
			p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{timelapse: tl})
			p.frame = base
			p.timelapseOfferSent(gameAction{frame: base, offer: openTimelapseChooser})
			if len(p.reads.jobs[quickOfferAnalysis]) != 1 || v.step != readTimelapsePrice || v.after != base.id {
				t.Fatal("opening the chooser did not schedule an independent Shop read")
			}
			job := <-p.reads.jobs[quickOfferAnalysis]
			if job.frame.image != base.image {
				t.Fatal("expected reuse of the verified Shop frame")
			}
			p.frame.id++
			p.frame.layout++
			p.frame.context.overlayClose = image.Pt(31, 41)
			p.layout = p.frame.layout
			v.job = p.frame.id
			out := observation{kind: quickOfferAnalysis, frame: job.frame, rubyShop: rubyShopObservation{
				Dialog: "shop", Rubies: 1000, QuickAscensionPrice: 500, QuickAscensionReward: "1000",
			}}
			switch tc {
			case "unreadable":
				out.err = errors.New("unreadable offer")
			case "changed window":
				out.frame.context.window = "outside"
			case "changed balance":
				out.rubyShop.Rubies--
			case "old frame":
				out.frame.id--
			case "closed":
				p.acceptTimelapseOffer(observation{frame: p.frame, rubyShop: rubyShopObservation{Dialog: "timelapse", Rubies: 1000, TimelapsePrices: map[int]int{8: 100}}}, base.at)
			case "F8":
				p.reset(p.generation + 1)
			}
			if err := p.accept(t.Context(), out, base.at); err != nil {
				t.Fatal(err)
			}
			if (preview.QuickComparison != nil) != (tc == "delayed") || len(p.queue) > 0 || p.export.requested {
				t.Fatal("stale comparison or unexpected input")
			}
			if tc == "F8" || tc == "closed" {
				if tl.check != nil {
					t.Fatal("stale observation left a visit active")
				}
				return
			}
			if tl.check == nil || v.job != p.frame.id || v.step != readTimelapsePrice {
				t.Fatal("optional Shop read interrupted the duration check")
			}
			p.acceptTimelapseOffer(observation{frame: p.frame, rubyShop: rubyShopObservation{Dialog: "timelapse", Rubies: 1000, TimelapsePrices: map[int]int{8: 100}}}, base.at)
			if tl.check != nil || len(p.queue) != 0 || p.controls.isPaused() {
				t.Fatal("duration check did not exit cleanly")
			}
		})
	}
}
