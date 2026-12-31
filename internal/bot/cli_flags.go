package bot

import (
	"errors"
	"flag"
	"fmt"
	"math"
	"time"

	"clicker-heroes-bot/internal/ocr"
)

// Keep flag values local to a single invocation. Parsing neither opens a
// display nor starts a run, so a caller can validate a command on its own.
type command struct {
	mode, output                string
	inputs                      timelapseInputs
	goals, ancientSave          string
	activeZonesPerHour          float64
	export                      saveExportOptions
	run                         pipelineOptions
	duration, delay, ocrTimeout time.Duration
	stats                       bool
}

func parseCommand(flags *flag.FlagSet, args []string) (command, error) {
	var c command
	flags.StringVar(&c.mode, "mode", "help", "help, shot, click, run, ancients-plan, relics-plan, transcension-plan, timelapse-plan, or achievements-plan")
	flags.StringVar(&c.output, "out", "artifacts/screenshot.png", "screenshot file for shot or preview JSON for transcension-plan, timelapse-plan or achievements-plan mode")
	flags.StringVar(&c.inputs.save, "save", "", "exported save for preview modes, run Outsider roster, or Ascension invested-soul baseline (read only)")
	flags.StringVar(&c.inputs.afterSave, "after-save", "", "subsequent export for offline comparison with -save and -screenshot in timelapse-plan")
	flags.StringVar(&c.inputs.confirmation, "purchase-confirmation", "", "optional Steam confirmation screenshot to match with -purchase-result in timelapse-plan")
	flags.StringVar(&c.inputs.purchaseResult, "purchase-result", "", "optional native result screenshot for a timelapse-plan comparison with -after-save")
	flags.StringVar(&c.inputs.playerLog, "timelapse-log", "", "optional local Steam Player.log for a Timelapse comparison with -purchase-result")
	flags.IntVar(&c.inputs.hours, "timelapse-hours", 0, "observed duration for -after-save (8, 24, 48, 168 hours, or 0 for Quick Ascension)")
	flags.Float64Var(&c.activeZonesPerHour, "active-zones-per-hour", 0, "observed Active return rate from -stats for timelapse-plan (0 omits the time estimate)")
	flags.StringVar(&c.goals, "achievement-goals", "", "ordered goal state/config JSON for achievements-plan or run (run persists progress)")
	flags.StringVar(&c.inputs.screenshot, "screenshot", "", "existing Outsiders (transcension-plan) or Ruby Shop (timelapse-plan) screenshot, read only")
	flags.StringVar(&c.export.reserve, "ancient-reserve", "0", "Optional Hero Souls spending floor beyond the calculator soul bank")
	flags.Float64Var(&c.export.skillRate, "ancient-skill-rate", 1, "calculator allocation to skill Ancients, from 0 to 1")
	flags.BoolVar(&c.export.beyond8k, "ancient-beyond8k", false, "best hero is levelled beyond 8000; changes calculator gold allocation")
	flags.StringVar(&c.ancientSave, "ancients-save", "", "exported save for one Ancient purchase batch before normal run actions")
	flags.StringVar(&c.export.dir, "export-dir", "", "Save folder; suggest relics, buy Ancients at startup/after Ascension, and inspect relics before Ascension")
	flags.StringVar(&c.export.planOutput, "ancient-plan-out", "artifacts/ancients-plan.json", "Ancient purchase plan with gild and Transcension previews")
	flags.IntVar(&c.run.monsterPoint.X, "x", 0, "screen X coordinate for click or optional monster clicks in run mode")
	flags.IntVar(&c.run.monsterPoint.Y, "y", 0, "screen Y coordinate for click or optional monster clicks in run mode")
	flags.DurationVar(&c.run.clickInterval, "interval", 100*time.Millisecond, "time between optional monster clicks in run mode")
	flags.DurationVar(&c.run.fishInterval, "fish-interval", time.Second, "time between fish and golden bauble scans in run mode")
	flags.BoolVar(&c.run.progression, "progression", false, "automate heroes, skills, owned Auto Clickers, gild gifts, boss progression, Ascension and Ancients; requires -export-dir")
	prepare := flags.Bool("timelapse", false, "inspect Timelapse and Quick Ascension offers during progression without buying")
	allowance := flags.Uint64("ruby-budget", 0, "total ruby allowance for offer checks across restarts (0 means preview only)")
	protected := flags.Uint64("ruby-reserve", 0, "minimum ruby balance to retain when evaluating offers")
	capPerRun := flags.Uint64("ruby-per-ascension", 0, "ruby limit between verified resets (defaults to the total allowance)")
	flags.BoolVar(&c.run.transcension, "transcension", false, "enable automatic Transcension and fixed-quantity Outsider purchases with recognized controls and fresh-save receipts; no respec")
	flags.DurationVar(&c.run.gildInterval, "gild-interval", 5*time.Minute, "time between earned gild gift checks")
	flags.Float64Var(&c.run.ascensionMinGain, "ascension-min-gain", 0.25, "minimum Ascension reward as a fraction of soul capital (0.25 means 25%)")
	flags.DurationVar(&c.run.ascensionStall, "ascension-stall", 3*time.Minute, "fallback stall before Ascension when a full combat failure was not observed")
	flags.BoolVar(&c.run.mercenaries, "mercenaries", false, "manage free quests, recruitment and recovery (eligible revivals can spend rubies)")
	flags.DurationVar(&c.duration, "duration", 0, "maximum run time (0 means unlimited)")
	flags.BoolVar(&c.stats, "stats", false, "print pipeline timing and analysis counters when run stops")
	flags.BoolVar(&c.run.windowed, "windowed", false, "detect a visible game viewport on Windows/macOS; -x/-y use viewport screenshot pixels")
	flags.DurationVar(&c.delay, "delay", 5*time.Second, "time to focus the game before shot or click (run waits for F8)")
	flags.DurationVar(&c.ocrTimeout, "ocr-timeout", ocr.DefaultTimeout, "maximum time per Tesseract execution (excluding queue wait)")
	if err := flags.Parse(args); err != nil || c.mode == "help" {
		return c, err
	}

	// Explicit zero coordinates are valid. Preview files are opt-in even
	// though the screenshot mode has a default output path.
	var x, y, out bool
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "x":
			x = true
		case "y":
			y = true
		case "out":
			out = true
		}
	})
	c.run.monster = c.mode == "run" && x && y
	if c.mode == "run" {
		c.export.baselinePath, c.export.goalsPath = c.inputs.save, c.goals
	}
	if !out && c.mode != "shot" {
		c.output = ""
	}
	var err error
	c.run.timelapse, err = configureTimelapse(c.mode, *prepare, *allowance, *protected, *capPerRun, c.export.planOutput, c.goals)
	if err != nil {
		return c, err
	}
	return c, c.validate(x, y)
}

