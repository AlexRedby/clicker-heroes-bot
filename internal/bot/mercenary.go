package bot

import (
	"fmt"
	"image"
	"time"

	"clicker-heroes-bot/internal/achievementgoal"
	"clicker-heroes-bot/internal/pixels"
)

type mercenaryQuest struct {
	reward   string
	duration time.Duration
	point    image.Point
}

type mercenaryObservation struct {
	frame                   gameFrame
	notify, inspect         bool
	collect, start, running []image.Point
	vacancy, clippedHire    bool
	recruiting              bool
	recruitReward           image.Point
	dead                    []image.Point
	deadCards               []mercenaryDeadCard
	recovery                *mercenaryRecoveryPrompt
	thumb                   image.Point
	thumbFound, top, bottom bool
	quests                  []mercenaryQuest
	selected                int
	okay                    image.Point
	readable                bool
}

type mercenaryStep uint8

const (
	openMercenaries mercenaryStep = iota
	claimMercenaryReward
	openMercenaryQuest
	selectMercenaryQuest
	confirmMercenaryQuest
	closeMercenaryQuest
	scrollMercenariesTop
	scrollMercenariesBottom
	returnToHeroes
	claimAndOpenMercenaryQuest
	openMercenaryRecovery
	confirmMercenaryRecovery
	cancelMercenaryRecovery
)

type mercenaryCommand struct {
	inspect  bool
	step     mercenaryStep
	quest    int
	offer    mercenaryQuest
	recruit  bool
	recovery mercenaryRecoveryMethod
}

type mercenaryAttempt struct {
	action   gameAction
	until    time.Time
	recovery *mercenaryRecoveryPrompt
}

type mercenaryPlanner struct {
	latest              mercenaryObservation
	roster              *mercenaryObservation
	tabConfirmed        bool
	pending             *mercenaryAttempt
	nextScan            time.Time
	unreadableUntil     time.Time
	contextUntil        time.Time
	active              bool
	returnHeroes        bool
	topVisited          bool
	bottomVisited       bool
	scrollRetried       bool
	aborting            bool
	collectOnly         bool
	vacancy, recruiting bool
	recruitClaimed      bool
	questRow            image.Point
	choice              *mercenaryAttempt
	questPriority       achievementgoal.QuestPriority
	deathLogged         bool
	recoveryRow         *mercenaryDeadCard
	recoveryMethod      mercenaryRecoveryMethod
	recoverySubmitted   bool
}

func mercenaryQuestRank(q mercenaryQuest) int {
	// Free recruitment restores a vacant roster slot; never click paid Hire.
	if q.reward == "recruitment" && q.duration > 0 && q.duration <= 8*time.Hour {
		return 0
	}
	if q.reward == "rubies" {
		for i, d := range []time.Duration{4 * time.Hour, 2 * time.Hour, time.Hour, 30 * time.Minute, 15 * time.Minute, 8 * time.Hour, 5 * time.Minute} {
			if q.duration == d {
				return 1 + i
			}
		}
		if q.duration == 24*time.Hour {
			return 300
		}
		if q.duration == 48*time.Hour {
			return 2000
		}
		return -1
	}
	switch q.reward {
	case "gold", "hero souls", "relics", "skills":
		minutes := int(q.duration / time.Minute)
		if q.duration < 5*time.Minute || q.duration > 48*time.Hour {
			return -1
		}
		if q.duration <= 4*time.Hour {
			return 10 + minutes
		}
		if q.duration <= 24*time.Hour {
			return 400 + minutes
		}
		return 3000 + minutes
	}
	return -1
}

func chooseMercenaryQuest(quests []mercenaryQuest) int {
	return chooseMercenaryQuestForGoal(quests, achievementgoal.QuestPriority{}, true)
}

func chooseMercenaryQuestForGoal(quests []mercenaryQuest, priority achievementgoal.QuestPriority, allowRecruit bool) int {
	// Keep recruitment first, then shortest matching goals, then ordinary ranking.
	best, group, rank := -1, 3, int(^uint(0)>>1)
	for i, q := range quests {
		r := mercenaryQuestRank(q)
		if r < 0 || r == 0 && !allowRecruit {
			continue
		}
		g := 2
		if r == 0 {
			g = 0
		} else if priority.Matches(q.reward, q.duration) {
			g = 1
		}
		better := r < rank
		if g == 1 && group == 1 && q.duration != quests[best].duration {
			better = q.duration < quests[best].duration
		}
		if g < group || g == group && better {
			best, group, rank = i, g, r
		}
	}
	return best
}

