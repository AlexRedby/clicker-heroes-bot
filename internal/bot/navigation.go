package bot

import (
	"fmt"
	"image"
	"time"

	"clicker-heroes-bot/internal/pixels"
	"clicker-heroes-bot/internal/transcension"
	"clicker-heroes-bot/internal/vision"
)

type navigationStep uint8

const (
	navigationFocus navigationStep = iota
	navigationSettings
	navigationQuantity
	navigationAscension
	navigationJunk
	navigationQuest
	navigationRecovery
	navigationGildChest
	navigationGildReward
	navigationGildRoster
	navigationHeroes
	navigationTranscension
	navigationSummon
	navigationOverlay
)

func (s navigationStep) String() string {
	return [...]string{"restore game focus", "close Settings", "cancel Ancient quantity", "cancel Ascension", "cancel junk salvage", "close quest selection", "cancel Mercenary recovery", "open earned gild chest", "close gild reward", "close gild roster", "return to Heroes", "cancel Transcension", "close Ancient offers", "close game overlay"}[s]
}

type gameNavigation struct {
	window, message string
	nextAction      time.Time
}

func (n *gameNavigation) report(message string) {
	if message != n.message {
		fmt.Println("navigation:", message)
		n.message = message
	}
}

func (a gameAction) restoresFocus() bool {
	return a.kind == handleExport && a.export.step == exportRestoreGame || a.kind == navigateGame && a.navigation == navigationFocus
}

// A dimmed X behind another modal can still match the template.
func activeClosePoint(screen image.Image, x, y int) (image.Point, bool) {
	region := image.Rect(x-14, y-14, x+14, y+14)
	bounds := vision.Rect(screen, region)
	center := bounds.Min.Add(bounds.Size().Div(2))
	r, g, b := pixels.RGBAt(screen, center.X, center.Y)
	if r < 210 || g > 160 || b > 145 {
		return image.Point{}, false
	}
	found, err := vision.MatchControl(screen, region, "ui/menu-close.png")
	if err == nil && !found && bounds.Dy() <= 14 {
		// The compact X can be one pixel shorter than the scaled artwork.
		found, err = vision.MatchTrimmedControl(screen, region, "ui/menu-close.png", image.Pt(0, 1))
	}
	return center, err == nil && found
}

func overlayClosePoint(screen image.Image) (image.Point, bool) {
	if screen == nil || screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return image.Point{}, false
	}
	// The Clickmas reward count changes the position of "Opened!".
	if point, active := activeClosePoint(screen, 994, 128); active {
		_, opened, err := vision.FindControl(screen, image.Rect(660, 169, 865, 216), image.Pt(100, 30), "clickmas/opened.png")
		if err == nil && opened {
			return point, true
		}
	}

	// Rewind can cover Welcome Back. Check the sky and purple artwork of
	// the foreground card before using its X, never the annual recap link.
	if point, active := activeClosePoint(screen, 889, 73); active {
		sky := func(r, g, b int) bool { return b > 225 && b-g > 25 && g-r > 45 && g > 165 }
		purple := func(r, g, b int) bool { return r > 180 && b > 180 && g < 140 }
		if overlayColor(screen, image.Rect(455, 184, 545, 195), 60, sky) &&
			overlayColor(screen, image.Rect(605, 280, 640, 304), 60, purple) {
			return point, true
		}
	}

	// Welcome Back has a two-line purple heading above a scrollable notes panel.
	// The gold amount and the release notes change between sessions.
	closePoint, ok := activeClosePoint(screen, 1011, 96)
	if !ok {
		return image.Point{}, false
	}
	heading := func(r, g, b int) bool { return b > 210 && r < 160 && g < 120 }
	if !overlayColor(screen, image.Rect(445, 164, 835, 180), 10, heading) ||
		!overlayColor(screen, image.Rect(500, 185, 780, 201), 10, heading) {
		return image.Point{}, false
	}
	return closePoint, true
}

