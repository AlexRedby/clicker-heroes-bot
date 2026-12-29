package bot

import (
	"context"
	"fmt"
	"image"
	"strings"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/timelapse"
	"clicker-heroes-bot/internal/vision"
)

type offerStep uint8

const (
	verifyOfferZone offerStep = iota
	openRubyShop
	openTimelapseChooser
	readTimelapsePrice
)

type timelapseOfferVisit struct {
	preview    *timelapsePreview
	row        timelapse.Row
	step       offerStep
	after, job uint64
	free       int
	zoneFrame  gameFrame
}

// Neither entry point takes payment. The Timelapse entry must visibly show the
// asterisk, which distinguishes it from the priced duration buttons.
func timelapseOfferPoint(f gameFrame, step offerStep) (image.Point, bool) {
	if f.image == nil {
		return image.Point{}, false
	}
	var region image.Rectangle
	var name string
	switch step {
	case openRubyShop:
		if !bootstrapHeroes(f.context) || !gameScreenVisible(f.context) {
			return image.Point{}, false
		}
		region, name = image.Rect(891, 651, 1028, 686), "ui/ruby-shop-entry.png"
	case openTimelapseChooser:
		ui, ok := rubyShopControls(f.image)
		if !ok || ui.Dialog != "shop" || f.context.overlayClose != ui.Close {
			return image.Point{}, false
		}
		star := image.Rect(351, 389, 371, 404)
		marker, err := vision.MatchControl(f.image, star, "ui/timelapse-free-marker.png")
		if err == nil && !marker && f.image.Bounds().Dx() <= 1280 {
			marker, err = vision.MatchTrimmedControl(f.image, star, "ui/timelapse-free-marker.png", image.Pt(1, 0))
		}
		if err != nil || !marker {
			return image.Point{}, false
		}
		region, name = image.Rect(218, 383, 423, 420), "ui/timelapse-chooser-entry.png"
	default:
		return image.Point{}, false
	}
	found, err := vision.MatchControl(f.image, region, name)
	if err == nil && !found && step == openTimelapseChooser && f.image.Bounds().Dx() < 960 {
		// The free marker must match at full detail before smoothing the caption.
		found, err = vision.MatchSmoothedControl(f.image, region, name)
	}
	rect := vision.Rect(f.image, region)
	return rect.Min.Add(rect.Size().Div(2)), err == nil && found
}

func (p *gamePipeline) offerLaneFree() bool {
	return !p.startupCheck && p.startup == noStartup && !p.export.requested && !p.export.active &&
		!p.prestige.exclusive() && !p.prestige.holdAncients() && !p.ascension.active && !p.firstAscensionRequired() && !p.ancient.active &&
		!p.relic.active && !p.mercenary.active && p.mercenary.pending == nil && !p.gild.active && !p.gildMoving &&
		p.hero.pending == nil && p.clickers.pending == nil && p.progression.pending == nil && p.skill.pending == nil
}

func (p *gamePipeline) planTimelapseOffer(now time.Time) bool {
	t := p.options.timelapse
	if t == nil || t.check == nil || t.check.visit == nil || t.check.waitingForPool {
		return false
	}
	c, f := t.check, p.frame
	v := c.visit
	if v.step == openRubyShop && !sameOfferZone(v.zoneFrame.image, f.image) {
		p.finishTimelapseOffer(rubyShopObservation{}, "zone label changed before opening Shop")
		return false
	}
	if !p.offerLaneFree() || !p.frame.context.known {
		p.finishTimelapseOffer(rubyShopObservation{}, "gameplay transaction took priority")
		return false
	}
	// Once we own the visit, wait for the next observed screen before
	// allowing another action, including between an entry click and its modal.
	clear(p.queue)
	if f.id <= v.after {
		return true
	}
	if v.step == openRubyShop || v.step == openTimelapseChooser {
		if point, ok := timelapseOfferPoint(f, v.step); ok {
			p.enqueue(gameAction{kind: inspectTimelapseOffer, frame: f, point: point, offer: v.step}, now)
		}
	}
	return true
}

func (p *gamePipeline) scheduleTimelapseOfferRead() {
	t := p.options.timelapse
	if t == nil || t.check == nil || t.check.visit == nil || p.reads.jobs[timelapseAnalysis] == nil {
		return
	}
	v := t.check.visit
	f := p.frame
	if v.job != 0 || f.id <= v.after {
		return
	}
	job := analysisJob{frame: f}
	switch v.step {
	case verifyOfferZone:
		if !bootstrapHeroes(f.context) || !gameScreenVisible(f.context) {
			return
		}
	case readTimelapsePrice:
		ui, ok := rubyShopControls(f.image)
		if !ok || ui.Dialog != "timelapse" || ui.Close != f.context.overlayClose {
			return
		}
		state := v.preview.State
		job.chooser = &timelapseChooserRead{hours: v.row.Hours, rubies: state.Rubies, owned: state.AutoClickers, deadline: t.check.deadline}
		if v.preview.Nogardnit != nil && (state.Build != timelapse.SteamBuild || state.RunHighestFinished != nil) {
			job.chooser.save = t.check.save
		}
	default:
		return
	}
	v.job = f.id
	replaceJob(p.reads.jobs[timelapseAnalysis], job)
}