func (p *mercenaryPlanner) interrupt() {
	*p = mercenaryPlanner{}
}

func (p *mercenaryPlanner) expects(c gameContext, now time.Time) bool {
	if c.known {
		p.contextUntil = time.Time{}
	}
	if p.pending != nil && c == p.pending.action.frame.context {
		// A delayed or missed input may leave the original screen visible.
		return true
	}
	if !c.known && c.modal == noGiftModal && (p.active || p.pending != nil) {
		// A transient HUD miss during an input must not restart the roster sweep.
		if p.contextUntil.IsZero() {
			p.contextUntil = now.Add(5 * time.Second)
		}
		return now.Before(p.contextUntil)
	}
	if p.pending == nil {
		return p.active && c.known && c.mercenaries && !c.questDialog && !c.mercenaryDialog
	}
	switch p.pending.action.mercenary.step {
	case openMercenaries, claimMercenaryReward, selectMercenaryQuest, confirmMercenaryQuest, closeMercenaryQuest, scrollMercenariesTop, scrollMercenariesBottom:
		return c.known && c.mercenaries && !c.questDialog && !c.mercenaryDialog
	case openMercenaryRecovery:
		return c.known && c.mercenaryDialog
	case confirmMercenaryRecovery, cancelMercenaryRecovery:
		return c.known && c.mercenaries && !c.questDialog && !c.mercenaryDialog
	case openMercenaryQuest, claimAndOpenMercenaryQuest:
		return c.known && c.questDialog
	case returnToHeroes:
		return c.known && c.heroes
	}
	return false
}

