package bot

import (
	"context"
	"fmt"
	"image"
	"io"
	"runtime"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/pixels"
	"clicker-heroes-bot/internal/planfile"
	"clicker-heroes-bot/internal/vision"
)

var settingsRegion = image.Rect(1232, 16, 1256, 40)

func saveControl(screen image.Image, which int) (image.Point, bool, error) {
	// Icon patches stay inside the opaque artwork, excluding surrounding scenery.
	// The settings patch aligns to the 4:1 sampling grid for 640px HUDs.
	regions := [...]image.Rectangle{image.Rect(290, 192, 449, 216), image.Rect(1006, 137, 1034, 165), settingsRegion}
	names := [...]string{"ui/save.png", "ui/menu-close.png", "ui/settings.png"}
	found, err := vision.MatchControl(screen, regions[which], names[which])
	r := vision.Rect(screen, regions[which])
	return r.Min.Add(r.Size().Div(2)), found, err
}

// Template correlation still recognizes the Settings icon behind a modal.
// Its opaque gold rim is bright on the HUD and dark under the backdrop.
func dimmedHUD(screen image.Image) bool {
	if screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return false
	}
	region := vision.Rect(screen, settingsRegion)
	bright, muted := 0, 0
	area := region.Dx() * region.Dy()
	for y := region.Min.Y; y < region.Max.Y; y++ {
		for x := region.Min.X; x < region.Max.X; x++ {
			r, g, b := pixels.RGBAt(screen, x, y)
			if r >= 210 {
				bright++
				if bright*10 >= area {
					return false
				}
			}
			// A dimmed rim is still gold. Dark scenery or a missing icon alone
			// cannot establish a backdrop, especially on a small HUD.
			if r >= 65 && r < 190 && g >= 50 && g <= r && b < g/2 {
				muted++
			}
		}
	}
	return muted*4 >= area
}

func saveMenu(screen image.Image) bool {
	if screen == nil || screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return false
	}
	for _, point := range []image.Point{{270, 170}, {1005, 550}} {
		p := vision.Rect(screen, image.Rect(point.X, point.Y, point.X+1, point.Y+1)).Min
		r, g, b := pixels.RGBAt(screen, p.X, p.Y)
		if r < 230 || g < 220 || b < 150 {
			return false
		}
	}
	// Save can remain highlighted after exporting; the menu X is independent.
	_, found, err := saveControl(screen, 1)
	return found && err == nil
}

type saveExportOptions struct {
	dir, reserve, planOutput string
	// A later export has its own source. The original run inputs remain protected.
	baselinePath, goalsPath string
	skillRate               float64
	beyond8k                bool
}

func (o saveExportOptions) allocation() planfile.AncientOptions {
	return planfile.AncientOptions{Reserve: o.reserve, SkillRate: o.skillRate, Beyond8k: o.beyond8k}
}

// Only a successfully written report can supply a purchase batch. Keep the
// source path and advisory metadata out of the running controller.
func (o saveExportOptions) writeAncientPlan(ctx context.Context, report *planfile.Ancients, stdout io.Writer) (*ancientcalc.Plan, error) {
	if err := report.Write(ctx, o.planOutput, stdout, o.baselinePath, o.goalsPath); err != nil {
		return nil, err
	}
	plan := report.Plan
	return &plan, nil
}

type exportStep uint8

const (
	exportOpenMenu exportStep = iota
	exportSave
	exportWaitForExplorer
	exportRestoreGame
	exportCloseMenu
	exportReadFile
)

func (step exportStep) String() string {
	return [...]string{"open menu", "Save", "wait for Explorer", "restore game focus", "close menu", "read fresh export"}[step]
}

type exportCommand struct {
	step   exportStep
	window string
	before exportSnapshot
}

func (p *gamePipeline) reportRelics(preview *ancientcalc.RelicPreview, err error) {
	message := relicReport(preview, err)
	if message != p.relicMessage {
		fmt.Println(message)
		p.relicMessage = message
	}
}

