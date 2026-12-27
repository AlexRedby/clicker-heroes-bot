package bot

import (
	"context"
	"image"
	"image/draw"
	"os"
	"testing"
	"time"

	"clicker-heroes-bot/internal/achievementgoal"
)

func TestMercenaryRecruitmentFrames(t *testing.T) {
	if os.Getenv("REQUIRE_OCR_TESTS") == "" {
		t.Skip("set REQUIRE_OCR_TESTS=1")
	}
	for _, scale := range []int{1, 2, 4} {
		screen := mercenaryScaled(t, "../../testdata/mercenary-after-bury.png", scale)
		rows := mercenaryRows(screen)
		ctx := context.Background()
		o, err := readMercenaryObservation(ctx, gameFrame{image: screen})
		if err != nil || !o.vacancy || o.recruiting || o.recruitReward != (image.Point{}) {
			t.Errorf("scale 1/%d post-burial: %+v err=%v", scale, o, err)
		}
		for _, path := range []string{"bottom-idle", "mixed-roster", "dead", "collect", "paid-hire"} {
			im := mercenaryScaled(t, "../../testdata/mercenary-"+path+".png", scale)
			points := mercenaryRows(im)
			if len(points) > 0 {
				if vacant, clipped := mercenaryVacancy(ctx, im, points[len(points)-1]); vacant || clipped {
					t.Errorf("scale 1/%d false vacancy on %s", scale, path)
				}
			}
			for _, row := range points {
				if mercenaryRecruitIcon(im, row) {
					t.Errorf("scale 1/%d false recruit on %s %v", scale, path, row)
				}
			}
		}

		// Model the reward column with the actual icon from the offer. No
		// captured roster yet shows this particular timer or completed reward.
		dialog := mercenaryScaled(t, "../../testdata/mercenary-recruitment.png", scale)
		for _, i := range []int{0, 1} {
			im := image.NewRGBA(screen.Bounds())
			draw.Draw(im, im.Bounds(), screen, screen.Bounds().Min, draw.Src)
			center := image.Pt(1035/scale, rows[i].Y)
			draw.Draw(im, image.Rect(-56/scale, -56/scale, 56/scale, 56/scale).Add(center), dialog, image.Pt(538/scale, 338/scale), draw.Src)
			o, err := readMercenaryObservation(ctx, gameFrame{image: im})
			if err != nil || !o.readable || o.recruiting != (i == 0) || (o.recruitReward == rows[1]) != (i == 1) || len(o.collect) != 2-i {
				t.Errorf("scale 1/%d row %d: %+v err=%v", scale, i, o, err)
			}
		}
		// At the top, only the upper edge of the wide footer is visible.
		shifted := image.NewRGBA(screen.Bounds())
		offset := image.Pt(0, 124/scale)
		draw.Draw(shifted, shifted.Bounds().Add(offset), screen, screen.Bounds().Min, draw.Src)
		if vacant, clipped := mercenaryVacancy(ctx, shifted, rows[len(rows)-1].Add(offset)); vacant || !clipped {
			t.Errorf("scale 1/%d clipped footer: vacant=%v clipped=%v", scale, vacant, clipped)
		}
	}
}

func TestMercenaryRecruitmentEligibility(t *testing.T) {
	now := time.Now()
	c, _ := recoveryPlannerContexts()
	dialog := c
	dialog.questDialog = true
	im := loadTestImage(t, "../../testdata/mercenary-quests.png")
	dialog.bounds = im.Bounds()
	offers := []mercenaryQuest{{reward: "recruitment", duration: 8 * time.Hour}, {reward: "rubies", duration: 4 * time.Hour}, {reward: "gold", duration: time.Hour}}
	for _, tc := range []struct {
		vacancy, running bool
		want             int
	}{{false, false, 2}, {true, true, 2}, {true, false, 0}} {
		p := mercenaryPlanner{questPriority: achievementgoal.QuestPriority{GoalID: 113, Reward: "gold"}}
		p.observe(mercenaryObservation{frame: mercenaryPlannerFrame(1, now, c), readable: true, vacancy: tc.vacancy, recruiting: tc.running, start: []image.Point{{300, 400}, {300, 550}}}, now)
		for i, want := range []int{tc.want, 2} {
			open, ok := p.action(now)
			if !ok || open.mercenary.step != openMercenaryQuest {
				t.Fatalf("open=%+v", open)
			}
			p.sent(open, now)
			now = now.Add(time.Second)
			p.observe(mercenaryObservation{frame: gameFrame{id: uint64(2 + i*3), at: now, context: dialog, image: im}, readable: true, selected: -1, quests: offers}, now)
			a, ok := p.action(now)
			if !ok || a.mercenary.step != selectMercenaryQuest || a.mercenary.quest != want {
				t.Fatalf("case %+v round %d selected %+v", tc, i, a.mercenary)
			}
			p.sent(a, now)
			now = now.Add(time.Second)
			p.observe(mercenaryObservation{frame: gameFrame{id: uint64(3 + i*3), at: now, context: dialog, image: im}, readable: true, selected: want, okay: mercenaryPoint(dialog.bounds, 710, 480), quests: offers}, now)
			confirm, ok := p.action(now)
			if !ok || confirm.mercenary.step != confirmMercenaryQuest {
				t.Fatal("missing confirmation")
			}
			p.sent(confirm, now)
			now = now.Add(time.Second)
			p.captured(mercenaryPlannerFrame(uint64(4+i*3), now, c), now)
		}
	}
}