func (p *mercenaryPlanner) observe(o mercenaryObservation, now time.Time) {
	// A captured closure carries no row data. Its asynchronous readable result
	// may arrive with the same frame ID and must replace that placeholder.
	if o.frame.id < p.latest.frame.id || (o.frame.id == p.latest.frame.id && (!o.readable || p.latest.readable)) {
		return
	}
	if p.pending != nil {
		a := p.pending.action
		if o.frame.id <= a.frame.id {
			return
		}
		confirmed := false
		mainRoster := o.frame.context.mercenaries && !o.frame.context.questDialog && !o.frame.context.mercenaryDialog
		switch a.mercenary.step {
		case openMercenaries:
			confirmed = mainRoster
		case claimMercenaryReward:
			confirmed = mainRoster && (!a.mercenary.recruit || o.readable && o.recruitReward == (image.Point{}))
		case openMercenaryQuest, claimAndOpenMercenaryQuest:
			confirmed = o.frame.context.questDialog
		case selectMercenaryQuest:
			confirmed = mainRoster || o.frame.context.questDialog && o.readable && o.selected >= 0
		case confirmMercenaryQuest, closeMercenaryQuest:
			confirmed = mainRoster
		case openMercenaryRecovery:
			confirmed = o.frame.context.mercenaryDialog && o.recovery != nil && o.recovery.method == a.mercenary.recovery
		case confirmMercenaryRecovery, cancelMercenaryRecovery:
			confirmed = mainRoster
		case scrollMercenariesTop:
			confirmed = o.readable && o.top
		case scrollMercenariesBottom:
			confirmed = o.readable && o.bottom
		case returnToHeroes:
			confirmed = o.frame.context.heroes
		}
		if !confirmed && now.Before(p.pending.until) {
			return
		}
		attempt := p.pending
		p.pending = nil
		if !confirmed {
			fmt.Printf("mercenary action %d not confirmed; leaving quests for the next check\n", a.mercenary.step)
			p.aborting = true
			p.collectOnly = false
			// A failed tab change or dialog close must not cause a rapid retry loop.
			switch a.mercenary.step {
			case openMercenaries, closeMercenaryQuest, returnToHeroes, cancelMercenaryRecovery:
				p.active, p.returnHeroes = false, false
				p.nextScan = now.Add(time.Minute)
			}
		} else {
			switch a.mercenary.step {
			case scrollMercenariesTop, scrollMercenariesBottom:
				p.scrollRetried = false
				p.nextScan = now
				if a.mercenary.step == scrollMercenariesTop {
					p.topVisited = true
				} else {
					p.bottomVisited = true
				}
			case returnToHeroes:
				p.scrollRetried = false
				p.active = false
				p.returnHeroes = false
				p.questRow = image.Point{}
				p.roster = nil
				p.vacancy, p.recruiting, p.recruitClaimed = false, false, false
				p.deathLogged = false
				p.recoveryRow = nil
				p.recoverySubmitted = false
				p.nextScan = now.Add(time.Minute)
			case closeMercenaryQuest:
				// Only a confirmed closed quest lets us resume safe reward collection.
				p.collectOnly = p.aborting && p.questRow != (image.Point{})
				p.questRow = image.Point{}
				p.unreadableUntil = time.Time{}
				if p.collectOnly {
					fmt.Println("mercenary quest skipped; collecting remaining rewards before returning to Heroes")
				}
			case selectMercenaryQuest:
				if mainRoster {
					// The dialog closed before our Okay. Do not report a quest.
					p.questRow = image.Point{}
				} else {
					p.choice = attempt
				}
			case confirmMercenaryQuest:
				p.questRow = image.Point{}
				if a.mercenary.recruit {
					p.recruiting = true
				}
				fmt.Println("mercenary quest sent")
			case confirmMercenaryRecovery:
				// Recovery can reorder every row. Only its confirmed closure retires
				// the old click plan; a fresh roster read supplies the new positions.
				p.roster = nil
				p.vacancy = false
				p.topVisited, p.bottomVisited = false, false
				p.recoveryRow = nil
				p.recoverySubmitted = false
			case cancelMercenaryRecovery:
				p.recoveryRow = nil
				p.recoverySubmitted = false
			}
		}
	}
	// Two fresh observations in the same layout reject a transient obstruction.
	previous := p.latest
	age := o.frame.at.Sub(previous.frame.at)
	p.tabConfirmed = o.frame.context.heroes && (o.notify && previous.notify || o.inspect && previous.inspect) &&
		o.frame.context == previous.frame.context && o.frame.layout == previous.frame.layout &&
		o.frame.generation == previous.frame.generation && age >= 0 && age <= 5*time.Second
	if o.readable {
		p.unreadableUntil = time.Time{}
	} else if (o.frame.context.mercenaries || o.frame.context.questDialog) && p.unreadableUntil.IsZero() {
		p.unreadableUntil = now.Add(5 * time.Second)
	}
	// Between visits only the notification flags and their age matter.
	// Keep the full frame for actionable tabs, rosters and dialogs.
	if c := o.frame.context; !p.active && !p.tabConfirmed && c.heroes && !c.mercenaries && gameScreenVisible(c) {
		o.frame.image = nil
	}
	p.latest = o
	if o.readable && len(o.dead) > 0 && !p.deathLogged {
		fmt.Printf("mercenary death detected at %v; checking verified recovery traits and controls\n", o.dead)
		p.deathLogged = true
	}
	if p.roster == nil && o.readable && o.frame.context.mercenaries && !o.frame.context.questDialog && !o.frame.context.mercenaryDialog {
		p.vacancy = p.vacancy || o.vacancy
		p.recruiting = p.recruiting || o.recruiting || o.recruitReward != (image.Point{})
		// Collecting a recruit can reorder the whole roster. Keep the original
		// observation for the final button check instead of replaying its rows.
		if o.recruitReward != (image.Point{}) && !p.recruitClaimed {
			return
		}
		roster := o
		roster.collect = append([]image.Point(nil), o.collect...)
		roster.start = append([]image.Point(nil), o.start...)
		roster.dead = append([]image.Point(nil), o.dead...)
		roster.deadCards = append([]mercenaryDeadCard(nil), o.deadCards...)
		p.roster = &roster
	}
}

// Keep the known click plan current without reading buttons or timers again.
func (p *mercenaryPlanner) captured(frame gameFrame, now time.Time) {
	c := frame.context
	if p.pending != nil && (p.pending.action.mercenary.step == confirmMercenaryRecovery || p.pending.action.mercenary.step == cancelMercenaryRecovery) {
		// Do not acknowledge a roster-changing action using cached row contents.
		o := mercenaryObservation{frame: frame, selected: -1}
		if c.mercenaryDialog {
			o.recovery, o.readable = p.pending.recovery, p.pending.recovery != nil
		}
		p.observe(o, now)
	} else if c.mercenaries && !c.questDialog && !c.mercenaryDialog && p.roster != nil {
		o := *p.roster
		o.frame = frame
		p.observe(o, now)
	} else if p.pending != nil && p.pending.action.mercenary.step == openMercenaries && c.heroes {
		// A missed tab click leaves Heroes visible, with no roster OCR to time it out.
		p.observe(mercenaryObservation{frame: frame}, now)
	} else if p.pending != nil && (p.pending.action.mercenary.step == selectMercenaryQuest || p.pending.action.mercenary.step == confirmMercenaryQuest || p.pending.action.mercenary.step == closeMercenaryQuest || p.pending.action.mercenary.step == returnToHeroes) {
		p.observe(mercenaryObservation{frame: frame, selected: -1}, now)
	}
}