// The chooser worker sees only this visit's immutable inputs. It cannot
// update the plan or extend the visit to finish an optional estimate.
type timelapseChooserRead struct {
	hours    int
	save     *ancientcalc.DecodedSave
	rubies   uint64
	owned    int64
	deadline time.Time
}

func readTimelapseOffer(ctx context.Context, job analysisJob, out *observation) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	q := job.chooser
	if q == nil {
		out.offerZone, out.err = readProgressionZone(ctx, job.frame.image)
		return
	}
	out.rubyShop, out.err = readRubyShop(ctx, job.frame.image)
	ui := &out.rubyShop
	if out.err != nil || ui.Dialog != "timelapse" || q.owned == 0 || uint64(ui.Rubies) != q.rubies {
		return
	}
	// Keep the price even when the dimmed counter or the model is unavailable.
	limit := time.Now().Add(time.Second)
	if end := q.deadline.Add(-250 * time.Millisecond); end.Before(limit) {
		limit = end
	}
	optional, stop := context.WithDeadline(ctx, limit)
	defer stop()
	ui.Clickers = observedTimelapsePool(optional, job.frame.image)
	if ui.Clickers != nil && int64(ui.Clickers.Owned) == q.owned && q.save != nil {
		out.nogardnit = timelapse.PreviewDecodedNogardnit(optional, q.save, *ui.Clickers, map[int]int{q.hours: ui.TimelapsePrices[q.hours]})
	}
}

// A successful read may cross the Shop-to-chooser layout change. Keep it
// bound to the exact frame that submitted the free entry during this visit.
func (p *gamePipeline) acceptQuickOffer(out observation, now time.Time) {
	t := p.options.timelapse
	if t == nil || t.check == nil || t.check.visit == nil || out.err != nil || out.rubyShop.Dialog != "shop" {
		return
	}
	c, v, f := t.check, t.check.visit, out.frame
	if v.step != readTimelapsePrice || f.id != v.after || f.generation != p.generation || !now.Before(c.deadline) ||
		f.context.window != c.source.context.window || f.context.bounds != c.source.context.bounds ||
		f.context.geometry != c.source.context.geometry {
		return
	}
	v.preview.observeShop(out.rubyShop)
	fmt.Println(v.preview.quickOfferReport())
}

func (p *gamePipeline) acceptTimelapseOffer(out observation, now time.Time) {
	p.expireTimelapseCheck(now)
	t := p.options.timelapse
	if t == nil || t.check == nil || t.check.visit == nil {
		return
	}
	c := t.check
	v := c.visit
	if v.job == 0 || v.job != out.frame.id {
		return
	}
	if out.frame.layout != p.layout || out.frame.context != p.frame.context {
		p.finishTimelapseOffer(rubyShopObservation{}, "shop screen changed while reading")
		return
	}
	v.job = 0
	if out.err != nil {
		p.finishTimelapseOffer(rubyShopObservation{}, out.err.Error())
		return
	}
	if v.step == readTimelapsePrice {
		if out.rubyShop.Dialog != "timelapse" {
			p.finishTimelapseOffer(rubyShopObservation{}, "duration chooser changed")
		} else {
			p.finishTimelapseOffer(v.chooserObservation(out, p.frame), "")
		}
		return
	}
	if v.step != verifyOfferZone || int64(out.offerZone) != c.wallet.Zone {
		p.finishTimelapseOffer(rubyShopObservation{}, "current zone differs from the export")
		return
	}
	v.zoneFrame = out.frame
	v.step = openRubyShop
}

func (p *gamePipeline) timelapseOfferActionCurrent(a gameAction, now time.Time) bool {
	t := p.options.timelapse
	if t == nil || t.check == nil || t.check.visit == nil || !p.offerLaneFree() || p.treeActive ||
		a.frame.id != p.frame.id || a.frame.generation != p.generation || a.frame.layout != p.layout ||
		a.frame.context != p.frame.context || a.frame.at.After(now) || now.Sub(a.frame.at) > 3*time.Second || !now.Before(t.check.deadline) {
		return false
	}
	v := t.check.visit
	if a.offer != v.step || a.frame.id <= v.after {
		return false
	}
	if a.offer == openRubyShop && !sameOfferZone(v.zoneFrame.image, p.frame.image) {
		return false
	}
	point, ok := timelapseOfferPoint(p.frame, a.offer)
	return ok && a.point == point
}

// A newer HUD frame can arrive while OCR runs. Compare the same zone label
// before using its reading to open the store.
func sameOfferZone(before, after image.Image) bool {
	return before != nil && sameGameText(before, after, progressionZoneRegion(before), zoneWhiteThreshold)
}

