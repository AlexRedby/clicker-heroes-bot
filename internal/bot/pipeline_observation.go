package bot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"time"
)

func (p *gamePipeline) accept(ctx context.Context, out observation, now time.Time) error {
	if p.metrics != nil && !out.finishedAt.IsZero() {
		p.metrics.analyzers[out.kind].delivery.Record(now.Sub(out.finishedAt))
	}
	if !p.reads.finish(&out, p.generation, p.layout) {
		p.metrics.drop()
		return nil
	}
	var file *exportFile
	accepted, err := p.controls.runClick(ctx, out.frame.generation, func() error {
		if out.kind == exportAnalysis {
			var err error
			file, err = p.applyExport(ctx, out, now)
			return err
		}
		return p.applyObservation(ctx, out, now)
	})
	if !accepted {
		p.metrics.drop()
	} else if err == nil && file != nil {
		// File verification must not delay F8 or hold the input mutex.
		file.cleanup(ctx)
	}
	return err
}

// Dedicated controllers validate their own receipts, including reads tied
// to the previous screen. Panel observations share the checks below.
func (p *gamePipeline) applyObservation(ctx context.Context, out observation, now time.Time) error {
	switch out.kind {
	case quickOfferAnalysis:
		p.acceptQuickOffer(out, now)
		return nil
	case timelapseAnalysis:
		if out.forecast == nil && p.waitingForTimelapseOffer() {
			p.acceptTimelapseOffer(out, now)
		} else {
			p.acceptTimelapseForecast(out, now)
		}
		return nil
	case gildRedistributionAnalysis:
		p.acceptGildMove(out)
		return nil
	case transcensionAnalysis:
		p.acceptPrestigeFrame(out)
		return nil
	case autoClickerAnalysis:
		p.acceptClickerPool(out, now)
		return nil
	case fishAnalysis:
		if !gameScreenVisible(out.frame.context) {
			return nil
		}
	}

	if p.exportOwnsUI() && !p.readDuringExport(out.kind) {
		p.metrics.drop()
		return nil
	}
	if out.kind == relicAnalysis {
		p.acceptRelicRead(out, now)
		return nil
	}
	if !p.observationCurrent(out) {
		p.metrics.drop()
		return nil
	}
	switch out.kind {
	case ancientAnalysis:
		p.ancient.observe(out.ancient, out.err, now)
		if p.ancient.finished {
			fmt.Println("Ancient batch finished on Heroes; continuing automation")
		}
	case ascensionAnalysis:
		p.acceptAscension(out, now)
	case outsiderAnalysis:
		p.acceptOutsiderRead(ctx, out)
	default:
		return p.applyGameplayRead(ctx, out, now)
	}
	return nil
}

func (p *gamePipeline) readDuringExport(kind analysisKind) bool {
	c := p.frame.context
	return kind == fishAnalysis || kind == mercenaryAnalysis && c.mercenaryDialog || kind == ascensionAnalysis && c.relicJunk
}

func (p *gamePipeline) observationCurrent(out observation) bool {
	f, kind := out.frame, out.kind
	last := &p.reads.latest[kind]
	// A numeric read can complete after the quick mode check on the same frame.
	moreDetail := kind == progressionAnalysis && last.modeOnly && !out.modeOnly
	if f.id < last.frame.id || f.id == last.frame.id && !moreDetail {
		return false
	}
	c := p.frame.context
	if kind == fishAnalysis {
		// The target follows the viewport across tabs and a Save focus handoff.
		sameWindow := f.context.window == c.window ||
			p.export.active && f.context.window == p.export.window && c.window == "!outside-game"
		return sameWindow && f.context.bounds == c.bounds && f.context.geometry == c.geometry
	}
	if p.relic.active || f.layout != p.layout || c.modal != noGiftModal || p.gild.active {
		return false
	}
	if kind == ancientAnalysis {
		return true
	}
	if c.ancientDialog || p.ancient.active {
		return false
	}
	return kind == ascensionAnalysis || !c.ascension && !p.ascension.active
}

// A timeout may be transient CPU contention. Retry once on a newer frame.
// A successful observation or a layout reset clears the previous error.
func (p *gamePipeline) readRetryDelay(out observation) time.Duration {
	previous := p.reads.latest[out.kind].err
	p.reads.invalidate(out.kind, max(p.frame.id, out.frame.id)+1)
	p.reads.latest[out.kind].err = out.err
	if previous == nil && errors.Is(out.err, context.DeadlineExceeded) {
		return 2 * time.Second
	}
	return 30 * time.Second
}

func (p *gamePipeline) applyGameplayRead(ctx context.Context, out observation, now time.Time) error {
	if out.err != nil && ctx.Err() != nil {
		return nil
	}
	switch out.kind {
	case heroAnalysis:
		p.acceptHeroRead(out, now)
	case mercenaryAnalysis:
		p.acceptMercenaryRead(out, now)
	case progressionAnalysis:
		p.acceptProgressionRead(out, now)
	case fishAnalysis, skillAnalysis:
		if out.err != nil {
			return out.err
		}
		p.reads.latest[out.kind] = out
		if out.kind == fishAnalysis {
			p.observePickups(out)
		} else {
			p.acceptSkillRead(out, now)
		}
	}
	return nil
}

func (p *gamePipeline) observePickups(out observation) {
	if p.fishTarget == nil && p.fish.shouldClick(out.point, out.found) {
		point := out.point
		p.fishTarget = &point
		if p.metrics != nil {
			p.metrics.response.fishSource = out.frame.at
		}
	}
	if p.baubleTarget == nil {
		if out.bauble == nil {
			p.bauble.shouldClick(image.Point{}, false)
		} else if p.bauble.shouldClick(*out.bauble, true) {
			p.baubleTarget = out.bauble
		}
	}
}

func (p *gamePipeline) acceptMercenaryRead(out observation, now time.Time) {
	if out.err != nil {
		out.mercenary = mercenaryObservation{frame: out.frame, selected: -1}
		fmt.Printf("mercenary panel unreadable: %v\n", out.err)
	}
	p.reads.latest[mercenaryAnalysis] = out
	c := out.frame.context
	if out.err == nil && p.save.mercenaryWindow != "" && p.save.mercenaryWindow == c.window {
		if c.mercenaries && !c.questDialog && !c.mercenaryDialog && out.mercenary.readable {
			p.save.mercenaryWindow = ""
		} else if c.heroes && !out.mercenary.notify {
			out.mercenary.inspect = mercenaryIdleTab(out.frame.image)
		}
	}
	p.mercenary.observe(out.mercenary, now)
	delete(p.queue, handleMercenary)
}

func (p *gamePipeline) acceptOutsiderRead(ctx context.Context, out observation) {
	if !out.frame.context.outsiders || !p.frame.context.outsiders {
		p.metrics.drop()
		return
	}
	if ctx.Err() != nil {
		return
	}
	if out.err == nil && out.outsiderPlan.SaveHash != p.outsiderSaveHash() {
		p.metrics.drop()
		p.nextOutsider = time.Time{}
		return
	}
	message := out.outsider.String()
	if out.err != nil {
		out.outsider = outsiderObservation{frame: out.frame}
		out.outsiderPlan = outsiderAdvice{}
		message = fmt.Sprintf("Outsiders: unreadable: %v", out.err)
	} else {
		message += "\n" + out.outsiderPlan.String()
	}
	p.reads.latest[out.kind] = out
	if message != p.outsiderMessage {
		fmt.Println(message)
		p.outsiderMessage = message
	}
}
