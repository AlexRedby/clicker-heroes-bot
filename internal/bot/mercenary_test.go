package bot

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"testing"
	"time"

	"clicker-heroes-bot/internal/achievementgoal"
)

func TestMercenaryAchievementQuestPriority(t *testing.T) {
	ruby := mercenaryQuest{reward: "rubies", duration: 4 * time.Hour}
	gold := mercenaryQuest{reward: "gold", duration: time.Hour}
	five := mercenaryQuest{reward: "skills", duration: 5 * time.Minute}
	for _, test := range []struct {
		name     string
		quests   []mercenaryQuest
		priority achievementgoal.QuestPriority
		want     int
	}{
		{"zero priority", []mercenaryQuest{gold, ruby}, achievementgoal.QuestPriority{}, 1},
		{"zero priority keeps ruby payout rank", []mercenaryQuest{{reward: "rubies", duration: 5 * time.Minute}, ruby}, achievementgoal.QuestPriority{}, 1},
		{"cleared goal ID", []mercenaryQuest{gold, ruby}, achievementgoal.QuestPriority{Reward: "gold"}, 1},
		{"gold goal", []mercenaryQuest{ruby, gold}, achievementgoal.QuestPriority{GoalID: 113, Reward: "gold"}, 1},
		{"five-minute goal", []mercenaryQuest{ruby, gold, five}, achievementgoal.QuestPriority{GoalID: 138, FiveMinutes: true}, 2},
		{"recruitment first", []mercenaryQuest{ruby, five, {reward: "recruitment", duration: 8 * time.Hour}}, achievementgoal.QuestPriority{GoalID: 138, FiveMinutes: true}, 2},
		{"matching reward rank", []mercenaryQuest{ruby, {reward: "gold", duration: 2 * time.Hour}, gold}, achievementgoal.QuestPriority{GoalID: 113, Reward: "gold"}, 2},
		{"shortest matching ruby first", []mercenaryQuest{{reward: "rubies", duration: 5 * time.Minute}, ruby}, achievementgoal.QuestPriority{GoalID: 125, Reward: "rubies"}, 0},
		{"shortest matching ruby last", []mercenaryQuest{ruby, {reward: "rubies", duration: 5 * time.Minute}}, achievementgoal.QuestPriority{GoalID: 125, Reward: "rubies"}, 1},
		{"matching five-minute rank", []mercenaryQuest{five, {reward: "rubies", duration: 5 * time.Minute}}, achievementgoal.QuestPriority{GoalID: 138, FiveMinutes: true}, 1},
		{"stable equal-rank tie", []mercenaryQuest{gold, gold, ruby}, achievementgoal.QuestPriority{GoalID: 113, Reward: "gold"}, 0},
		{"no match", []mercenaryQuest{gold, ruby}, achievementgoal.QuestPriority{GoalID: 118, Reward: "relics"}, 1},
		{"no match keeps ruby payout rank", []mercenaryQuest{{reward: "rubies", duration: 5 * time.Minute}, ruby}, achievementgoal.QuestPriority{GoalID: 118, Reward: "relics"}, 1},
		{"invalid matching duration", []mercenaryQuest{{reward: "rubies", duration: 6 * time.Hour}, gold}, achievementgoal.QuestPriority{GoalID: 125, Reward: "rubies"}, 1},
		{"paid recovery never valid", []mercenaryQuest{{reward: "revive", duration: time.Hour}, ruby}, achievementgoal.QuestPriority{GoalID: 1, Reward: "revive"}, 1},
		{"invalid recruitment", []mercenaryQuest{{reward: "recruitment", duration: 9 * time.Hour}, gold, ruby}, achievementgoal.QuestPriority{GoalID: 113, Reward: "gold"}, 1},
		{"no valid offers", []mercenaryQuest{{reward: "unknown", duration: 5 * time.Minute}}, achievementgoal.QuestPriority{GoalID: 138, FiveMinutes: true}, -1},
		{"empty offers", nil, achievementgoal.QuestPriority{GoalID: 113, Reward: "gold"}, -1},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := chooseMercenaryQuestForGoal(test.quests, test.priority, true); got != test.want {
				t.Fatalf("selected=%d want=%d", got, test.want)
			}
		})
	}
}

func TestMercenaryPlannerClearedAchievementPriorityRestoresNormalChoice(t *testing.T) {
	now := time.Now()
	quests := []mercenaryQuest{{reward: "rubies", duration: 4 * time.Hour, point: image.Pt(1000, 390)}, {reward: "gold", duration: time.Hour, point: image.Pt(1000, 600)}}
	p := mercenaryPlanner{active: true, questRow: image.Pt(700, 400), questPriority: achievementgoal.QuestPriority{GoalID: 113, Reward: "gold"}}
	p.observe(mercenaryObservation{frame: gameFrame{id: 1, context: gameContext{known: true, mercenaries: true, questDialog: true, bounds: image.Rect(0, 0, 2560, 1440)}}, readable: true, selected: -1, quests: quests}, now)
	if a, ok := p.action(now); !ok || a.mercenary.step != selectMercenaryQuest || a.mercenary.quest != 1 || a.point != quests[1].point {
		t.Fatalf("goal priority was not applied: action=%+v ok=%t", a, ok)
	}
	// The fresh-save owner clears this field on completion or a failed snapshot.
	p.questPriority = achievementgoal.QuestPriority{}
	if a, ok := p.action(now); !ok || a.mercenary.step != selectMercenaryQuest || a.mercenary.quest != 0 || a.point != quests[0].point {
		t.Fatalf("cleared priority kept an old goal choice: action=%+v ok=%t", a, ok)
	}
}