func (c command) validate(hasX, hasY bool) error {
	in := c.inputs
	if (in.afterSave != "" || in.confirmation != "" || in.purchaseResult != "" || in.playerLog != "" || in.hours != 0) && c.mode != "timelapse-plan" {
		return errors.New("-after-save, -purchase-confirmation, -purchase-result, -timelapse-log and -timelapse-hours require timelapse-plan")
	}
	if rate := c.activeZonesPerHour; rate != 0 && (c.mode != "timelapse-plan" || rate < 0 || math.IsNaN(rate) || math.IsInf(rate, 0)) {
		return errors.New("-active-zones-per-hour requires timelapse-plan and a positive finite measurement")
	}
	if c.goals != "" && c.mode != "achievements-plan" && c.mode != "run" {
		return errors.New("-achievement-goals requires achievements-plan or run mode")
	}
	if in.screenshot != "" && c.mode != "transcension-plan" && c.mode != "timelapse-plan" {
		return errors.New("-screenshot requires transcension-plan or timelapse-plan mode")
	}
	if c.run.windowed && c.mode != "shot" && c.mode != "click" && c.mode != "run" {
		return errors.New("-windowed requires shot, click or run mode")
	}
	if (c.mode == "run" || in.screenshot != "") && c.ocrTimeout <= 0 {
		return errors.New("-ocr-timeout must be positive")
	}
	switch c.mode {
	case "shot", "click":
		if c.mode == "click" && (!hasX || !hasY) {
			return errors.New("click requires both -x and -y")
		}
		if c.delay < 0 {
			return errors.New("-delay must be non-negative")
		}
	case "run":
		if hasX != hasY {
			return errors.New("run requires both -x and -y when monster clicks are enabled")
		}
		if c.duration < 0 {
			return errors.New("-duration must be non-negative")
		}
		if c.export.dir != "" && c.ancientSave != "" {
			return errors.New("use either -export-dir or -ancients-save")
		}
	case "ancients-plan":
		if in.save == "" {
			return errors.New("ancients-plan requires -save")
		}
	case "achievements-plan", "timelapse-plan", "transcension-plan", "relics-plan":
	default:
		return fmt.Errorf("unknown mode %q", c.mode)
	}
	return nil
}
