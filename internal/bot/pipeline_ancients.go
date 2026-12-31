package bot

import (
	"fmt"
	"time"
)

// The wallet may have changed through manual purchases or Quick Ascension.
// Only an unstarted batch can be replanned. Started batches use interrupt().
func (p *gamePipeline) invalidatePendingAncients() {
	a := &p.ancient
	if p.frame.id == 0 || a.plan == nil || len(a.plan.Rows) == 0 || a.started || a.finished || a.blocked {
		return
	}
	delete(p.queue, handleAncient)
	p.ancient = ancientPlanner{refresh: p.options.export != nil, quickCredit: a.quickCredit}
	p.save.rewardDirty = true
	if !p.ancient.refresh {
		fmt.Println("Ancient plan discarded after interruption, restart with a fresh -ancients-save")
		return
	}
	fmt.Println("Ancient plan expired, refreshing before purchases")
}

// Refresh untouched rows, but never replay a partially submitted batch.
func (p *gamePipeline) interruptAncientAllocation() {
	p.invalidatePendingAncients()
	p.ancient.interrupt()
}

func (p *gamePipeline) planAncients(now time.Time) bool {
	if p.prestige.holdAncients() {
		return false
	}
	if p.frame.context.ancientDialog && !p.ancient.active {
		return true
	}
	if p.ancient.refresh {
		// Defer until hero setup and any other export have handed back the UI.
		c := p.frame.context
		if !c.known || !c.heroes && !c.ancients || p.mercenary.active || p.relic.active || p.ascension.active {
			return false
		}
		p.ancient.refresh = false
		reason := "updated Hero Souls allocation"
		if p.ancient.quickCredit != nil {
			reason = "verify Quick Ascension run and Hero Souls before Ancient purchases"
		}
		p.export.request(exportAllocationRefresh, reason)
		return p.planExport(now)
	}
	if p.ancient.plan == nil || p.ancient.finished {
		return false
	}
	if p.ancient.blocked {
		return false // A stopped purchase batch cannot block free gameplay.
	}
	if !p.ancient.deadline.IsZero() && now.After(p.ancient.deadline) {
		p.ancient.fail("confirmation timed out after 20s")
		return p.planNavigation(now)
	}
	if action, ok := p.ancient.action(p.frame, now); ok {
		p.enqueue(action, now)
	}
	return !p.ancient.blocked
}

func (p *gamePipeline) ancientActionSent(a gameAction, now time.Time) {
	if a.ancient.step == confirmAncientQuantity {
		p.save.rewardDirty, p.save.relicsDirty = true, true
		// Ancient spending invalidates the saved gild-transfer wallet.
		if p.gildMove.active {
			p.gildMove.interrupt()
		}
		p.gildRefreshDue = now
	}
	p.ancient.sent(a, now)
	p.invalidateReads(ancientAnalysis)
	clear(p.queue)
	p.reads.latest = [analysisCount]observation{fishAnalysis: p.reads.latest[fishAnalysis]}
	p.hero.interrupt()
	p.skill.interrupt()
	p.mercenary.interrupt()
	p.progression.pending = nil
	p.progression.wantAction = false
}