func TestMercenaryPolicyAndConfirmedCycle(t *testing.T) {
	for _, tc := range []struct {
		quests []mercenaryQuest
		want   int
	}{
		{[]mercenaryQuest{{reward: "rubies", duration: 5 * time.Minute}, {reward: "rubies", duration: 4 * time.Hour}}, 1},
		{[]mercenaryQuest{{reward: "rubies", duration: 24 * time.Hour}, {reward: "gold", duration: 2 * time.Hour}}, 1},
		{[]mercenaryQuest{{reward: "gold", duration: 8 * time.Hour}, {reward: "rubies", duration: 24 * time.Hour}}, 1},
		{[]mercenaryQuest{{reward: "rubies", duration: 48 * time.Hour}, {reward: "skills", duration: 24 * time.Hour}}, 1},
		{[]mercenaryQuest{{reward: "rubies", duration: 4 * time.Hour}, {reward: "recruitment", duration: 8 * time.Hour}}, 1},
		{[]mercenaryQuest{{reward: "revive", duration: time.Hour}, {reward: "rubies", duration: 6 * time.Hour}}, -1},
	} {
		if got := chooseMercenaryQuest(tc.quests); got != tc.want {
			t.Fatalf("quests=%+v: selected=%d want=%d", tc.quests, got, tc.want)
		}
	}

	now := time.Now()
	bounds := image.Rect(0, 0, 2560, 1440)
	row := image.Pt(765, 620)
	thumb := image.Pt(1172, 890)
	o := mercenaryObservation{frame: gameFrame{id: 1, at: now, context: gameContext{known: true, heroes: true, bounds: bounds}}, notify: true, selected: -1, readable: true}
	p := mercenaryPlanner{}
	p.observe(o, now)
	o.frame.id++
	o.frame.at = now.Add(200 * time.Millisecond)
	p.observe(o, o.frame.at)
	step := func(want mercenaryStep, after mercenaryObservation) gameAction {
		t.Helper()
		a, ok := p.action(now)
		if !ok || a.mercenary.step != want {
			t.Fatalf("step=%d: got=%+v ok=%t planner=%+v", want, a.mercenary, ok, p)
		}
		p.sent(a, now)
		// An unchanged frame must never confirm the action or emit another one.
		p.observe(o, now.Add(time.Millisecond))
		if _, ok := p.action(now.Add(250 * time.Millisecond)); ok {
			t.Fatal("pending action repeated before confirmation")
		}
		now = now.Add(300 * time.Millisecond)
		after.frame.id, after.frame.at = o.frame.id+1, now
		p.observe(after, now)
		o = after
		if p.pending != nil {
			t.Fatalf("step %d was not confirmed", want)
		}
		return a
	}
	merc := mercenaryObservation{frame: gameFrame{context: gameContext{known: true, mercenaries: true, bounds: bounds}}, collect: []image.Point{row}, thumb: thumb, thumbFound: true, top: true, selected: -1, readable: true}
	step(openMercenaries, merc)
	dialog := mercenaryObservation{frame: gameFrame{context: gameContext{known: true, mercenaries: true, questDialog: true, bounds: bounds}}, selected: -1, readable: true,
		quests: []mercenaryQuest{{reward: "gold", duration: 2 * time.Hour, point: image.Pt(1000, 390)}, {reward: "gold", duration: 4 * time.Hour, point: image.Pt(1000, 600)}}}
	dialog.frame.image = loadTestImage(t, "../../testdata/mercenary-quests.png")
	step(claimAndOpenMercenaryQuest, dialog)
	merc.collect, merc.start = nil, nil
	dialog.selected, dialog.okay = 0, mercenaryPoint(bounds, 710, 480)
	a := step(selectMercenaryQuest, dialog)
	step(confirmMercenaryQuest, merc)
	if a.mercenary.quest != 0 {
		t.Fatalf("wrong quest: %+v", a)
	}
	merc.top, merc.bottom = false, true
	step(scrollMercenariesBottom, merc)
	heroes := mercenaryObservation{frame: gameFrame{context: gameContext{known: true, heroes: true, bounds: bounds}}, selected: -1, readable: true}
	step(returnToHeroes, heroes)
	if p.active || p.pending != nil {
		t.Fatal("mercenary visit survived confirmed return")
	}
}