// A late frame can invalidate the wallet or pool independently of the price.
// Only a contradictory count invalidates the separate pre-Shop Hybrid check.
func (v *timelapseOfferVisit) chooserObservation(out observation, current gameFrame) rubyShopObservation {
	ui := out.rubyShop
	before, after := out.frame.image, current.image
	newer := current.id != out.frame.id
	if newer && (before == nil || !sameGameText(before, after, vision.Rect(before, chooserWalletRegion), -230)) {
		ui.Rubies = -1
	}
	if ui.Rubies < 0 || uint64(ui.Rubies) != v.preview.State.Rubies {
		ui.Clickers = nil
		return ui
	}
	pool := ui.Clickers
	if pool == nil {
		return ui
	}
	if int64(pool.Owned) != v.preview.State.AutoClickers || newer && !sameGameText(before, after, autoClickerCountRegion(before), dimmedPoolThreshold) {
		v.free, ui.Clickers = -1, nil
		return ui
	}
	if pool.Free != v.free {
		v.free = -1
	}
	v.preview.NogardnitPreview = out.nogardnit
	return ui
}

func (p *gamePipeline) timelapseOfferSent(a gameAction) {
	if t := p.options.timelapse; t != nil && t.check != nil && t.check.visit != nil {
		v := t.check.visit
		v.after = a.frame.id
		switch a.offer {
		case openRubyShop:
			v.step = openTimelapseChooser
		case openTimelapseChooser:
			v.step = readTimelapsePrice
			// Reuse the exact Shop frame whose free asterisk was rechecked
			// at dispatch. Never wait for this read before opening the chooser.
			if p.reads.jobs[quickOfferAnalysis] != nil && (v.preview.QuickAscension != nil || v.preview.steamReference != "") {
				replaceJob(p.reads.jobs[quickOfferAnalysis], analysisJob{frame: a.frame})
			}
		}
	}
}

func (p *gamePipeline) finishTimelapseOffer(ui rubyShopObservation, reason string) {
	t := p.options.timelapse
	if t == nil || t.check == nil || t.check.visit == nil {
		return
	}
	c := t.check
	v := c.visit
	status := ""
	v.preview.HybridPreparation = nil
	if price := ui.TimelapsePrices[v.row.Hours]; reason == "" && ui.Dialog == "timelapse" && price > 0 && ui.Rubies >= 0 && uint64(ui.Rubies) == c.wallet.Rubies {
		status = c.budgetStatus(uint64(price))
		var pool *timelapse.ClickerPool
		if v.free >= 0 {
			pool = &timelapse.ClickerPool{Free: v.free, Owned: int(c.wallet.AutoClickers)}
		}
		v.preview.planPreparation(ui, pool, c.budgetError(uint64(price)))
		if next := v.preview.HybridPreparation; next != nil {
			next.ZoneVerified = true
			if next.RefreshAfter && next.Reserve != "" && p.options.export != nil && strings.HasSuffix(strings.TrimSpace(p.options.export.reserve), "%") {
				t.hybridFloor = &hybridFloor{profile: c.wallet.ProfileID, ascension: c.wallet.AscensionID, build: c.wallet.Build, rubies: c.wallet.Rubies, amount: next.Reserve}
			}
		}
	}
	if reason != "" {
		fmt.Println("Timelapse offer check ended:", reason)
	}
	fmt.Println(timelapseOfferReport(v.preview, v.row, ui, status))
	p.cancelTimelapseCheck()
	// The shared overlay recovery closes any recognized shop or chooser.
}

// Startup exports often precede hero setup and the measured Active pace.
// Refresh later during ordinary progression, at most once per cooldown.
func (p *gamePipeline) planTimelapseOfferExport(now time.Time) bool {
	t := p.options.timelapse
	f := p.frame
	if t == nil || t.check != nil || p.options.export == nil || t.nextOfferExport.IsZero() || now.Before(t.nextOfferExport) ||
		!p.offerLaneFree() || !bootstrapHeroes(f.context) || !gameScreenVisible(f.context) ||
		f.context.window == "" || p.fishTarget != nil || p.baubleTarget != nil {
		return false
	}
	last := p.reads.latest[progressionAnalysis]
	if last.progression.Zone < 1 || last.frame.context != f.context || last.frame.layout != f.layout ||
		last.frame.at.After(now) || now.Sub(last.frame.at) > 10*time.Second ||
		t.nextOfferZone == 0 || int64(last.progression.Zone) < t.nextOfferZone {
		return false
	}
	t.nextOfferExport = now.Add(5 * time.Minute)
	p.export.request(exportOffer, "live Timelapse offer forecast")
	return p.planExport(now)
}

func (p *gamePipeline) waitingForTimelapseOffer() bool {
	t := p.options.timelapse
	return t != nil && t.check != nil && t.check.visit != nil && !t.check.waitingForPool
}
