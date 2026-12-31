package bot

import (
	"context"
	"fmt"
	"image"
	"strconv"
	"strings"
	"time"

	"clicker-heroes-bot/internal/textmask"
	"clicker-heroes-bot/internal/vision"
)

type autoClickerPool struct {
	known            bool
	available, total int
}

type autoClickerTarget uint8

const (
	autoClickerMonster autoClickerTarget = iota
	autoClickerUpgrades
)

type autoClickerCommand struct {
	frame  gameFrame
	pool   autoClickerPool
	target autoClickerTarget
	point  image.Point
}

// The fixture establishes this owned pool skin. Unknown skins remain unreadable.
func readAutoClickerPool(ctx context.Context, frame gameFrame) (autoClickerPool, error) {
	if frame.image == nil || !bootstrapHeroes(frame.context) {
		return autoClickerPool{}, nil
	}
	return readPoolCount(ctx, frame.image, activePoolThreshold)
}

const (
	// The digits stay white against snow in the undimmed HUD.
	activePoolThreshold = 200
	dimmedPoolThreshold = 110
)

// A duration chooser dims the HUD. A missing count does not invalidate its prices.
func readTimelapsePool(ctx context.Context, screen image.Image) autoClickerPool {
	if screen == nil || ctx.Err() != nil {
		return autoClickerPool{}
	}
	pool, err := readPoolCount(ctx, screen, dimmedPoolThreshold)
	if err != nil || ctx.Err() != nil {
		return autoClickerPool{}
	}
	return pool
}

var poolIconRegion = image.Rect(1197, 368, 1257, 409)

func autoClickerPoolIcon(screen image.Image) (bool, error) {
	return vision.MatchControl(screen, poolIconRegion, "ui/autoclicker-pool.png")
}

// Share the color scaling and threshold with the check on a newer frame.
func poolText(screen image.Image, threshold uint8) (textmask.Filter, int) {
	width := screen.Bounds().Dx()
	scale := max(2, 4096/width)
	if width < 1280 {
		// The small separator disappears when the mask is scaled after binarization.
		size := autoClickerCountRegion(screen).Size().Mul(scale)
		return textmask.IsolatedWhite(threshold - 10).ResizeColor(size), 1
	}
	return textmask.IsolatedWhite(threshold), scale
}

func readPoolCount(ctx context.Context, screen image.Image, threshold uint8) (autoClickerPool, error) {
	found, err := autoClickerPoolIcon(screen)
	if err != nil || !found {
		return autoClickerPool{}, err
	}
	filter, scale := poolText(screen, threshold)
	raw, err := readGameText(ctx, screen, autoClickerCountRegion(screen), scale, 7, filter, "0123456789/")
	if err != nil {
		return autoClickerPool{}, err
	}
	return parseAutoClickerPool(raw), nil
}

func autoClickerCountRegion(screen image.Image) image.Rectangle {
	return vision.Rect(screen, image.Rect(1200, 410, 1255, 433))
}

func parseAutoClickerPool(raw string) autoClickerPool {
	parts := strings.Split(strings.Join(strings.Fields(raw), ""), "/")
	if len(parts) != 2 {
		return autoClickerPool{}
	}
	for _, part := range parts {
		if part == "" || strings.IndexFunc(part, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
			return autoClickerPool{}
		}
	}
	available, aerr := strconv.Atoi(parts[0])
	total, terr := strconv.Atoi(parts[1])
	if aerr != nil || terr != nil || available > total {
		return autoClickerPool{}
	}
	return autoClickerPool{known: true, available: available, total: total}
}

// A submitted placement survives F8. An ambiguous result is never replayed.
// The caller records sent before dispatch and creates a new planner only after a confirmed reset.
type autoClickerPlanner struct {
	diagnostics     diagnosticQueue
	pending         *autoClickerCommand
	afterAt         time.Time
	deadline        time.Time
	upgrades        bool
	footerAttempted bool
	footerPasses    uint8
	blocked         bool // An uncertain monster placement blocks only monster replay.
	lastPool        autoClickerPool
	lastPoolFrame   gameFrame
	reserveIdle     bool
	reserveAfter    uint64
	uncertainFooter bool // Idle preparation must reconcile ambiguous footer input too.
}