func TestMercenaryInterruptedDialogAndPipelineGuards(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	screen := loadTestImage(t, "../../testdata/mercenary-selected.png")
	frame := gameFrame{id: 1, layout: 1, at: now, image: screen, context: gameContext{known: true, mercenaries: true, questDialog: true, bounds: screen.Bounds()}}
	planner := mercenaryPlanner{}
	planner.observe(mercenaryObservation{frame: frame, readable: true, selected: 0, okay: image.Pt(1815, 720)}, now)
	a, ok := planner.action(now)
	if !ok || a.mercenary.step != closeMercenaryQuest {
		t.Fatal("an interrupted/user dialog must close without confirming a quest")
	}
	controls := pauseControl{}
	p := newGamePipeline(&controls, heroInput{click: func(image.Point) error { t.Fatal("paused action clicked"); return nil }}, pipelineReaders{}, pipelineOptions{mercenaries: true, gilds: true})
	p.frame, p.layout = frame, frame.layout
	p.gild.active = true // F8 preserves a gift batch for resumption.
	if p.planGilds(now) || p.gild.active {
		t.Fatal("an interrupted gift batch blocked the user's quest dialog")
	}
	p.queue[collectFish] = gameAction{kind: collectFish, frame: frame}
	p.queue[collectGilds] = gameAction{kind: collectGilds, frame: frame}
	p.queue[clickMonster] = gameAction{kind: clickMonster, frame: frame}
	p.queue[castSkill] = gameAction{kind: castSkill, frame: frame, key: 1}
	if _, ok := p.nextAction(now); ok || len(p.queue) != 0 {
		t.Fatal("input reached game controls underneath the quest dialog")
	}
	controls.toggle()
	if acted, err := p.execute(ctx, a); acted || err != nil {
		t.Fatalf("F8 did not invalidate mercenary action: acted=%t err=%v", acted, err)
	}
	p.mercenary.sent(a, now)
	p.mercenary.roster = &mercenaryObservation{collect: []image.Point{image.Pt(700, 400)}}
	p.reset(controls.snapshot())
	if p.mercenary.pending != nil || p.mercenary.active || p.mercenary.roster != nil {
		t.Fatal("F8 kept a pending mercenary decision")
	}

	// Changed offer text invalidates the original selection decision.
	a.mercenary.step = selectMercenaryQuest
	a.point = mercenaryPoint(screen.Bounds(), 400, 272)
	changed := image.NewRGBA(screen.Bounds())
	draw.Draw(changed, changed.Bounds(), screen, screen.Bounds().Min, draw.Src)
	region := image.Rectangle{Min: mercenaryPoint(screen.Bounds(), 255, 209), Max: mercenaryPoint(screen.Bounds(), 595, 799)}
	draw.Draw(changed, region, image.NewUniform(color.Black), image.Point{}, draw.Src)
	current := frame
	current.image = changed
	if !mercenaryActionStable(a, frame) || mercenaryActionStable(a, current) {
		t.Fatal("stale mercenary offer accepted")
	}
}

func TestMercenaryVisitDefersGildBatch(t *testing.T) {
	now := time.Now()
	screen := gildFixture(t, "hud")
	c, err := recognizedGame(screen)
	if err != nil || !c.known || c.questDialog || c.modal != noGiftModal {
		t.Fatalf("gift HUD context=%+v err=%v", c, err)
	}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{gilds: true, mercenaries: true, gildInterval: 5 * time.Minute})
	p.frame = gameFrame{id: 1, at: now, image: screen, context: c}
	p.mercenary.active = true
	p.queue[collectGilds] = gameAction{kind: collectGilds, frame: p.frame}
	if p.planGilds(now) || len(p.queue) != 0 {
		t.Fatal("gift batch interrupted an active mercenary visit")
	}
	p.mercenary.active = false
	p.planGilds(now)
	a, ok := p.nextAction(now)
	if !ok || a.kind != collectGilds {
		t.Fatal("gift polling did not resume after the mercenary visit")
	}
	// Starting the next transaction must invalidate all earlier mercenary work.
	p.mercenary.pending = &mercenaryAttempt{action: gameAction{frame: p.frame}}
	p.mercenaryJobFrame = 1
	p.actionCompleted(actionResult{action: a, acted: true}, now)
	if p.mercenary.pending != nil || p.mercenaryJobFrame != 0 || !p.gild.active {
		t.Fatal("gild transaction retained a stale mercenary decision")
	}
}

