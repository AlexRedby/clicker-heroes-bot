package bot

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"log"
	"math"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"

	"github.com/go-vgo/robotgo"
)

// Main runs the command-line modes and the shared game automation pipeline.
func Main() {
	robotgo.Scale = false
	mode := flag.String("mode", "help", "help, shot, click, run, ancients-plan, relics-plan, transcension-plan, timelapse-plan, or achievements-plan")
	output := flag.String("out", "artifacts/screenshot.png", "screenshot file for shot or preview JSON for transcension-plan, timelapse-plan or achievements-plan mode")
	save := flag.String("save", "", "exported save for preview modes, run Outsider roster, or Ascension invested-soul baseline (read only)")
	afterSave := flag.String("after-save", "", "subsequent export for offline comparison with -save and -screenshot in timelapse-plan")
	purchaseResult := flag.String("purchase-result", "", "optional native result screenshot for a timelapse-plan comparison with -after-save")
	timelapseLog := flag.String("timelapse-log", "", "optional local Steam Player.log for a Timelapse comparison with -purchase-result")
	timelapseHours := flag.Int("timelapse-hours", 0, "observed duration for -after-save (8, 24, 48, 168 hours, or 0 for Quick Ascension)")
	activeZonesPerHour := flag.Float64("active-zones-per-hour", 0, "observed Active return rate from -stats for timelapse-plan (0 omits the time estimate)")
	achievementGoals := flag.String("achievement-goals", "", "ordered goal state/config JSON for achievements-plan or run (run persists progress)")
	screenshot := flag.String("screenshot", "", "existing Outsiders (transcension-plan) or Ruby Shop (timelapse-plan) screenshot, read only")
	ancientReserve := flag.String("ancient-reserve", "0", "Optional Hero Souls spending floor beyond the calculator soul bank")
	ancientSkillRate := flag.Float64("ancient-skill-rate", 1, "calculator allocation to skill Ancients, from 0 to 1")
	ancientBeyond8k := flag.Bool("ancient-beyond8k", false, "best hero is levelled beyond 8000; changes calculator gold allocation")
	ancientSave := flag.String("ancients-save", "", "exported save for one Ancient purchase batch before normal run actions")
	exportDir := flag.String("export-dir", "", "Save folder; suggest relics, buy Ancients at startup/after Ascension, and inspect relics before Ascension")
	ancientPlanOutput := flag.String("ancient-plan-out", "artifacts/ancients-plan.json", "Ancient purchase plan with gild and Transcension previews")
	x := flag.Int("x", 0, "screen X coordinate for click or optional monster clicks in run mode")
	y := flag.Int("y", 0, "screen Y coordinate for click or optional monster clicks in run mode")
	interval := flag.Duration("interval", 100*time.Millisecond, "time between optional monster clicks in run mode")
	fishInterval := flag.Duration("fish-interval", time.Second, "time between fish and golden bauble scans in run mode")
	progression := flag.Bool("progression", false, "automate heroes, skills, owned Auto Clickers, gild gifts, boss progression, Ascension and Ancients; requires -export-dir")
	prepare := flag.Bool("timelapse", false, "inspect Timelapse and Quick Ascension offers during progression without buying")
	allowance := flag.Uint64("ruby-budget", 0, "total ruby allowance for offer checks across restarts (0 means preview only)")
	protected := flag.Uint64("ruby-reserve", 0, "minimum ruby balance to retain when evaluating offers")
	capPerRun := flag.Uint64("ruby-per-ascension", 0, "ruby limit between verified resets (defaults to the total allowance)")
	transcension := flag.Bool("transcension", false, "enable automatic Transcension and fixed-quantity Outsider purchases with recognized controls and fresh-save receipts; no respec")
	gildInterval := flag.Duration("gild-interval", 5*time.Minute, "time between earned gild gift checks")
	ascensionMinGain := flag.Float64("ascension-min-gain", 0.25, "minimum Ascension reward as a fraction of soul capital (0.25 means 25%)")
	ascensionStall := flag.Duration("ascension-stall", 3*time.Minute, "fallback stall before Ascension when a full combat failure was not observed")
	mercenaries := flag.Bool("mercenaries", false, "manage free quests, recruitment and recovery (eligible revivals can spend rubies)")
	duration := flag.Duration("duration", 0, "maximum run time (0 means unlimited)")
	stats := flag.Bool("stats", false, "print pipeline timing and analysis counters when run stops")
	windowed := flag.Bool("windowed", false, "detect a visible game viewport on Windows/macOS; -x/-y use viewport screenshot pixels")
	delay := flag.Duration("delay", 5*time.Second, "time to focus the game before shot or click (run waits for F8)")
	flag.DurationVar(&ocrTimeout, "ocr-timeout", ocrTimeout, "maximum time per Tesseract execution (excluding queue wait)")
	flag.Parse()

	if *mode == "help" {
		flag.Usage()
		return
	}
	tl, tlErr := configureTimelapse(*mode, *prepare, *allowance, *protected, *capPerRun, *ancientPlanOutput, *achievementGoals)
	if tlErr != nil {
		log.Fatal(tlErr)
	}
	if (*afterSave != "" || *purchaseResult != "" || *timelapseLog != "" || *timelapseHours != 0) && *mode != "timelapse-plan" {
		log.Fatal("-after-save, -purchase-result, -timelapse-log and -timelapse-hours require timelapse-plan")
	}
	if *activeZonesPerHour != 0 && (*mode != "timelapse-plan" || *activeZonesPerHour < 0 || math.IsNaN(*activeZonesPerHour) || math.IsInf(*activeZonesPerHour, 0)) {
		log.Fatal("-active-zones-per-hour requires timelapse-plan and a positive finite measurement")
	}
	if *achievementGoals != "" && *mode != "achievements-plan" && *mode != "run" {
		log.Fatal("-achievement-goals requires achievements-plan or run mode")
	}
	if *screenshot != "" && *mode != "transcension-plan" && *mode != "timelapse-plan" {
		log.Fatal("-screenshot requires transcension-plan or timelapse-plan mode")
	}
	if *mode == "shot" || *mode == "run" || (*mode == "click" && *windowed) {
		if err := capturePreflight(); err != nil {
			log.Fatal(err)
		}
	}
	if *windowed {
		if *mode != "shot" && *mode != "click" && *mode != "run" {
			log.Fatal("-windowed requires shot, click or run mode")
		}
		if err := windowedPreflight(); err != nil {
			log.Fatal(err)
		}
	}

	var hasX, hasY bool
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "x":
			hasX = true
		case "y":
			hasY = true
		}
	})
	if *mode == "click" && (!hasX || !hasY) {
		log.Fatal("click requires both -x and -y")
	}
	if *mode == "run" && hasX != hasY {
		log.Fatal("run requires both -x and -y when monster clicks are enabled")
	}
	if *mode == "shot" || *mode == "click" {
		if *delay < 0 {
			log.Fatal("-delay must be non-negative")
		}
		fmt.Printf("starting %s in %s; focus the game now\n", *mode, *delay)
		time.Sleep(*delay)
	}

	var err error
	switch *mode {
	case "ancients-plan":
		if *save == "" {
			err = errors.New("ancients-plan requires -save")
			break
		}
		var plan ancientPlan
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		plan, err = calculateAncients(ctx, *save, *ancientReserve, *ancientSkillRate, *ancientBeyond8k)
		if err == nil {
			err = writeAncientPlan(*ancientPlanOutput, plan)
		}
	case "achievements-plan", "timelapse-plan", "transcension-plan":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		path := ""
		flag.Visit(func(f *flag.Flag) {
			if f.Name == "out" {
				path = *output
			}
		})
		switch *mode {
		case "achievements-plan":
			err = previewAchievements(ctx, *save, *achievementGoals, path, os.Stdout)
		case "timelapse-plan":
			in := timelapseInputs{save: *save, screenshot: *screenshot, afterSave: *afterSave, purchaseResult: *purchaseResult, playerLog: *timelapseLog, hours: *timelapseHours}
			options := ancientcalc.BuildOptions{Mode: ancientcalc.HybridBuild, Reserve: *ancientReserve, SkillRate: *ancientSkillRate, Beyond8k: *ancientBeyond8k}
			err = previewTimelapse(ctx, in, path, os.Stdout, options, *activeZonesPerHour)
		case "transcension-plan":
			if *screenshot != "" {
				err = previewOutsiders(ctx, *save, *screenshot, path, os.Stdout)
			} else {
				err = previewTranscension(ctx, *save, path, os.Stdout)
			}
		}
	case "relics-plan":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		err = previewRelics(ctx, *save, os.Stdout)
	case "shot", "click":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		if *mode == "click" && !*windowed {
			err = clickAt(ctx, *x, *y)
		} else {
			capture := screenCapture{windowed: *windowed}
			err = captureOnce(ctx, capture.capture, *mode, *output, image.Pt(*x, *y), func(geometry viewportGeometry, point image.Point) error {
				return bindViewportInput(ctx, heroInput{}, geometry).click(point)
			})
			capture.close()
		}
		stop()
	case "run":
		var export *saveExportOptions
		if *exportDir != "" {
			if *ancientSave != "" {
				err = errors.New("use either -export-dir or -ancients-save")
				break
			}
			if _, e := snapshotExports(*exportDir); e != nil {
				err = fmt.Errorf("export directory: %w", e)
				break
			}
			if _, e := ancientcalc.Value(strings.TrimSuffix(*ancientReserve, "%")); e != nil {
				err = fmt.Errorf("soul reserve: %w", e)
				break
			}
			if !(*ancientSkillRate >= 0 && *ancientSkillRate <= 1) {
				err = errors.New("-ancient-skill-rate must be between 0 and 1")
				break
			}
			export = &saveExportOptions{dir: *exportDir, reserve: *ancientReserve, skillRate: *ancientSkillRate, beyond8k: *ancientBeyond8k, planOutput: *ancientPlanOutput}
		}
		var goals *achievementSession
		if *achievementGoals != "" {
			goals, err = loadAchievementSession(*achievementGoals)
			if err != nil {
				break
			}
		}
		options, e := configureRun(pipelineOptions{
			progression: *progression, transcension: *transcension, mercenaries: *mercenaries, monster: hasX,
			monsterPoint: image.Pt(*x, *y), clickInterval: *interval, fishInterval: *fishInterval,
			gildInterval: *gildInterval, ascensionStall: *ascensionStall, ascensionMinGain: *ascensionMinGain,
			export: export, windowed: *windowed, achievements: goals, timelapse: tl,
		})
		if e != nil {
			err = e
			break
		}
		var plan *ancientPlan
		if *ancientSave != "" {
			value, e := calculateAncients(context.Background(), *ancientSave, *ancientReserve, *ancientSkillRate, *ancientBeyond8k)
			if e != nil {
				err = e
				break
			}
			plan = &value
			if err = writeAncientPlan(*ancientPlanOutput, value); err != nil {
				break
			}
		}
		capitalPlan := plan
		if *progression && *save != "" {
			value, e := calculateAncients(context.Background(), *save, *ancientReserve, *ancientSkillRate, *ancientBeyond8k)
			if e != nil {
				err = e
				break
			}
			capitalPlan = &value
		}
		capital, e := ascensionSoulCapital(capitalPlan)
		if e != nil {
			err = e
			break
		}
		var outsiderBase *ancientcalc.TranscensionPreview
		if *save != "" {
			if *progression {
				outsiderBase = capitalPlan.Transcension
				if capitalPlan.TranscensionError != "" {
					fmt.Println("Outsider save preview unavailable:", capitalPlan.TranscensionError)
				}
			} else {
				value, e := readTranscensionPreview(context.Background(), *save)
				if e != nil {
					fmt.Println("Outsider save preview unavailable:", e)
				} else {
					outsiderBase = &value
				}
			}
		}

		options.ascensionCapital, options.ancientPlan, options.outsiderBase = capital, plan, outsiderBase
		err = runBot(options, *duration, *stats)
	default:
		err = fmt.Errorf("unknown mode %q", *mode)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func captureOnce(ctx context.Context, capture func(context.Context) (image.Image, error), mode, path string, point image.Point, click func(viewportGeometry, image.Point) error) error {
	img, err := capture(ctx)
	if err != nil {
		return fmt.Errorf("capture screen: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if img == nil {
		return errors.New("capture screen returned no image")
	}
	if shot, ok := img.(*viewportImage); ok {
		if shot == nil || shot.Image == nil {
			return errors.New("capture returned an empty image")
		}
		if shot.reason != "" {
			return errors.New(shot.reason)
		}
		if mode == "click" {
			return click(shot.geometry, point)
		}
		img = shot.Image
	} else if mode == "click" {
		return errors.New("windowed click requires a game viewport")
	}
	if err := saveImage(path, img); err != nil {
		return err
	}
	fmt.Println("saved", path)
	return nil
}

func saveImage(path string, img image.Image) error {
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		return fmt.Errorf("encode screenshot: %w", err)
	}
	return writeScreenshot(path, data.Bytes())
}

func writeScreenshot(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("create screenshot directory: %w", err)
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("write screenshot: %w", err)
	}
	return nil
}