type saveExporter struct {
	purpose                    exportPurpose
	reason                     string
	requested, active, waiting bool
	step                       exportStep
	window                     string
	status                     string
	before                     exportSnapshot
	saveGeneration             uint64
	lastFrame, jobFrame        uint64
	deadline, nextAction       time.Time
	cancel                     context.CancelFunc
}

func afterSave(platform string) exportStep {
	// Steam on macOS writes the export without opening a Finder window.
	if platform == "darwin" {
		return exportCloseMenu
	}
	return exportWaitForExplorer
}

// An acknowledged Save still owns its menu while suspended across F8.
func (e *saveExporter) ownsFocusHandoff() bool {
	return (e.active || e.requested && e.before != nil) && e.step >= exportWaitForExplorer && e.step < exportReadFile
}

func (e *saveExporter) request(purpose exportPurpose, reason string) {
	e.finish()
	e.requested, e.purpose, e.reason = true, purpose, reason
}

func (e *saveExporter) finish() {
	if e.cancel != nil {
		e.cancel()
	}
	*e = saveExporter{}
}

// Pause keeps the request and a submitted Save's focus handoff. The window
// also identifies a completion that was already in flight when F8 arrived.
func (e *saveExporter) suspend() {
	pending := saveExporter{requested: e.requested, purpose: e.purpose, reason: e.reason, window: e.window}
	if e.step >= exportWaitForExplorer && e.step < exportReadFile && e.before != nil {
		pending.step, pending.before, pending.saveGeneration = exportCloseMenu, e.before, e.saveGeneration
	}
	e.finish()
	*e = pending
}

// Save may finish before F8, while its completion reaches the coordinator later.
// Retain file ownership only, never an old observation or purchase decision.
func (p *gamePipeline) rememberCompletedSave(done actionResult) {
	a := done.action
	if done.acted && done.err == nil && a.kind == handleExport && a.export.step == exportSave &&
		a.export.before != nil && p.export.requested && p.export.window == a.export.window {
		p.export.before, p.export.step = a.export.before, exportCloseMenu
		p.export.saveGeneration = a.frame.generation
	}
}

func (p *gamePipeline) exportFailed(err error) {
	p.invalidateAchievementGoals()
	reason := fmt.Sprintf("save export failed at %s: %v", p.export.step, err)
	if p.export.status != "" {
		reason += " (" + p.export.status + ")"
	}
	if p.export.purpose == exportAllocationRefresh {
		if p.ancient.quickCredit != nil {
			p.ancient = ancientPlanner{}
			p.save.rewardDirty = true
			p.gildMove.interrupt()
			delete(p.queue, handleAncient)
		}
		p.export.finish()
		fmt.Println(reason + ", continuing without Ancient purchases")
		return
	}
	if p.export.purpose == exportOffer {
		p.export.finish()
		fmt.Println(reason + "; continuing without a live Timelapse offer")
		return
	}
	// A failed optional receipt must not make play depend on exporting
	// the same unreadable save in a loop. A later shared save or F8 retries.
	if p.export.purpose == exportGoals && p.export.step == exportReadFile && p.options.achievements != nil {
		p.export.finish()
		p.options.achievements.dirty = false
		fmt.Println(reason + "; continuing without achievement priorities")
		return
	}
	reason += "; retrying navigation in 5s"
	p.export.suspend()
	p.export.nextAction = time.Now().Add(5 * time.Second)
	fmt.Println(reason)
	if p.frame.image != nil && p.frame.image.Bounds().Dx() >= 640 {
		path := fmt.Sprintf("artifacts/save-export-failure-%s.png", time.Now().Format("20060102-150405.000"))
		p.diagnostics.screenshot(path, p.frame.image)
	}
}