func TestMercenaryCaptureSchedulesActionAndPreservesExpectedTabChange(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	screen := loadTestImage(t, "../../testdata/hero-tsuchi-x1.png")
	c := gameContext{known: true, heroes: true, bounds: screen.Bounds()}
	controls := pauseControl{}
	p := newGamePipeline(&controls, heroInput{capture: func() (image.Image, error) { return screen, nil }}, pipelineReaders{
		context: func(image.Image) (gameContext, error) { return c, nil },
		mercenaries: func(_ context.Context, f gameFrame) (mercenaryObservation, error) {
			return mercenaryObservation{frame: f, notify: f.context.heroes, readable: true, selected: -1, top: true, collect: []image.Point{image.Pt(765, 620)}}, nil
		},
	}, pipelineOptions{mercenaries: true, fishInterval: time.Second})
	jobs := make([]chan analysisJob, analysisCount)
	for i := range jobs {
		jobs[i] = make(chan analysisJob, 1)
	}
	if err := p.capture(ctx, now, jobs); err != nil {
		t.Fatal(err)
	}
	out := p.analyze(ctx, mercenaryAnalysis, <-jobs[mercenaryAnalysis])
	if err := p.accept(ctx, out, now.Add(10*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	p.plan(now.Add(10 * time.Millisecond))
	if _, ok := p.mercenary.action(now.Add(10 * time.Millisecond)); ok {
		t.Fatal("one notification observation opened the tab")
	}
	now = now.Add(2 * time.Second)
	if err := p.capture(ctx, now, jobs); err != nil {
		t.Fatal(err)
	}
	out = p.analyze(ctx, mercenaryAnalysis, <-jobs[mercenaryAnalysis])
	if err := p.accept(ctx, out, now.Add(10*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	p.state[fishAnalysis] = observation{frame: p.frame}
	p.plan(now.Add(10 * time.Millisecond))
	a, ok := p.nextAction(now.Add(10 * time.Millisecond))
	if !ok || a.mercenary.step != openMercenaries {
		t.Fatal("capture cadence delayed or prevented a ready mercenary action")
	}
	p.actionCompleted(actionResult{action: a, acted: true}, now.Add(20*time.Millisecond))
	p.queue[clickMonster] = gameAction{kind: clickMonster, frame: p.frame}
	if _, ok := p.nextAction(now.Add(30 * time.Millisecond)); ok {
		t.Fatal("queued input ran between tab click and fresh layout capture")
	}
	screen = loadTestImage(t, "../../testdata/mercenary-collect.png")
	c.heroes, c.mercenaries = false, true
	if err := p.capture(ctx, now.Add(300*time.Millisecond), jobs); err != nil {
		t.Fatal(err)
	}
	if !p.mercenary.active || !p.mercenary.returnHeroes || p.mercenary.pending == nil {
		t.Fatal("the expected tab transition erased the visit/return state")
	}
	out = p.analyze(ctx, mercenaryAnalysis, <-jobs[mercenaryAnalysis])
	if err := p.accept(ctx, out, now.Add(310*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if p.mercenary.pending != nil {
		t.Fatal("new roster frame did not confirm tab transition")
	}
	p.state[fishAnalysis] = observation{frame: p.frame}
	p.plan(now.Add(310 * time.Millisecond))
	if a, ok := p.nextAction(now.Add(310 * time.Millisecond)); !ok || a.mercenary.step != claimAndOpenMercenaryQuest {
		t.Fatal("confirmed roster did not lead to reward collection")
	}
}

func TestMercenaryMissedTabReturnsControlToHeroes(t *testing.T) {
	now := time.Now()
	c := gameContext{known: true, heroes: true}
	p := mercenaryPlanner{}
	a := gameAction{kind: handleMercenary, frame: mercenaryPlannerFrame(1, now, c), mercenary: mercenaryCommand{step: openMercenaries}}
	p.sent(a, now)
	deadline := p.pending.until
	p.captured(mercenaryPlannerFrame(2, deadline.Add(-time.Millisecond), c), deadline.Add(-time.Millisecond))
	if p.pending == nil || !p.active || p.needsRead(c) {
		t.Fatal("delayed tab click was abandoned or scheduled another analysis too early")
	}
	p.captured(mercenaryPlannerFrame(3, deadline, c), deadline)
	if p.active || p.pending != nil || !p.needsRead(c) || !p.nextScan.After(deadline) {
		t.Fatal("missed tab click blocked Heroes or retried immediately")
	}
	for i := range 2 {
		at := p.nextScan.Add(time.Duration(i) * time.Second)
		p.observe(mercenaryObservation{frame: mercenaryPlannerFrame(uint64(4+i), at, c), notify: true}, at)
		if a, ok := p.action(at); ok != (i == 1) || ok && a.mercenary.step != openMercenaries {
			t.Fatalf("unexpected retry on fresh notification %d: action=%v ok=%t", i, a.mercenary.step, ok)
		}
	}
}

func TestMercenaryNotificationNeedsFreshConsistentFrames(t *testing.T) {
	now := time.Now()
	o := mercenaryObservation{notify: true, frame: gameFrame{id: 1, at: now, context: gameContext{known: true, heroes: true}}}
	p := mercenaryPlanner{}
	check := func(want bool) {
		t.Helper()
		if _, got := p.action(now); got != want {
			t.Fatalf("notification action=%t want=%t", got, want)
		}
	}
	p.observe(o, now)
	check(false)
	p.observe(o, now) // Duplicate work is not another frame.
	check(false)
	o.frame.id++
	o.notify = false
	p.observe(o, now)
	check(false)
	o.frame.id++
	o.notify = true
	p.observe(o, now)
	check(false)
	o.frame.id++
	o.frame.layout++
	p.observe(o, now)
	check(false)
	o.frame.id++
	p.observe(o, now)
	check(true)
	p.interrupt()
	p.observe(o, now)
	check(false)
	o.frame.id++
	o.frame.at = now.Add(6 * time.Second)
	p.observe(o, o.frame.at)
	check(false)
	o.frame.id++
	o.frame.at = now
	p.observe(o, now)
	check(false)
}

func TestMercenaryTransientOCRDoesNotAbandonVisit(t *testing.T) {
	now := time.Now()
	c := gameContext{known: true, mercenaries: true, bounds: image.Rect(0, 0, 2560, 1440)}
	row := image.Pt(768, 1245)
	p := mercenaryPlanner{active: true, returnHeroes: true, topVisited: true}
	o := mercenaryObservation{frame: gameFrame{id: 1, at: now, context: c}, readable: true, bottom: true, collect: []image.Point{row}}
	p.observe(o, now)
	a, ok := p.action(now)
	if !ok || a.mercenary.step != claimAndOpenMercenaryQuest {
		t.Fatal("reward was not collected")
	}
	p.sent(a, now)
	o.frame.id++
	o.collect = nil
	o.frame.context.questDialog = true
	o.readable = false
	p.observe(o, now.Add(300*time.Millisecond))
	if p.pending != nil {
		t.Fatal("claim/open was not confirmed by the quest dialog")
	}
	// A transient empty OCR result after the reward must not cause a return.
	o.frame.id++
	o.readable = false
	p.observe(o, now.Add(400*time.Millisecond))
	if _, ok := p.action(now.Add(500 * time.Millisecond)); ok || p.aborting {
		t.Fatal("one unreadable frame abandoned the visit")
	}
	o.frame.id++
	o.readable = true
	o.selected = -1
	o.quests = []mercenaryQuest{{reward: "gold", duration: time.Hour, point: image.Pt(1000, 390)}}
	p.observe(o, now.Add(600*time.Millisecond))
	a, ok = p.action(now.Add(600 * time.Millisecond))
	if !ok || a.mercenary.step != selectMercenaryQuest || p.questRow != row {
		t.Fatal("recovered frame did not select a quest for the fifth mercenary")
	}
	// Persistent offer unreadability has a bounded timeout, without selecting.
	p = mercenaryPlanner{active: true, returnHeroes: true, topVisited: true, questRow: row}
	o.frame.id++
	o.readable = false
	p.observe(o, now.Add(700*time.Millisecond))
	if _, ok := p.action(now.Add(800 * time.Millisecond)); ok {
		t.Fatal("unreadable offers clicked")
	}
	o.frame.id++
	p.observe(o, now.Add(2*time.Second))
	if _, ok := p.action(now.Add(5 * time.Second)); ok {
		t.Fatal("OCR retry deadline moved on another unreadable frame")
	}
	a, ok = p.action(now.Add(6 * time.Second))
	if !ok || a.mercenary.step != closeMercenaryQuest || !p.aborting {
		t.Fatal("persistent unreadability did not safely close the dialog")
	}
}

func TestMercenaryFastClaimAndSingleSweep(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	bounds := image.Rect(0, 0, 2560, 1440)
	roster := mercenaryObservation{frame: gameFrame{context: gameContext{known: true, mercenaries: true, bounds: bounds}}, readable: true, top: true, thumbFound: true, thumb: image.Pt(1172, 890)}
	p := mercenaryPlanner{}
	id := uint64(0)
	observe := func(o mercenaryObservation) {
		id++
		now = now.Add(300 * time.Millisecond)
		o.frame.id, o.frame.at = id, now
		p.observe(o, now)
	}
	send := func(step mercenaryStep) gameAction {
		t.Helper()
		a, ok := p.action(now)
		if !ok || a.mercenary.step != step {
			t.Fatalf("wanted step %d got %+v ok=%t", step, a.mercenary, ok)
		}
		p.sent(a, now)
		return a
	}
	rows := []image.Point{image.Pt(768, 597), image.Pt(768, 810), image.Pt(768, 1027), image.Pt(768, 1240)}
	roster.collect = append([]image.Point(nil), rows...)
	observe(roster)
	dialog := mercenaryObservation{frame: gameFrame{context: gameContext{known: true, mercenaries: true, questDialog: true, bounds: bounds}}, readable: true,
		quests: []mercenaryQuest{{reward: "rubies", duration: time.Hour, point: image.Pt(1000, 390)}}}
	questFrame := loadTestImage(t, "../../testdata/mercenary-quests.png")
	for i := 0; i < 5; i++ {
		row := roster.collect[0]
		a := send(claimAndOpenMercenaryQuest)
		var clicks []image.Point
		input := heroInput{click: func(point image.Point) error { clicks = append(clicks, point); return nil }, move: func(image.Point) error { return nil }}
		pipeline := newGamePipeline(&pauseControl{}, input, pipelineReaders{}, pipelineOptions{})
		acted, err := pipeline.execute(ctx, a)
		if !acted || err != nil || len(clicks) != 2 || clicks[0] != row || clicks[1] != row {
			t.Fatalf("claim/start clicks=%v acted=%t err=%v", clicks, acted, err)
		}
		pipeline.controls.toggle()
		if acted, err := pipeline.execute(ctx, a); acted || err != nil || len(clicks) != 2 {
			t.Fatal("F8 allowed a queued claim/start pair")
		}
		dialog.selected, dialog.okay = -1, image.Point{}
		dialog.frame.image = questFrame
		observe(dialog)
		send(selectMercenaryQuest)
		dialog.selected, dialog.okay = 0, mercenaryPoint(bounds, 710, 480)
		observe(dialog)
		send(confirmMercenaryQuest)
		roster.collect = roster.collect[1:]
		id++
		now = now.Add(300 * time.Millisecond)
		frame := roster.frame
		frame.id, frame.at = id, now
		p.captured(frame, now) // Closing the quest does not require roster OCR.
		if p.needsRead(frame.context) {
			t.Fatal("completed quest requested another roster OCR")
		}
		if i == 3 {
			send(scrollMercenariesBottom)
			roster.top, roster.bottom = false, true
			roster.thumb = image.Pt(1172, 1055)
			roster.collect = []image.Point{image.Pt(768, 1245)}
			observe(roster)
		}
	}
	// Even if a later readable frame reports a different thumb position, the
	// completed sweep must not start another down/up cycle to wait for timers.
	roster.bottom = false
	observe(roster)
	send(returnToHeroes)
	observe(mercenaryObservation{frame: gameFrame{context: gameContext{known: true, heroes: true, bounds: bounds}}})
	if p.active || p.pending != nil {
		t.Fatal("five running quests did not finish the visit")
	}
	// A missed second click leaves Start Quest visible and must not cause a
	// rapid repeat of Collect/Start or a guessed selection.
	p = mercenaryPlanner{active: true, returnHeroes: true, topVisited: true}
	roster.collect, roster.running, roster.start = []image.Point{rows[0]}, nil, nil
	observe(roster)
	send(claimAndOpenMercenaryQuest)
	roster.collect, roster.start = nil, []image.Point{rows[0]}
	observe(roster)
	if _, ok := p.action(now); ok {
		t.Fatal("unconfirmed quest open emitted another click")
	}
	now = now.Add(6 * time.Second)
	observe(roster)
	send(returnToHeroes)
}

func TestMercenaryConfirmationNeedsFreshMatchingSelection(t *testing.T) {
	before := mercenarySeasonalScreen(t, -1)
	selected := mercenarySeasonalScreen(t, 1)
	changed := mercenarySeasonalScreen(t, 3)
	b := before.Bounds()
	c := gameContext{known: true, mercenaries: true, questDialog: true, bounds: b, window: "game"}
	q := mercenaryQuest{reward: "recruitment", duration: 8 * time.Hour, point: mercenaryPoint(b, 400, 347)}
	offers := []mercenaryQuest{{}, q, {}, {reward: "rubies", duration: 2 * time.Hour, point: mercenaryPoint(b, 400, 649)}, {}}
	okay := mercenaryPoint(b, 710, 480)
	for _, change := range []string{"none", "early", "miss", "F8", "other card", "other reward", "other amount", "late OCR", "missing Okay", "stale", "refocus", "closed"} {
		t.Run(change, func(t *testing.T) {
			now := time.Now()
			o := mercenaryObservation{frame: gameFrame{id: 1, at: now, context: c, image: before}, readable: true, selected: -1, quests: append([]mercenaryQuest(nil), offers...)}
			window := "game"
			var clicks []image.Point
			input := heroInput{click: func(p image.Point) error { clicks = append(clicks, p); return nil }, move: func(image.Point) error { return nil }}
			p := newGamePipeline(&pauseControl{}, input, pipelineReaders{window: func() string { return window }}, pipelineOptions{mercenaries: true})
			p.frame = o.frame
			m := &p.mercenary
			m.active, m.vacancy, m.questRow = true, true, image.Pt(700, 300)
			m.observe(o, now)
			a, ok := m.action(now)
			if !ok || a.mercenary.step != selectMercenaryQuest || !mercenaryActionStable(a, p.frame) {
				t.Fatal("missing recruit selection")
			}
			if acted, err := p.execute(t.Context(), a); err != nil || !acted || len(clicks) != 1 || clicks[0] != q.point {
				t.Fatalf("expected only the card click, got %v (%v)", clicks, err)
			}
			p.actionCompleted(actionResult{action: a, acted: true}, now)
			if m.recruiting || !m.needsRead(c) {
				t.Fatal("no fresh selection requested")
			}
			now = now.Add(time.Second)
			o.frame.id++
			o.frame.at = now
			if change == "early" || change == "miss" {
				m.observe(o, now)
				if _, ok := m.action(now); ok || !m.needsRead(c) {
					t.Fatal("missed selection must not click Reroll or block a new observation")
				}
				if change == "miss" {
					m.captured(o.frame, now.Add(6*time.Second))
					if a, ok := m.action(now.Add(6 * time.Second)); !ok || a.mercenary.step != closeMercenaryQuest {
						t.Fatal("did not safely close after timeout")
					}
					return
				}
				o.frame.id++
			}
			o.selected, o.okay, o.frame.image = 1, okay, selected
			switch change {
			case "other card":
				o.selected, o.frame.image = 3, changed
			case "other reward":
				o.quests[1].reward = "relics"
			case "other amount":
				im := image.NewRGBA(b)
				draw.Draw(im, b, selected, b.Min, draw.Src)
				amount := image.Rectangle{Min: mercenaryPoint(b, 317, 288), Max: mercenaryPoint(b, 354, 309)}
				draw.Draw(im, amount, image.White, image.Point{}, draw.Src)
				o.frame.image = im
			case "late OCR":
				now = now.Add(5 * time.Second)
			case "missing Okay":
				o.okay = image.Point{}
			case "closed":
				o.frame.context.questDialog = false
			}
			p.frame = o.frame
			m.observe(o, now)
			a, ok = m.action(now)
			switch change {
			case "other card", "other reward", "other amount", "late OCR", "missing Okay":
				if !ok || a.mercenary.step != closeMercenaryQuest {
					t.Fatal("unexpected selection did not close")
				}
				return
			case "closed":
				if m.recruiting || m.choice != nil || m.questRow != (image.Point{}) {
					t.Fatal("unconfirmed closure counted as a hire")
				}
				return
			}
			if !ok || a.mercenary.step != confirmMercenaryQuest || a.point != okay || !mercenaryActionStable(a, p.frame) {
				t.Fatal("no safe confirmation")
			}
			if change == "stale" {
				for _, im := range []image.Image{before, changed} {
					p.frame.image = im
					if mercenaryActionStable(a, p.frame) {
						t.Fatal("lost selection still allowed Okay")
					}
				}
				return
			}
			if change == "F8" {
				p.controls.toggle()
				p.reset(p.controls.snapshot())
			}
			if change == "refocus" {
				window = "elsewhere"
			}
			acted, err := p.execute(t.Context(), a)
			if change == "F8" || change == "refocus" {
				if acted || len(clicks) != 1 || m.recruiting {
					t.Fatal("interrupted selection confirmed")
				}
				return
			}
			if !acted || err != nil || len(clicks) != 2 || clicks[1] != okay {
				t.Fatalf("expected one safe Okay, got %v (%v)", clicks, err)
			}
			p.actionCompleted(actionResult{action: a, acted: true}, now)
			if m.needsRead(c) || m.recruiting || m.choice != nil {
				t.Fatal("must wait for the pending dialog to close")
			}
			o.frame.id++
			o.frame.context.questDialog = false
			m.captured(o.frame, now.Add(time.Second))
			if !m.recruiting || m.pending != nil || m.questRow != (image.Point{}) {
				t.Fatal("recruitment not recorded after dialog closed")
			}
		})
	}
}

func TestMercenaryLateScrollRejectionAfterPause(t *testing.T) {
	fresh := false
	p := newGamePipeline(&pauseControl{}, heroInput{afterInput: func() { fresh = true }}, pipelineReaders{}, pipelineOptions{mercenaries: true})
	a := gameAction{kind: handleMercenary, frame: p.frame, mercenary: mercenaryCommand{step: scrollMercenariesTop}}
	p.reset(p.generation + 1)
	p.requirePostInputFrame(actionResult{action: a, err: errInputContext})
	if p.mercenary.scrollRetried || !fresh || !p.awaitingFrame {
		t.Fatal("late input must refresh the capture without consuming a retry in the new session")
	}
}

func TestMercenaryCachedScrollRequiresCurrentThumb(t *testing.T) {
	bottom := loadTestImage(t, "../../testdata/mercenary-bottom-idle.png")
	top := loadTestImage(t, "../../testdata/mercenary-mixed-roster.png")
	f := gameFrame{id: 1, image: bottom, at: time.Now(), context: gameContext{known: true, mercenaries: true, bounds: bottom.Bounds()}}
	thumb, found, _, atEnd := mercenaryScrollbar(bottom)
	if !found || !atEnd || top.Bounds() != bottom.Bounds() {
		t.Fatal("expected matching roster viewports and a bottom scrollbar")
	}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{mercenaries: true})
	p.mercenary.observe(mercenaryObservation{frame: f, readable: true, thumb: thumb, thumbFound: true, bottom: true}, f.at)
	p.frame = f
	p.frame.id++
	p.frame.image = top
	p.mercenary.captured(p.frame, f.at)
	a, ok := p.mercenary.action(f.at)
	if !ok || a.mercenary.step != scrollMercenariesTop || !mercenaryActionStable(a, f) {
		t.Fatal("expected scroll on the original roster")
	}
	p.enqueue(a, f.at)
	if _, ok := p.nextAction(f.at); ok || !p.mercenary.needsRead(f.context) || p.mercenary.scrollRetried {
		t.Fatal("movement must invalidate cached coordinates without consuming an input retry")
	}
}

func TestMercenaryRejectedScrollRefreshesRoster(t *testing.T) {
	now := time.Now()
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{mercenaries: true, windowed: true})
	f := gameFrame{id: 1, layout: 1, at: now, context: gameContext{known: true, mercenaries: true, bounds: image.Rect(0, 0, 2560, 1440)}}
	p.frame, p.layout = f, 1
	read := func(y int) gameAction {
		t.Helper()
		o := mercenaryObservation{frame: f, readable: true, thumbFound: true, bottom: true, thumb: image.Pt(1172, y)}
		p.mercenary.observe(o, now)
		a, ok := p.mercenary.action(now)
		if !ok {
			t.Fatal("missing roster decision")
		}
		return a
	}
	reject := func(a gameAction) {
		t.Helper()
		p.requirePostInputFrame(actionResult{action: a, err: errInputContext})
		now = now.Add(time.Second)
		f.id++
		f.at = now
		p.frame = f
		p.mercenary.captured(f, now)
		if _, ok := p.mercenary.action(now); ok || !p.mercenary.needsRead(f.context) {
			t.Fatal("rejected drag reused cached coordinates on a newer frame")
		}
		if err := p.accept(t.Context(), observation{kind: mercenaryAnalysis, frame: a.frame, mercenary: mercenaryObservation{frame: a.frame, readable: true, top: true}}, now); err != nil {
			t.Fatal(err)
		}
		if p.mercenary.roster != nil {
			t.Fatal("late pre-drag OCR replaced fresh roster")
		}
	}
	first := read(910)
	if first.mercenary.step != scrollMercenariesTop {
		t.Fatal("expected top scroll")
	}
	reject(first)
	retry := read(970)
	if retry.mercenary.step != scrollMercenariesTop || retry.point.Y != 970 {
		t.Fatal("retry did not use the newly observed thumb")
	}
	reject(retry)
	if got := read(970); got.mercenary.step != returnToHeroes {
		t.Fatalf("repeated rejection kept scrolling: %v", got.mercenary.step)
	}
}

func TestMercenaryScrollContextFlickerDoesNotRestartVisit(t *testing.T) {
	ctx, now := context.Background(), time.Now()
	im := loadTestImage(t, "../../testdata/mercenary-bottom-idle.png")
	bounds := im.Bounds()
	c := gameContext{known: true, mercenaries: true, bounds: bounds}
	p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { return im, nil }}, pipelineReaders{context: func(image.Image) (gameContext, error) { return c, nil }}, pipelineOptions{})
	p.frame = gameFrame{id: 1, image: im, context: c}
	p.mercenary = mercenaryPlanner{active: true, returnHeroes: true, topVisited: true}
	jobs := make([]chan analysisJob, analysisCount)
	for i := range jobs {
		jobs[i] = make(chan analysisJob, 1)
	}
	// Capture can see an intermediate HUD before the native drag returns and
	// actionCompleted installs its pending confirmation.
	c.known, c.mercenaries = false, false
	if err := p.capture(ctx, now.Add(100*time.Millisecond), jobs); err != nil {
		t.Fatal(err)
	}
	if !p.mercenary.active || !p.mercenary.topVisited {
		t.Fatal("unknown context before input completion restarted the visit")
	}
	probe := p.mercenary
	if probe.expects(c, now.Add(6*time.Second)) {
		t.Fatal("unknown context retained a visit indefinitely")
	}
	c.known, c.mercenaries = true, true
	if err := p.capture(ctx, now.Add(200*time.Millisecond), jobs); err != nil {
		t.Fatal(err)
	}
	p.mercenary.sent(gameAction{kind: handleMercenary, frame: p.frame, mercenary: mercenaryCommand{step: scrollMercenariesBottom}}, now)
	c.known, c.mercenaries = false, false
	if err := p.capture(ctx, now.Add(300*time.Millisecond), jobs); err != nil {
		t.Fatal(err)
	}
	c.known, c.mercenaries = true, true
	if err := p.capture(ctx, now.Add(600*time.Millisecond), jobs); err != nil {
		t.Fatal(err)
	}
	if !p.mercenary.topVisited || !p.mercenary.active || p.mercenary.pending == nil {
		t.Fatal("temporary unknown context restarted the sweep")
	}
	p.mercenary.observe(mercenaryObservation{frame: p.frame, readable: true, bottom: true, thumbFound: true, running: []image.Point{image.Pt(768, 1245)}}, now.Add(600*time.Millisecond))
	a, ok := p.mercenary.action(now.Add(600 * time.Millisecond))
	if !ok || a.mercenary.step != returnToHeroes {
		t.Fatal("confirmed bottom did not return to Heroes")
	}
	// A deliberate tab change still invalidates all mercenary work.
	c.mercenaries, c.heroes = false, true
	if err := p.capture(ctx, now.Add(900*time.Millisecond), jobs); err != nil {
		t.Fatal(err)
	}
	if p.mercenary.active {
		t.Fatal("manual tab change retained mercenary work")
	}
}

func TestMercenaryManualFailedQuestStillCollectsRemainingRewards(t *testing.T) {
	now := time.Now()
	bounds := image.Rect(0, 0, 2560, 1440)
	roster := mercenaryObservation{frame: gameFrame{context: gameContext{known: true, mercenaries: true, bounds: bounds}}, readable: true, top: true, thumbFound: true, thumb: image.Pt(1172, 890), start: []image.Point{image.Pt(768, 1027)}}
	roster.collect = []image.Point{image.Pt(768, 597), image.Pt(768, 810)}
	p := mercenaryPlanner{}
	id := uint64(0)
	observe := func(o mercenaryObservation) {
		now = now.Add(300 * time.Millisecond)
		id++
		o.frame.id = id
		o.frame.at = now
		p.observe(o, now)
	}
	send := func(step mercenaryStep) gameAction {
		t.Helper()
		a, ok := p.action(now)
		if !ok || a.mercenary.step != step {
			t.Fatalf("wanted step%d got%+v ok%t planner%+v", step, a.mercenary, ok, p)
		}
		p.sent(a, now)
		return a
	}
	observe(roster)
	send(claimAndOpenMercenaryQuest)
	dialog := mercenaryObservation{frame: gameFrame{context: gameContext{known: true, mercenaries: true, questDialog: true, bounds: bounds}}, selected: -1}
	observe(dialog)
	if _, ok := p.action(now); ok {
		t.Fatal("unreadable offers were clicked")
	}
	now = now.Add(6 * time.Second)
	send(closeMercenaryQuest)
	roster.start = nil
	roster.collect = []image.Point{image.Pt(768, 810)}
	observe(roster)
	if !p.collectOnly || !p.returnHeroes {
		t.Fatal("manual failed selection did not recover into reward collection")
	}
	for len(roster.collect) > 0 {
		a := send(claimMercenaryReward)
		if a.point != roster.collect[0] {
			t.Fatal("wrong remaining reward clicked")
		}
		roster.start = append(roster.start, a.point)
		roster.collect = roster.collect[1:]
		observe(roster)
	}
	send(scrollMercenariesBottom)
	roster.top, roster.bottom = false, true
	roster.thumb = image.Pt(1172, 1055)
	roster.start = []image.Point{image.Pt(768, 810)}
	roster.collect = []image.Point{image.Pt(768, 1245)}
	observe(roster)
	a := send(claimMercenaryReward)
	if a.point != roster.collect[0] {
		t.Fatal("fifth mercenary reward was skipped")
	}
	roster.start = append(roster.start, a.point)
	roster.collect = nil
	observe(roster)
	send(returnToHeroes)
	observe(mercenaryObservation{frame: gameFrame{context: gameContext{known: true, heroes: true, bounds: bounds}}})
	if p.active || p.pending != nil {
		t.Fatal("manual error left the bot stuck in the roster")
	}
	// The saved recovery plan consumes a Collect without reading its new label.
	p = mercenaryPlanner{active: true, returnHeroes: true, topVisited: true, aborting: true, collectOnly: true}
	roster.collect = []image.Point{image.Pt(768, 1245)}
	observe(roster)
	send(claimMercenaryReward)
	id++
	now = now.Add(300 * time.Millisecond)
	frame := roster.frame
	frame.id, frame.at = id, now
	p.captured(frame, now)
	if len(p.latest.collect) != 0 || p.needsRead(frame.context) {
		t.Fatal("recovery re-read or repeated a consumed Collect")
	}
	send(returnToHeroes)
}