func overlayColor(screen image.Image, region image.Rectangle, minPercent int, matches func(r, g, b int) bool) bool {
	r := vision.Rect(screen, region)
	matched, sampled := 0, 0
	for y := r.Min.Y; y < r.Max.Y; y += 2 {
		for x := r.Min.X; x < r.Max.X; x += 2 {
			sampled++
			if matches(pixels.RGBAt(screen, x, y)) {
				matched++
			}
		}
	}
	return sampled > 0 && matched*100 >= sampled*minPercent
}

// Recovery uses only verified free close/cancel controls, never confirmation.
func navigationControl(f gameFrame, step navigationStep) (image.Point, bool, error) {
	c := f.context
	var region image.Rectangle
	switch step {
	case navigationOverlay:
		if c.rubyShop {
			shop, ok := rubyShopControls(f.image)
			return shop.Close, ok && shop.Close == c.overlayClose, nil
		}
		if c.overlayOpen() {
			point, ok := overlayClosePoint(f.image)
			return point, ok && point == c.overlayClose, nil
		}
	case navigationSettings:
		if c.saveMenu {
			return saveControl(f.image, 1)
		}
	case navigationTranscension:
		if c.transcension {
			return transcensionControl(f.image, transcensionNo)
		}
	case navigationSummon:
		if c.ancientSummon {
			region = image.Rect(1024, 28, 1074, 78)
			found, err := vision.MatchControl(f.image, region, "ancient-summon/close.png")
			rect := vision.Rect(f.image, region)
			return rect.Min.Add(rect.Size().Div(2)), found, err
		}
	case navigationQuantity:
		if c.ancientDialog {
			region = image.Rect(863, 225, 887, 249)
		}
	case navigationAscension:
		if c.ascension {
			return ascensionActionPoint(f.image, cancelAscension)
		}
	case navigationJunk:
		if c.relicJunk {
			return relicJunkControl(f.image, false)
		}
	case navigationQuest:
		if c.questDialog {
			return mercenaryPoint(c.bounds, 811, 53), true, nil
		}
	case navigationRecovery:
		if c.mercenaryDialog {
			prompt := mercenaryRecoveryControls(f.image)
			return prompt.no, prompt.method.canDecline(), nil
		}
	case navigationGildChest:
		if c.modal == gildChestModal {
			return gildActionPoint(f)
		}
	case navigationGildReward:
		if c.modal == gildRewardModal {
			region = image.Rect(982, 116, 1006, 140)
		}
	case navigationGildRoster:
		if c.modal == gildRosterModal {
			region = gildRosterCloseRegion
		}
	case navigationHeroes:
		if gameScreenVisible(c) && !c.heroes {
			return ancientTabPoint(f.image, true), true, nil
		}
	}
	if region.Empty() {
		return image.Point{}, false, nil
	}
	found, err := vision.MatchControl(f.image, region, "gilds/close.png")
	r := vision.Rect(f.image, region)
	return r.Min.Add(r.Size().Div(2)), found, err
}

func (p *gamePipeline) navigationStable(a gameAction) bool {
	if a.frame.generation != p.generation || a.frame.layout != p.layout || a.frame.context != p.frame.context {
		return false
	}
	if a.navigation == navigationFocus {
		return p.frame.context.window == "!outside-game" && p.navigation.window != "" && p.input.focus != nil
	}
	point, found, err := navigationControl(p.frame, a.navigation)
	return err == nil && found && point == a.point
}