func (p *mercenaryPlanner) needsRead(c gameContext) bool {
	if c.mercenaryDialog {
		if p.pending != nil && (p.pending.action.mercenary.step == confirmMercenaryRecovery || p.pending.action.mercenary.step == cancelMercenaryRecovery) {
			return false
		}
		return p.latest.frame.id == 0 || !p.latest.readable || p.latest.recovery == nil
	}
	if c.questDialog {
		if p.pending != nil && (p.pending.action.mercenary.step == confirmMercenaryQuest || p.pending.action.mercenary.step == closeMercenaryQuest) {
			return false
		}
		return p.latest.frame.id == 0 || !p.latest.readable || !p.latest.frame.context.questDialog
	}
	if c.mercenaries {
		return p.roster == nil && (!p.latest.readable || p.latest.recruitReward == (image.Point{}))
	}
	return p.pending == nil
}

func (attempt *mercenaryAttempt) matchesSelection(o mercenaryObservation, now time.Time) bool {
	if attempt == nil || !now.Before(attempt.until) || o.okay == (image.Point{}) {
		return false
	}
	a := attempt.action
	idx := o.selected
	if idx < 0 || idx >= len(o.quests) || idx != a.mercenary.quest || o.quests[idx] != a.mercenary.offer ||
		a.frame.context != o.frame.context || a.frame.generation != o.frame.generation || a.frame.layout != o.frame.layout || o.frame.id <= a.frame.id || a.frame.image == nil || o.frame.image == nil {
		return false
	}
	// Reward type and duration can stay the same when the amount changes.
	starts := mercenaryQuestStarts(o.frame.image)
	return idx >= len(starts)-mercenaryRegularQuests && idx < len(starts) &&
		len(mercenaryQuestStarts(a.frame.image)) == len(starts) &&
		mercenaryRegionStable(a.frame.image, o.frame.image, mercenaryQuestTextRegion(o.frame.context.bounds, starts[idx]), 170)
}