func (p *autoClickerPlanner) command(frame gameFrame, pool autoClickerPool, target autoClickerTarget, point image.Point) (autoClickerCommand, bool) {
	a := autoClickerCommand{frame: frame, pool: pool, target: target, point: point}
	if p.pending != nil || p.blocked && target == autoClickerMonster || !pool.known || pool.available <= 0 || !autoClickerTargetValid(a) || !p.commandAllowed(a) {
		return a, false
	}
	if target == autoClickerUpgrades && (p.footerAttempted || p.footerPasses > 0 || pool.total == 1) {
		return a, false
	}
	// Keep one free for upgrades when more than one clicker is owned.
	if target == autoClickerMonster && pool.total > 1 && !p.footerAttempted && p.footerPasses == 0 && pool.available == 1 {
		return a, false
	}
	return a, true
}

func (p *autoClickerPlanner) sent(a autoClickerCommand, now time.Time) {
	if p.pending != nil || p.blocked && a.target == autoClickerMonster {
		return
	}
	p.pending = &a
	p.afterAt = now.Add(200 * time.Millisecond)
	p.deadline = now.Add(5 * time.Second)
}

func (p *autoClickerPlanner) observe(frame gameFrame, pool autoClickerPool, now time.Time) {
	p.rememberPool(frame, pool)
	if p.pending == nil || frame.id <= p.pending.frame.id || frame.at.Before(p.afterAt) {
		return
	}
	before := p.pending
	if !bootstrapHeroes(frame.context) || frame.context.bounds != before.frame.context.bounds ||
		frame.context.window != before.frame.context.window || frame.context.geometry != before.frame.context.geometry {
		if now.After(p.deadline) {
			p.unconfirmed(frame, pool)
		}
		return
	}
	if pool.known && pool.total == before.pool.total && pool.available == before.pool.available-1 {
		p.upgrades = p.upgrades || before.target == autoClickerUpgrades
		p.footerAttempted = p.footerAttempted || before.target == autoClickerUpgrades
		p.pending = nil
		return
	}
	if now.After(p.deadline) || pool.known && (pool.total != before.pool.total || pool.available != before.pool.available) {
		p.unconfirmed(frame, pool)
	}
}

func (p *autoClickerPlanner) rememberPool(frame gameFrame, pool autoClickerPool) {
	// An unreadable newer observation invalidates earlier readiness too.
	if frame.id <= p.lastPoolFrame.id {
		return
	}
	p.lastPool, p.lastPoolFrame = pool, frame
}

// recover clears placement failures after a periodic fresh OCR pass. The pool
// must be recognized in a newer valid Heroes frame. A submitted placement
// always wins over recovery, so an F8 interruption cannot replay or discard
// input.
func (p *autoClickerPlanner) recover(frame gameFrame, pool autoClickerPool) bool {
	if p.pending != nil || !pool.known || frame.image == nil || frame.id <= p.lastPoolFrame.id ||
		!bootstrapHeroes(frame.context) {
		return false
	}
	p.rememberPool(frame, pool)
	changed := p.blocked || p.upgrades || p.footerAttempted || p.footerPasses != 0
	// The same free count can mean the footer clicker moved to a monster.
	// Let the next regular upgrade check rediscover its assignment.
	p.upgrades = false
	p.blocked = false
	p.footerAttempted = false
	p.footerPasses = 0
	p.uncertainFooter = false
	return changed
}

// noteFooterUnavailable bounds the startup footer probe. It deliberately does
// not invent a footer target when recognition is absent; after one pass the
// final free clicker may be used on the monster.
func (p *autoClickerPlanner) noteFooterUnavailable() {
	if p.footerPasses == 0 {
		p.footerPasses = 1
	}
}

