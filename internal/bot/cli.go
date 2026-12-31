package bot

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/rubybudget"

	"github.com/go-vgo/robotgo"
)

// Main is the process boundary. Commands return errors and share the same
// interrupt signal during preparation, analysis and execution.
func Main() {
	flags := flag.NewFlagSet(os.Args[0], flag.ExitOnError)
	c, err := parseCommand(flags, os.Args[1:])
	if err != nil {
		log.Fatal(err)
	}
	if c.mode == "help" {
		flags.Usage()
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err = c.execute(ctx, os.Stdout)
	stop()
	if err != nil {
		log.Fatal(err)
	}
}

func (c command) execute(ctx context.Context, stdout io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	engine := ocrFor(ctx)
	engine.Timeout = c.ocrTimeout
	ctx = withOCR(ctx, engine)
	switch c.mode {
	case "run":
		options, startupReport, err := c.prepareRun(ctx, stdout)
		if err != nil {
			return err
		}
		if err := c.preflight(); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if startupReport != nil {
			options.ancientPlan, err = c.export.writeAncientPlan(ctx, startupReport, stdout)
			if err != nil {
				return err
			}
		}
		return runBot(ctx, options, c.duration, c.stats)
	case "shot", "click":
		return c.oneShot(ctx, stdout)
	case "ancients-plan":
		plan, err := c.export.allocation().Read(ctx, c.inputs.save)
		if err != nil {
			return err
		}
		return plan.Write(ctx, c.export.planOutput, stdout)
	case "relics-plan":
		return previewRelics(ctx, c.inputs.save, stdout)
	default:
		return c.preview(ctx, stdout)
	}
}

func (c command) preview(ctx context.Context, stdout io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	switch c.mode {
	case "achievements-plan":
		return previewAchievements(ctx, c.inputs.save, c.goals, c.output, stdout)
	case "timelapse-plan":
		build := ancientcalc.BuildOptions{Mode: ancientcalc.HybridBuild, Reserve: c.export.reserve, SkillRate: c.export.skillRate, Beyond8k: c.export.beyond8k}
		return previewTimelapse(ctx, c.inputs, c.output, stdout, build, c.activeZonesPerHour)
	case "transcension-plan":
		if c.inputs.screenshot != "" {
			return previewOutsiders(ctx, c.inputs.save, c.inputs.screenshot, c.output, stdout)
		}
		return previewTranscension(ctx, c.inputs.save, c.output, stdout)
	default:
		return fmt.Errorf("unknown mode %q", c.mode)
	}
}

func (c command) preflight() error {
	robotgo.Scale = false
	if c.mode == "click" && !c.run.windowed {
		return nil
	}
	if err := capturePreflight(); err != nil {
		return err
	}
	if c.run.windowed {
		return windowedPreflight()
	}
	return nil
}

func (c command) oneShot(ctx context.Context, stdout io.Writer) error {
	if err := c.preflight(); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "starting %s in %s; focus the game now\n", c.mode, c.delay)
	if err := waitInput(ctx, c.delay); err != nil {
		return err
	}
	point := c.run.monsterPoint
	if c.mode == "click" && !c.run.windowed {
		return clickAt(ctx, point.X, point.Y)
	}
	capture := screenCapture{windowed: c.run.windowed}
	defer capture.close()
	err := captureOnce(ctx, capture.capture, c.mode, c.output, point, func(geometry viewportGeometry, point image.Point) error {
		return bindViewportInput(ctx, heroInput{}, geometry).click(point)
	})
	if err == nil && c.mode == "shot" {
		fmt.Fprintln(stdout, "saved", c.output)
	}
	return err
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
	return saveImage(path, img)
}

func saveImage(path string, img image.Image) error {
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		return fmt.Errorf("encode screenshot: %w", err)
	}
	return writeScreenshot(path, data.Bytes())
}

func writeScreenshot(path string, data []byte) error {
	if err := rubybudget.CheckOutput(path); err != nil {
		return err
	}
	if dir, _ := filepath.Split(path); dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("create screenshot directory: %w", err)
		}
	}
	if err := rubybudget.CheckOutput(path); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("write screenshot: %w", err)
	}
	return nil
}