func (p *mercenaryPlanner) action(now time.Time) (gameAction, bool) {
	o := p.latest
	a := gameAction{kind: handleMercenary, frame: o.frame}
	if p.pending != nil || o.frame.id == 0 || now.Before(p.nextScan) {
		return a, false
	}
	c := o.frame.context
	if !p.active {
		p.recoveryRow = nil
		p.recoverySubmitted = false
		if c.heroes && p.tabConfirmed {
			a.mercenary = mercenaryCommand{step: openMercenaries, inspect: o.inspect}
			a.point = mercenaryPoint(c.bounds, 383, 200)
			return a, true
		}
		if !c.mercenaries {
			return a, false
		}
		// Also service a roster left open by the user or an interrupted run.
		p.active, p.returnHeroes, p.topVisited, p.bottomVisited, p.aborting, p.collectOnly = true, true, false, false, false, false
	}
	if c.mercenaryDialog {
		if o.recovery == nil || !o.recovery.method.canDecline() {
			return a, false
		}
		a.mercenary.recovery = o.recovery.method
		a.mercenary.step, a.point = cancelMercenaryRecovery, o.recovery.no
		if p.recoveryRow != nil && !p.recoverySubmitted && !p.aborting {
			decision := chooseMercenaryRecovery(p.recoveryRow.traits, o.recovery.budget)
			if decision.method == p.recoveryMethod && decision.method == o.recovery.method {
				a.mercenary.step, a.point = confirmMercenaryRecovery, o.recovery.yes
			}
		}
		return a, true
	}
	// Buttons can be briefly unreadable while a reward or tab animates. Wait
	// for a fresh readable frame before abandoning the visit; never click guesses.
	if !o.readable && (!p.aborting || p.collectOnly) && now.Before(p.unreadableUntil) {
		return a, false
	}
	if c.questDialog {
		if !o.readable || p.aborting || p.questRow == (image.Point{}) {
			a.mercenary.step = closeMercenaryQuest
			a.point = mercenaryPoint(c.bounds, 811, 53)
			p.aborting = true
		} else if p.choice != nil || o.selected >= 0 {
			if !p.choice.matchesSelection(o, now) {
				p.aborting = true
				return p.action(now)
			}
			a.mercenary, a.point = p.choice.action.mercenary, o.okay
			a.mercenary.step = confirmMercenaryQuest
		} else if index := chooseMercenaryQuestForGoal(o.quests, p.questPriority, p.vacancy && !p.recruiting); index >= 0 {
			q := o.quests[index]
			a.mercenary = mercenaryCommand{step: selectMercenaryQuest, quest: index, offer: q, recruit: q.reward == "recruitment"}
			a.point = q.point
		} else {
			p.aborting = true
			return p.action(now)
		}
		return a, true
	}
	if !c.mercenaries {
		p.interrupt()
		return a, false
	}
	if !o.readable {
		p.aborting = true
		p.collectOnly = false
	}
	if !p.aborting || p.collectOnly {
		if o.clippedHire && o.thumbFound && o.top && !o.bottom && !p.bottomVisited && !p.recruiting && !p.vacancy {
			// Reveal a clipped footer before assigning all visible workers.
			a.mercenary.step, a.point = scrollMercenariesBottom, o.thumb
			a.target = mercenaryPoint(c.bounds, 458, 964)
			return a, true
		}
		if !p.topVisited && o.thumbFound && !o.top {
			a.mercenary.step, a.point = scrollMercenariesTop, o.thumb
			a.target = mercenaryPoint(c.bounds, 458, 387)
			return a, true
		}
		p.topVisited = true
		if o.recruitReward != (image.Point{}) && !p.recruitClaimed {
			// A new card can shift the list. Never pair this Collect with Start.
			a.mercenary = mercenaryCommand{step: claimMercenaryReward, recruit: true}
			a.point = o.recruitReward
			return a, true
		}
		if len(o.collect) > 0 {
			a.mercenary.step, a.point = claimMercenaryReward, o.collect[0]
			if !p.aborting {
				a.mercenary.step = claimAndOpenMercenaryQuest
			}
			return a, true
		}
		if !p.aborting && len(o.start) > 0 {
			a.mercenary.step, a.point = openMercenaryQuest, o.start[0]
			return a, true
		}
		if !p.aborting {
			for _, card := range o.deadCards {
				// The native extra-life chooser is still unverified. Never open
				// its green control or bury a mercenary with remaining lives.
				if !card.traits.Known || card.traits.ExtraLives > 0 {
					continue
				}
				decision := chooseMercenaryRecovery(card.traits, mercenaryRecoveryBudget{})
				point, method := card.revive, mercenaryRecoveryRubies
				if decision.method == mercenaryRecoveryBury {
					point, method = card.bury, mercenaryRecoveryBury
				} else if decision.method != mercenaryRecoveryInspect {
					continue
				}
				if point != (image.Point{}) {
					if o.frame.image != nil && p.roster != nil && p.roster.frame.image != nil {
						b := c.bounds
						region := image.Rect(b.Min.X+b.Dx()*92/1000, card.row.Y-b.Dy()*40/1000, b.Min.X+b.Dx()*220/1000, card.row.Y+b.Dy()*60/1000)
						if !mercenaryRegionStable(p.roster.frame.image, o.frame.image, region, 170) || mercenaryDeadControl(o.frame.image, card.row, method) != point {
							continue // A changed cached trait/control cannot authorize recovery.
						}
					}
					a.mercenary.step, a.mercenary.recovery, a.point, a.target = openMercenaryRecovery, method, point, card.row
					return a, true
				}
			}
		}
		if o.thumbFound && !o.bottom && !p.bottomVisited {
			a.mercenary.step, a.point = scrollMercenariesBottom, o.thumb
			a.target = mercenaryPoint(c.bounds, 458, 964)
			return a, true
		}
	}
	if p.returnHeroes {
		a.mercenary.step = returnToHeroes
		a.point = mercenaryPoint(c.bounds, 63, 200)
		return a, true
	}
	p.active = false
	p.nextScan = now.Add(time.Minute)
	return a, false
}