func TestMercenaryRecruitmentRebuildsPlanOnce(t *testing.T) {
	now := time.Now()
	c, _ := recoveryPlannerContexts()
	reward, old, fresh := image.Pt(300, 400), image.Pt(300, 550), image.Pt(300, 700)
	for _, missed := range []bool{false, true} {
		p := mercenaryPlanner{}
		o := mercenaryObservation{frame: mercenaryPlannerFrame(1, now, c), readable: true, top: true, bottom: true, vacancy: true, recruitReward: reward, collect: []image.Point{old}}
		p.observe(o, now)
		a, ok := p.action(now)
		if !ok || a.mercenary.step != claimMercenaryReward || a.point != reward {
			t.Fatalf("expected a single Collect, got %+v", a)
		}
		p.sent(a, now)
		now = now.Add(time.Second)
		frame := mercenaryPlannerFrame(2, now, c)
		p.captured(frame, now)
		if !p.needsRead(c) || p.roster != nil {
			t.Fatal("cached plan survived recruitment")
		}
		if missed {
			o.frame = frame
			p.observe(o, now)
			if _, ok := p.action(now); ok {
				t.Fatal("stale roster caused a second click")
			}
			now = now.Add(6 * time.Second)
			o.frame = mercenaryPlannerFrame(3, now, c)
			p.observe(o, now)
			if a, ok := p.action(now); !ok || a.mercenary.step != returnToHeroes {
				t.Fatal("unconfirmed Collect did not end visit", a)
			}
			continue
		}
		p.observe(mercenaryObservation{frame: frame, readable: true, top: true, bottom: true, start: []image.Point{fresh}}, now)
		if a, ok := p.action(now); !ok || a.mercenary.step != openMercenaryQuest || a.point != fresh {
			t.Fatal("did not use new row", a)
		}
		p.interrupt()
		if p.roster != nil || p.vacancy || p.recruiting || p.recruitClaimed {
			t.Fatal("interruption retained old roster facts")
		}
	}
}

func TestMercenaryRecruitmentChecksClippedFooterOnce(t *testing.T) {
	now := time.Now()
	c, _ := recoveryPlannerContexts()
	p := mercenaryPlanner{}
	top := mercenaryObservation{frame: mercenaryPlannerFrame(1, now, c), readable: true, top: true, thumbFound: true, thumb: image.Pt(458, 600), clippedHire: true, start: []image.Point{{300, 550}}}
	p.observe(top, now)
	for _, step := range []mercenaryStep{scrollMercenariesBottom, scrollMercenariesTop, openMercenaryQuest} {
		a, ok := p.action(now)
		if !ok || a.mercenary.step != step {
			t.Fatalf("wanted %d got %+v", step, a)
		}
		p.sent(a, now)
		now = now.Add(time.Second)
		switch step {
		case scrollMercenariesBottom:
			p.observe(mercenaryObservation{frame: mercenaryPlannerFrame(2, now, c), readable: true, thumbFound: true, thumb: image.Pt(458, 700), bottom: true, vacancy: true}, now)
		case scrollMercenariesTop:
			top.frame = mercenaryPlannerFrame(3, now, c)
			p.observe(top, now)
		}
	}
	if !p.vacancy {
		t.Fatal("lost verified vacancy while scrolling")
	}
}
