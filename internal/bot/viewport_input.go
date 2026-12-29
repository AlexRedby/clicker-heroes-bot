package bot

import (
	"context"
	"fmt"
	"image"
	"time"

	"github.com/go-vgo/robotgo"
)

// Each transaction gets closures bound to its immutable frame, never the latest capture.
func bindViewportInput(ctx context.Context, base heroInput, g viewportGeometry) heroInput {
	return bindNativeInput(ctx, base, g, readNativeScene)
}

func bindNativeInput(ctx context.Context, base heroInput, g viewportGeometry, current func() (nativeScene, error)) heroInput {
	valid := g.valid()
	primary := g.Scene.Window == ""
	guard := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !valid {
			return errInputContext
		}
		scene, err := current()
		if err != nil || scene != g.Scene {
			return errInputContext
		}
		return ctx.Err()
	}
	visible := func(p image.Point) bool {
		return p.In(g.Scene.Bounds) && (primary || nativeTargetVisible(g.Scene, p))
	}
	argument := func(p image.Point) (image.Point, error) {
		if err := guard(); err != nil {
			return image.Point{}, err
		}
		desktop, err := g.point(p)
		if err != nil {
			return image.Point{}, err
		}
		if !visible(desktop) {
			return image.Point{}, fmt.Errorf("%w: game window does not cover target %v", errInputContext, p)
		}
		return nativeMouseArgument(desktop)
	}
	move := func(p image.Point) error {
		target, err := argument(p)
		if err != nil {
			return err
		}
		robotgo.Move(target.X, target.Y)
		return nil
	}
	verify := func(p image.Point) error {
		if _, err := argument(p); err != nil {
			return err
		}
		want, err := g.point(p)
		if err != nil {
			return err
		}
		actual, err := nativeMousePosition()
		if err != nil {
			return err
		}
		if absDiff(actual.X, want.X) > 1 || absDiff(actual.Y, want.Y) > 1 {
			return fmt.Errorf("%w: native cursor %v did not reach %v", errInputContext, actual, want)
		}
		if actual != want && !visible(actual) {
			return fmt.Errorf("%w: game window does not cover cursor at %v", errInputContext, actual)
		}
		return nil
	}
	settle := func(p image.Point, delay time.Duration) error {
		if err := move(p); err != nil {
			return err
		}
		if err := waitInput(ctx, delay); err != nil {
			return err
		}
		return verify(p)
	}
	base.bind = nil
	base.move = move
	base.click = func(p image.Point) error {
		if err := settle(p, 50*time.Millisecond); err != nil {
			return err
		}
		return clickLeft(ctx, func(args ...interface{}) error {
			if len(args) > 1 && args[1] == "down" {
				if err := verify(p); err != nil {
					return err
				}
				if err := ctx.Err(); err != nil {
					return err
				}
			}
			return robotgo.Toggle(args...)
		})
	}
	base.monsterClick = base.click
	if primary {
		// Keep the short monster-click cadence of the full-screen mode.
		base.monsterClick = func(p image.Point) error {
			if err := settle(p, 50*time.Millisecond); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			return robotgo.Click("left")
		}
	}
	base.scroll = func(p image.Point, direction int) error {
		if err := settle(p, 50*time.Millisecond); err != nil {
			return err
		}
		if err := guard(); err != nil {
			return err
		}
		robotgo.Scroll(0, -direction, 150)
		return guard()
	}
	base.drag = func(from, to image.Point) error {
		return runNativeDrag(ctx, from, to, robotDragInput(move, argument, verify, guard))
	}
	keyTap, keyToggle, typeText := base.keyTap, base.keyToggle, base.typeText
	base.keyTap = func(key string) error {
		if err := guard(); err != nil {
			return err
		}
		return keyTap(key)
	}
	base.keyToggle = func(key, state string) error {
		// Releases must survive lost focus/cancellation so no held input is stranded.
		if state != "up" {
			if err := guard(); err != nil {
				return err
			}
		}
		return keyToggle(key, state)
	}
	base.typeText = func(text string) error {
		if err := guard(); err != nil {
			return err
		}
		return typeText(text)
	}
	return base
}