func (p *mercenaryPlanner) scrollRejected(now time.Time) {
	p.roster = nil
	p.latest = mercenaryObservation{}
	p.nextScan = now.Add(listScrollSettle)
	if p.scrollRetried {
		p.aborting, p.collectOnly = true, false
		fmt.Println("mercenary scroll interrupted again; returning to Heroes until the next check")
	}
	p.scrollRetried = true
}

func (p *mercenaryPlanner) sent(a gameAction, now time.Time) {
	prompt := p.latest.recovery
	p.choice = nil
	p.latest = mercenaryObservation{}
	p.pending = &mercenaryAttempt{action: a, until: now.Add(5 * time.Second), recovery: prompt}
	p.nextScan = now.Add(200 * time.Millisecond)
	if _, scrolling := listScrollAction(a); scrolling {
		p.nextScan = now.Add(listScrollSettle)
	}
	switch a.mercenary.step {
	case openMercenaries:
		p.active, p.returnHeroes, p.topVisited, p.aborting = true, true, false, false
		p.bottomVisited = false
		p.collectOnly = false
		p.deathLogged = false
		p.recoveryRow = nil
		p.recoverySubmitted = false
		p.roster = nil
	case openMercenaryQuest, claimAndOpenMercenaryQuest:
		p.questRow = a.point
		// Accepted clicks consume the plan; the game applies them without another row read.
		p.consumeRow(a.point)
	case claimMercenaryReward:
		if a.mercenary.recruit {
			p.recruitClaimed = true
			p.vacancy = false
			p.roster = nil
			p.topVisited, p.bottomVisited = false, false
			break
		}
		p.consumeRow(a.point)
	case scrollMercenariesTop, scrollMercenariesBottom:
		p.roster = nil
	case openMercenaryRecovery:
		p.recoveryMethod, p.recoverySubmitted = a.mercenary.recovery, false
		if p.roster != nil {
			for i, card := range p.roster.deadCards {
				if card.row == a.target {
					p.recoveryRow = &card
					// This visit attempts this card once, including after No or a
					// missed input. Ordinary living row plans remain untouched.
					p.roster.deadCards = append(p.roster.deadCards[:i], p.roster.deadCards[i+1:]...)
					break
				}
			}
		}
	case confirmMercenaryRecovery:
		p.recoverySubmitted = true
		fmt.Printf("mercenary recovery confirmed once: method=%d\n", a.mercenary.recovery)
	}
}

func (p *mercenaryPlanner) consumeRow(point image.Point) {
	if p.roster == nil {
		return
	}
	for _, points := range []*[]image.Point{&p.roster.collect, &p.roster.start} {
		for i, row := range *points {
			if absDiff(row.X, point.X) <= 4 && absDiff(row.Y, point.Y) <= 4 {
				*points = append((*points)[:i], (*points)[i+1:]...)
				break
			}
		}
	}
}

func mercenaryPoint(b image.Rectangle, x, y int) image.Point {
	return b.Min.Add(image.Pt(b.Dx()*x/1000, b.Dy()*y/1000))
}

func (cmd mercenaryCommand) scroll() bool {
	return cmd.step == scrollMercenariesTop || cmd.step == scrollMercenariesBottom
}

