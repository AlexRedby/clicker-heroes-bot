package bot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"time"
)

var errInputContext = errors.New("input context changed")

func (p *gamePipeline) execute(ctx context.Context, a gameAction) (bool, error) {
	input := p.input
	geometry := a.frame.context.geometry
	primary := !p.options.windowed && geometry.Scene.Display != 0
	focusChanged := func() bool {
		return p.readers.window != nil && p.readers.window() != a.frame.context.window
	}
	if input.bind != nil && !a.restoresFocus() {
		input = input.bind(geometry)
	} else if primary && !a.restoresFocus() {
		// Recheck before each gesture, including a combined Collect and Start Quest.
		input = bindNativeInput(ctx, input, geometry, func() (nativeScene, error) {
			if focusChanged() {
				return nativeScene{}, errInputContext
			}
			return primaryDisplayScene()
		})
	}
	acted, err := p.controls.runClick(ctx, a.frame.generation, func() error {
		if !a.restoresFocus() && focusChanged() {
			return errInputContext
		}
		if err := p.prepareInput(a); err != nil {
			return err
		}
		if scroll, ok := listScrollAction(a); ok {
			return scrollList(ctx, input, scroll)
		}
		if a.kind == handleGildRedistribution {
			err := executeGildRedistribution(ctx, input, a.gildMove)
			if err != nil {
				// Mouse-down may have reached the game even on error.
				p.gildMove.submitted(a.gildMove, time.Now(), err)
			}
			return err
		}
		if a.kind == navigateGame && a.navigation == navigationFocus {
			return input.focus(p.navigation.window)
		}
		return a.sendGesture(ctx, input)
	})
	if errors.Is(err, errInputContext) {
		if p.options.windowed || primary {
			return false, err
		}
		return false, nil
	}
	return acted, err
}

// These checks and any reservation must run under the same pause guard as
// the gesture. A queued command alone is never permission to confirm a dialog.
func (p *gamePipeline) prepareInput(a gameAction) error {
	switch a.kind {
	case inspectTimelapseOffer:
		if !p.timelapseOfferActionCurrent(a, time.Now()) {
			return errInputContext
		}
		return nil
	case collectPresents:
		if !p.presentActionCurrent(a) {
			return errInputContext
		}
		return nil
	}

	current, before := p.frame.context, a.frame.context
	if current.modal == clickmasPresentModal || before.modal == clickmasPresentModal {
		return errInputContext
	}
	if current.overlayOpen() || before.overlayOpen() {
		if a.kind != navigateGame || a.navigation != navigationOverlay || !p.navigationStable(a) {
			return errInputContext
		}
	}
	if current.transcension && a.kind != handleTranscension && (a.kind != navigateGame || a.navigation != navigationTranscension) {
		return errInputContext
	}

	switch a.kind {
	case clickTree, collectFish:
		if a.kind == clickTree && (!p.treeActive || a.frame.id != p.frame.id) {
			return errInputContext
		}
		if !gameScreenVisible(current) || before != current {
			return errInputContext
		}
	case handleRelic:
		if !relicActionStable(a, p.frame) {
			return errInputContext
		}
	case handleAscension:
		if !p.ascension.canSend(a.ascension, time.Now()) {
			return errInputContext
		}
	case handleGildRedistribution:
		if !p.gildMoveActionStable(a) {
			return errInputContext
		}
	case handleTranscension:
		if !p.prestigeActionStable(a, time.Now()) {
			return errInputContext
		}
		return p.prestige.controller.Reserve(time.Now(), a.prestige)
	case handleSummon:
		if !p.summonActionStable(a, time.Now()) {
			return errInputContext
		}
		return p.prestige.summon.Reserve(time.Now(), a.summon)
	case handleExport:
		if a.export.step == exportSave {
			files, err := snapshotExports(p.options.export.dir)
			if err != nil {
				return err
			}
			a.export.before = files
		}
	}
	return nil
}