func (p *autoClickerPlanner) unconfirmed(frame gameFrame, pool autoClickerPool) {
	if p.pending == nil {
		return
	}
	target := p.pending.target
	name, read := "monster", "unknown"
	if target == autoClickerUpgrades {
		name = "upgrade footer"
	}
	if pool.known {
		read = fmt.Sprintf("%d/%d", pool.available, pool.total)
	}
	fmt.Printf("Auto Clicker placement unconfirmed: target=%s, frame=%d, before=%d/%d, expected=%d/%d, read=%s\n", name, frame.id,
		p.pending.pool.available, p.pending.pool.total, p.pending.pool.available-1, p.pending.pool.total, read)
	before := p.pending.frame.context
	if frame.image != nil && bootstrapHeroes(frame.context) && frame.context.window == before.window &&
		frame.context.bounds == before.bounds && frame.context.geometry == before.geometry {
		path := fmt.Sprintf("artifacts/auto-clicker-unconfirmed-%s.png", frame.at.Format("20060102-150405.000"))
		p.diagnostics.screenshot(path, frame.image)
	}
	p.pending = nil
	if target == autoClickerUpgrades {
		// An occupied footer is a native no-op. Retry only during a later recovery cycle.
		p.footerAttempted = true
		p.uncertainFooter = true
		fmt.Println("Auto Clicker footer placement unconfirmed; retaining ordinary upgrade clicks")
		return
	}
	p.blocked = true
	fmt.Println("Auto Clicker monster placement unconfirmed; retrying at the next periodic check")
}

func (p *autoClickerPlanner) interrupt() {
	// No submitted input is forgotten, including one interrupted before acknowledgement.
}

func autoClickerTargetValid(a autoClickerCommand) bool {
	if a.frame.image == nil || !bootstrapHeroes(a.frame.context) || !a.point.In(a.frame.context.bounds) {
		return false
	}
	switch a.target {
	case autoClickerMonster:
		b := a.frame.context.bounds
		return a.point == b.Min.Add(image.Pt(b.Dx()*3/4, b.Dy()/2))
	case autoClickerUpgrades:
		// Only a caller's positively OCR-identified footer may enter the queue.
		b := a.frame.context.bounds
		return a.point.X == b.Min.X+b.Dx()*34/100 && a.point.Y >= b.Min.Y+b.Dy()*4/10 && a.point.Y <= b.Min.Y+b.Dy()*98/100 && heroQuantityBarPresent(a.frame.image)
	}
	return false
}

func autoClickerCommandStable(a autoClickerCommand, current gameFrame) bool {
	return a.pool.known && a.pool.available > 0 && autoClickerTargetValid(a) && autoClickerPoolFrameStable(a.frame, current) &&
		(a.target != autoClickerUpgrades || heroUpgradeButtonStable(a.frame.image, current.image, a.point))
}

func autoClickerPoolFrameStable(before, current gameFrame) bool {
	return before.id != 0 && current.id >= before.id && current.generation == before.generation &&
		current.layout == before.layout && current.context == before.context && bootstrapHeroes(current.context) &&
		autoClickerPoolStable(before.image, current.image)
}

// Reconcile pool OCR with a newer shared footer/capture frame without another OCR call.
func autoClickerPoolStable(before, after image.Image) bool {
	return samePoolCount(before, after, activePoolThreshold)
}

// The digits alone cannot authorize a placement if the icon is now covered.
func samePoolCount(before, after image.Image, threshold uint8) bool {
	if before == nil || before.Bounds().Empty() {
		return false
	}
	filter, _ := poolText(before, threshold)
	if !sameHUDText(before, after, autoClickerCountRegion(before), filter) {
		return false
	}
	// A successful reading already matched the icon in the original frame.
	// Changing scenery behind transparent artwork still needs a fresh match.
	if vision.ControlUnchanged(before, after, poolIconRegion) {
		return true
	}
	found, err := autoClickerPoolIcon(after)
	return err == nil && found
}

// Official 6144: footer mouse-up (39010) uses C to call Add...Button (28424),
// which is a no-op when occupied; monster C calls Add...Monster (28426).
// C on the pool instead calls DetachAll (28407), so that point is never a target.
func placeAutoClicker(ctx context.Context, input heroInput, a autoClickerCommand) (err error) {
	if !autoClickerTargetValid(a) || !a.pool.known || a.pool.available <= 0 {
		return fmt.Errorf("invalid owned Auto Clicker placement")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Like the native V transaction, let the client sample the held key before clicking.
	return withHeldKey(ctx, input, "c", 200*time.Millisecond, func() error { return input.click(a.point) })
}