// Recheck the clickable region against the latest frame. OCR may finish after
// several captures; a user click or popup change must invalidate its decision.
func mercenaryActionStable(a gameAction, current gameFrame) bool {
	if a.frame.context != current.context {
		return false
	}
	if a.mercenary.scroll() {
		// Cached rows can be attached to a newer capture after a manual scroll.
		if current.image == nil {
			return false
		}
		thumb, found, top, bottom := mercenaryScrollbar(current.image)
		return found && !(top && a.mercenary.step == scrollMercenariesTop || bottom && a.mercenary.step == scrollMercenariesBottom) &&
			thumb.X == a.point.X && absDiff(thumb.Y, a.point.Y) <= max(2, current.context.bounds.Dy()/100)
	}
	if a.mercenary.step == openMercenaries {
		// The tab stays fixed while its notification moves between captures.
		return mercenaryNotification(current.image) || a.mercenary.inspect && mercenaryIdleTab(current.image)
	}
	if a.mercenary.step == claimMercenaryReward && a.mercenary.recruit {
		if current.image == nil || !mercenaryRecruitIcon(current.image, a.point) {
			return false
		}
		return mercenaryRegionStable(a.frame.image, current.image, mercenaryButtonRegion(current.context.bounds, a.point.Y), 170)
	}
	if a.mercenary.step == openMercenaryRecovery {
		if current.image == nil || !mercenaryDead(current.image, a.target) || mercenaryDeadControl(current.image, a.target, a.mercenary.recovery) != a.point {
			return false
		}
		b := current.context.bounds
		region := image.Rect(b.Min.X+b.Dx()*92/1000, a.target.Y-b.Dy()*40/1000, b.Min.X+b.Dx()*220/1000, a.target.Y+b.Dy()*60/1000)
		return mercenaryRegionStable(a.frame.image, current.image, region, 170)
	}
	if a.mercenary.step == confirmMercenaryRecovery || a.mercenary.step == cancelMercenaryRecovery {
		prompt := mercenaryRecoveryControls(current.image)
		if !prompt.method.canDecline() || prompt.method != a.mercenary.recovery {
			return false
		}
		target := prompt.no
		if a.mercenary.step == confirmMercenaryRecovery {
			target = prompt.yes
		}
		if a.point != target {
			return false
		}
		b := current.context.bounds
		region := image.Rectangle{Min: mercenaryPoint(b, 318, 416), Max: mercenaryPoint(b, 683, 460)}
		if !mercenaryRegionStable(a.frame.image, current.image, region, 0) {
			return false
		}
		if a.mercenary.step == confirmMercenaryRecovery && a.mercenary.recovery == mercenaryRecoveryRubies {
			region = image.Rectangle{Min: mercenaryPoint(b, 39, 303), Max: mercenaryPoint(b, 145, 334)}
			return mercenaryRegionStable(a.frame.image, current.image, region, 80)
		}
		return true
	}
	if a.mercenary.step != selectMercenaryQuest && a.mercenary.step != confirmMercenaryQuest {
		return true
	}
	if a.frame.image == nil || current.image == nil {
		return false
	}
	b := current.context.bounds
	starts := mercenaryQuestStarts(current.image)
	firstRegular := len(starts) - mercenaryRegularQuests
	index := a.mercenary.quest
	if len(starts) != len(mercenaryQuestStarts(a.frame.image)) || index < firstRegular || index >= len(starts) {
		return false
	}
	// Check the target separately so a small text change cannot be diluted
	// by the other rows. Changes anywhere in the offer can invalidate its rank.
	target := mercenaryQuestTextRegion(b, starts[index])
	if !mercenaryRegionStable(a.frame.image, current.image, target, 170) {
		return false
	}
	if a.mercenary.step == confirmMercenaryQuest {
		for i, start := range starts {
			if mercenaryQuestBright(current.image, start) != (i == index) {
				return false
			}
		}
		point, ok := mercenaryQuestOkayPoint(current.image)
		return ok && a.point == point && mercenaryRegionStable(a.frame.image, current.image, mercenaryOkayRegion(b), 170)
	}
	if !a.point.In(target) {
		return false
	}
	region := image.Rectangle{
		Min: mercenaryQuestTextRegion(b, starts[firstRegular]).Min,
		Max: mercenaryQuestTextRegion(b, starts[len(starts)-1]).Max,
	}
	return mercenaryRegionStable(a.frame.image, current.image, region, 170)
}

func mercenaryRegionStable(before, after image.Image, region image.Rectangle, threshold int) bool {
	if before == nil || after == nil || before.Bounds() != after.Bounds() {
		return false
	}
	b := after.Bounds()
	changed, total := 0, 0
	for y := region.Min.Y; y < region.Max.Y; y += max(1, b.Dy()/500) {
		for x := region.Min.X; x < region.Max.X; x += max(1, b.Dx()/800) {
			r, g, blue := pixels.RGBAt(before, x, y)
			cr, cg, cb := pixels.RGBAt(after, x, y)
			white := min(r, g, blue) > threshold && max(r, g, blue)-min(r, g, blue) < 55
			currentWhite := min(cr, cg, cb) > threshold && max(cr, cg, cb)-min(cr, cg, cb) < 55
			if threshold == 0 {
				// On the cream prompt, its black glyph outlines distinguish text
				// from the equally bright background and catch changed prices.
				white, currentWhite = max(r, g, blue) < 80, max(cr, cg, cb) < 80
			}
			if white || currentWhite {
				total++
				if white != currentWhite {
					changed++
				}
			}
		}
	}
	if threshold == 0 {
		return total > 0 && changed == 0
	}
	return total > 0 && changed*100 < total
}