func (p *gamePipeline) planNavigation(now time.Time) (recovering bool) {
	defer func() {
		if !recovering {
			delete(p.queue, navigateGame)
		}
	}()
	c := p.frame.context
	n := &p.navigation
	if p.frame.id == 0 {
		return true
	}
	if !c.heroes {
		p.startupDeadline = time.Time{}
	}
	if p.gild.active && c.known && c.modal == noGiftModal && (!p.gild.deadline.IsZero() && now.After(p.gild.deadline) || p.gild.attempts >= 3) {
		p.gild = gildCollector{nextCheck: now.Add(time.Minute)}
	}
	step := navigationHeroes
	needed := true
	switch {
	case !c.known:
		if p.export.ownsFocusHandoff() {
			return false
		}
		if c.window != "!outside-game" || n.window == "" || p.input.focus == nil {
			if n.message == "" {
				n.report("screen not recognized; waiting for a recognizable game frame")
			}
			return true
		}
		step = navigationFocus
	case c.overlayOpen():
		step = navigationOverlay
	case c.transcension:
		if p.prestige.stage() == transcension.AwaitConfirmation {
			return false
		}
		step = navigationTranscension
	case c.saveMenu:
		if p.exportDue() {
			return false
		}
		step = navigationSettings
	case c.ancientSummon:
		step = navigationSummon
	case c.ancientDialog:
		if p.ancient.active && !p.ancient.blocked && (p.ancient.deadline.IsZero() || now.Before(p.ancient.deadline)) {
			return false
		}
		if p.ancient.active {
			p.ancient.fail("quantity dialog transition timed out; cancelling without purchase acknowledgement")
		}
		step = navigationQuantity
	case c.ascension || c.relicJunk:
		if c.relics && p.relic.active && !p.relic.failed {
			if !p.relic.failed && now.Before(p.relic.deadline) && (p.relic.step == relicOpenSalvage || p.relic.step == relicConfirmSalvage || p.relic.step == relicWaitSalvage) {
				return false
			}
			p.relicFailed("junk salvage transition interrupted; cancelling", now)
		}
		if p.ascension.active && (p.ascension.deadline.IsZero() || now.Before(p.ascension.deadline)) {
			return false
		}
		if p.ascension.active {
			p.ascension.resetAttempt()
			p.ascension.nextCheck = now.Add(time.Minute)
		}
		step = navigationAscension
		if c.relicJunk {
			step = navigationJunk
		}
	case c.questDialog || c.mercenaryDialog:
		if p.options.mercenaries && p.mercenary.active {
			return false
		}
		step = navigationQuest
		if c.mercenaryDialog {
			step = navigationRecovery
		}
	case c.modal != noGiftModal:
		if p.gildMoving && p.gildMove.active && c.modal == gildRosterModal {
			return false
		}
		// During setup or a pending export, dispatch will not authorize
		// collector input. Use the existing recovery controls instead.
		owned := p.gild.active || c.modal == gildChestModal || c.modal == gildRewardModal
		if p.options.gilds && p.startup == noStartup && !p.exportDue() && owned &&
			(p.gild.deadline.IsZero() || now.Before(p.gild.deadline)) && p.gild.attempts < 3 {
			return false
		}
		p.gild = gildCollector{nextCheck: now.Add(time.Minute)}
		step = navigationGildRoster
		if c.modal == gildRewardModal {
			step = navigationGildReward
		} else if c.modal == gildChestModal {
			step = navigationGildChest
		}
	case c.heroes:
		needed = false
	case c.outsiders && p.reads.pending[outsiderAnalysis] != 0:
		needed = false
	default:
		needed = p.needsHeroesTab()
	}
	if !needed {
		n.message = ""
		return false
	}
	// One shared paced retry, acknowledged by the next recognized screen.
	clear(p.queue)
	if now.Before(n.nextAction) {
		return true
	}
	a := gameAction{kind: navigateGame, frame: p.frame, navigation: step}
	if step != navigationFocus {
		point, found, err := navigationControl(p.frame, step)
		if err != nil || !found {
			n.report(fmt.Sprintf("%s control not recognized; observing", step))
			return true
		}
		a.point = point
	}
	p.enqueue(a, now)
	return true
}

// Only called for a recognized tab after modal and focus recovery.
func (p *gamePipeline) needsHeroesTab() bool {
	c := p.frame.context
	if p.export.active {
		return false
	}
	if p.exportDue() {
		// An optional refresh is abandoned if the player changes tabs.
		// Other requests can resume after F8 on an unsupported tab.
		if p.export.purpose == exportAllocationRefresh && p.export.before == nil {
			return false
		}
		return !c.exportTab()
	}
	if p.ancient.active || p.relic.active || p.mercenary.active || p.ascension.active {
		return false
	}
	if c.ancients && p.ancient.plan != nil && !p.ancient.finished && !p.ancient.blocked && !p.firstAscensionRequired() {
		return false
	}
	return p.options.heroes || p.options.progression || p.startupCheck || p.startup != noStartup || p.ancient.blocked && c.ancients
}
