package bot

import (
	"fmt"
	"image"
	"time"
)

// Purchases and navigation take priority; otherwise active progression can earn gold.
func (p *gamePipeline) monsterAssistReady() bool {
	if !p.options.heroes && !p.options.progression || p.startupCheck || p.startup == startupSave ||
		!bootstrapHeroes(p.frame.context) || !gameScreenVisible(p.frame.context) ||
		p.export.requested || p.export.active || p.ancient.active || p.ascension.active ||
		p.relic.active || p.gild.active || p.gildMoving || p.mercenary.active ||
		p.prestige.exclusive() || p.hero.pending != nil || p.clickers.pending != nil {
		return false
	}
	for kind := range p.queue {
		if kind != clickMonster && kind != collectFish && kind != parkPointer {
			return false
		}
	}
	return true
}

func monsterCenter(b image.Rectangle) image.Point {
	return b.Min.Add(image.Pt(b.Dx()*3/4, b.Dy()/2))
}

func (p *gamePipeline) planMonsterAssist(now time.Time) {
	if now.Before(p.nextMonster) || !p.options.monster && !p.monsterAssistReady() {
		return
	}
	point, interval := p.options.monsterPoint, p.options.clickInterval
	if !p.options.monster {
		b := p.frame.context.bounds
		point, interval = monsterCenter(b), 100*time.Millisecond
	}
	p.enqueue(gameAction{kind: clickMonster, frame: p.frame, point: point}, now)
	p.nextMonster = now.Add(interval)
}

func (p *gamePipeline) acceptSkillRead(out observation, now time.Time) {
	pending := p.skill.pending
	p.skill.observeFrame(out.skills, out.frame.id, out.frame.generation, now)
	if pending != nil && p.skill.pending == nil && p.skill.retryAt[pending.key-1].After(now) && out.frame.image != nil {
		path := fmt.Sprintf("artifacts/skill-%d-unconfirmed.png", pending.key)
		p.diagnostics.screenshot(path, out.frame.image)
	}
	if p.options.progression && !(p.options.ascension && p.ascension.firstRun) && p.progression.pending == nil {
		p.scheduleProgressionRead(now, p.progressionJobs, analysisJob{frame: out.frame, skills: out.skills}, 2*time.Second)
	}
}

func (p *gamePipeline) acceptProgressionRead(out observation, now time.Time) {
	if out.err != nil {
		p.ascension.invalidate()
		p.progression.invalidateCombat()
		p.progression.wantAction = false
		delete(p.queue, enableProgression)
		delay := p.readRetryDelay(out)
		p.nextProgression = now.Add(delay)
		fmt.Printf("progression numbers unreadable: %v; retrying in %s\n", out.err, delay)
		return
	}
	out.progression.observedAt = out.frame.at
	p.metrics.returnRate.observe(out.progression)
	if out.progression.Known && out.progression.Zone == 1 && p.progression.lastZone > 2 {
		p.save = saveSnapshot{}
		p.ascension.firstRun = false
		p.skill.reset()
	}
	p.state[progressionAnalysis] = out
	if out.progression.Known && out.progression.Zone > p.save.highestZone {
		p.save.rewardDirty = true
		p.save.highestZone = out.progression.Zone
	}
	p.progression.observeFrame(out.progression, out.frame.id, now)
	if p.options.ascension && (p.startup == noStartup || p.ascension.firstRun) && out.frame.context.heroes {
		p.ascension.observeProgress(out.progression, p.progression.wallZone, now, p.progression.wallFullCombat)
	}
	if !p.progression.wantAction {
		delete(p.queue, enableProgression)
	}
}