// Device operations use only the authorized action and its bound input.
func (a gameAction) sendGesture(ctx context.Context, input heroInput) error {
	switch a.kind {
	case handleExport:
		if a.export.step == exportRestoreGame {
			return input.focus(a.export.window)
		}
		return input.click(a.point)
	case handleRelic:
		return a.sendRelicGesture(ctx, input)
	case handleAncient:
		switch a.ancient.step {
		case openAncientQuantity:
			return clickAncientCustom(ctx, input, a.point)
		case fillAncientQuantity:
			if err := input.click(a.point); err != nil {
				return err
			}
			return fillAncientCustom(ctx, input, a.ancient.quantity)
		}
		if err := input.click(a.point); err != nil {
			return err
		}
	case handleMercenary:
		if err := input.click(a.point); err != nil {
			return err
		}
		switch a.mercenary.step {
		case confirmMercenaryRecovery:
			// A lost focus during pointer parking must never replay Yes.
			return nil
		case claimAndOpenMercenaryQuest:
			// Collect becomes Start Quest in place after release settling.
			if err := input.click(a.point); err != nil {
				return err
			}
		}
	case placeOwnedClicker:
		if err := placeAutoClicker(ctx, input, a.clicker); err != nil {
			return err
		}
	case clickMonster, clickTree:
		return input.monsterClick(a.point)
	case collectFish, collectGilds, handleAscension, visitHeroes, inspectTimelapseOffer,
		collectPresents, navigateGame, handleTranscension, handleSummon:
		return input.click(a.point)
	case castSkill:
		return holdGameKey(ctx, input, fmt.Sprint(a.key))
	case enableProgression:
		return holdGameKey(ctx, input, "a")
	case selectQuantity:
		return input.keyTap("t")
	case parkPointer:
		return input.move(a.point)
	case buyHeroUpgrades:
		if err := clickHeroUpgrades(ctx, input, a.point); err != nil {
			return err
		}
	case buyHero:
		key := ""
		if a.hero.owned {
			key = "q"
		}
		if err := clickHeroModified(ctx, input, a.point, key); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown game action %d", a.kind)
	}
	return input.move(parkPoint(a.frame.context.bounds))
}

func (a gameAction) sendRelicGesture(ctx context.Context, input heroInput) error {
	switch a.relic.step {
	case relicAcknowledge, relicReturn:
		if err := input.move(parkPoint(a.frame.context.bounds)); err != nil {
			return err
		}
		if err := waitInput(ctx, 100*time.Millisecond); err != nil {
			return err
		}
		if a.relic.step == relicReturn {
			return input.click(a.point)
		}
		return input.move(a.point)
	case relicHover, relicPark:
		return input.move(a.point)
	case relicEquip:
		if err := input.drag(a.point, a.target); err != nil {
			return err
		}
		return input.move(parkPoint(a.frame.context.bounds))
	default:
		return input.click(a.point)
	}
}

func parkPoint(bounds image.Rectangle) image.Point {
	return bounds.Min.Add(image.Pt(bounds.Dx()*85/100, bounds.Dy()/2))
}

// All mouse and keyboard gestures share a single worker. The coordinator
// cannot dispatch a second action until it receives this one's result.
func (p *gamePipeline) runInput(ctx context.Context, actions <-chan gameAction, results chan<- actionResult) {
	for {
		select {
		case <-ctx.Done():
			return
		case action := <-actions:
			start := time.Now()
			acted, err := p.execute(ctx, action)
			// A completed gesture remains a measurement even if F8 revokes
			// the receipt or the coordinator stops before reading it.
			completed := acted && err == nil
			if p.metrics != nil {
				p.metrics.recordInput(&action, start, time.Now(), completed)
			}
			if completed {
				p.actions++
			}
			select {
			case results <- actionResult{action: action, acted: acted, err: err}:
			case <-ctx.Done():
				return
			}
		}
	}
}