func (p *gamePipeline) planExport(now time.Time) bool {
	e, c := &p.export, p.frame.context
	if !p.exportDue() {
		return c.saveMenu
	}
	if p.frame.id == 0 || now.Before(e.nextAction) {
		return true
	}
	if !e.active {
		p.cancelTimelapseCheck()
		if e.before != nil && e.step == exportCloseMenu {
			e.active = true
		} else if !c.exportTab() && !(c.known && c.saveMenu) {
			if e.purpose == exportAllocationRefresh {
				p.exportFailed(fmt.Errorf("game tab changed"))
				return false
			}
			// A prestige receipt can reach us before ordinary navigation.
			p.planNavigation(now)
			return true
		}
		if !e.active && (c.window == "" || c.window == "!outside-game") {
			p.exportFailed(fmt.Errorf("game process identity unavailable"))
			return true
		}
		if !e.active {
			e.active, e.step, e.window = true, exportOpenMenu, c.window
		}
		e.deadline = now.Add(20 * time.Second)
		fmt.Printf("save export: requested for %s\n", p.exportReason())
		clear(p.queue)
		if e.purpose == exportRelics && p.relic.active {
			fmt.Println("save export: checking relic equipment")
		} else if e.purpose == exportRelics {
			fmt.Println("save export: checking relics before Ascension (read only)")
		} else {
			fmt.Println("save export: started")
		}
	}
	e.status = fmt.Sprintf("expected window=%q, observed window=%q, recognized=%t, menu=%t", e.window, c.window, c.known, c.saveMenu)
	if now.After(e.deadline) {
		p.exportFailed(fmt.Errorf("transition timed out"))
		return true
	}
	if p.frame.id <= e.lastFrame {
		return true
	}
	// Save opens Explorer asynchronously. Restoring focus before it opens
	// would let its later activation steal focus during the purchase batch.
	if e.step == exportWaitForExplorer {
		if c.window == e.window {
			return true
		}
		e.step = exportRestoreGame
	} else if e.step == exportRestoreGame && c.window == e.window {
		// The game recovered focus before the queued restore ran.
		e.step = exportCloseMenu
	}
	if c.window != e.window && e.step != exportRestoreGame && e.step != exportCloseMenu {
		p.exportFailed(fmt.Errorf("game window changed"))
		return true
	}
	if e.step == exportOpenMenu && c.saveMenu {
		e.step, e.waiting = exportSave, false
	}
	if e.step == exportCloseMenu {
		if c.window != e.window {
			e.step, e.waiting = exportRestoreGame, false
		}
		if c.window == e.window && c.exportTab() {
			// A manual export during F8 would also look new against the old directory
			// snapshot. Close our menu, but leave all such files untouched.
			if e.before != nil && e.saveGeneration != p.generation {
				e.step = exportOpenMenu
				e.suspend()
				fmt.Println("save export: interrupted Save left untouched, requesting a fresh snapshot")
				return true
			}
			e.step, e.waiting = exportReadFile, false
			e.deadline = now.Add(30 * time.Second)
		}
	}
	if e.waiting && !now.Before(e.nextAction) {
		e.waiting = false // Repeating navigation is safe; Save itself is never replayed here.
	}
	if e.step == exportReadFile || e.waiting {
		return true
	}
	cmd := &exportCommand{step: e.step, window: e.window}
	a := gameAction{kind: handleExport, frame: p.frame, export: cmd}
	if e.step != exportRestoreGame {
		which := 2
		if e.step == exportSave {
			which = 0
		}
		if e.step == exportCloseMenu {
			which = 1
		}
		point, found, err := saveControl(p.frame.image, which)
		if err != nil {
			p.exportFailed(err)
			return true
		}
		if !found {
			e.status += ", control not recognized"
			return true
		}
		a.point = point
	}
	p.enqueue(a, now)
	return true
}

func (e *saveExporter) sent(a gameAction, now time.Time) {
	e.lastFrame = a.frame.id
	e.waiting = true
	e.nextAction = now.Add(time.Second)
	fmt.Printf("save export: %s\n", a.export.step)
	switch a.export.step {
	case exportSave:
		e.deadline = now.Add(20 * time.Second)
		e.before, e.saveGeneration = a.export.before, a.frame.generation
		e.step, e.waiting = afterSave(runtime.GOOS), false
	case exportRestoreGame:
		e.step, e.waiting = exportCloseMenu, false
	}
}
