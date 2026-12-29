package bot

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
)

func combatFixture(t *testing.T, id int, counter string, current int64, frame gameFrame) (*gamePipeline, ancientcalc.AchievementState) {
	t.Helper()
	s, save := newAchievementSessionFixture(t)
	s.state.Config.Goals = []int{id}
	save.Counters[counter] = ancientcalc.AchievementCounter{Known: true, Value: current}
	if err := s.acceptSnapshot(&save, nil); err != nil {
		t.Fatal(err)
	}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true, progression: true, achievements: s, export: &saveExportOptions{dir: t.TempDir()}})
	p.frame, p.layout, p.startupCheck, p.export.requested = frame, frame.layout, false, false
	p.frame.context.heroes = true
	return p, save
}

func ordinaryAssist(t *testing.T, p *gamePipeline) bool {
	t.Helper()
	now := p.frame.at
	p.planMonsterAssist(now)
	a, ok := p.nextAction(now)
	if !ok || a.kind != clickMonster {
		t.Fatal("expected ordinary monster assist")
	}
	before := p.nextMonster
	p.actionCompleted(actionResult{action: a, acted: true}, now.Add(60*time.Millisecond))
	return p.nextMonster.Before(before)
}

func TestAchievementCombatReceipts(t *testing.T) {
	p, save := combatFixture(t, 5, "totalClicks", 998, testPipelineFrame())
	s := p.options.achievements
	if !ordinaryAssist(t, p) || s.dirty {
		t.Fatal("did not accelerate with two clicks remaining")
	}
	p.frame.at = p.nextMonster
	if ordinaryAssist(t, p) || !s.dirty || len(s.state.Completed) != 0 {
		t.Fatal("input count granted more clicks or claimed completion")
	}
	p.planAchievementRefresh()
	if !p.export.requested || p.export.purpose != exportGoals || s.combat != nil {
		t.Fatal("missed combat receipt or kept stale authorization")
	}
	p.export.requested = false
	if err := s.acceptSnapshot(&save, nil); err != nil || s.combat != nil || s.dirty {
		t.Fatalf("unchanged counter rearmed burst: %v", err)
	}
	p.frame.at = p.nextMonster
	if ordinaryAssist(t, p) || s.dirty {
		t.Fatal("stalled goal changed ordinary assistance")
	}
	save.Counters["totalClicks"] = ancientcalc.AchievementCounter{Known: true, Value: 999}
	if err := s.acceptSnapshot(&save, nil); err != nil || s.remaining != 1 || s.combat == nil {
		t.Fatal("later independent evidence did not restore assistance")
	}
	save.Counters["totalClicks"] = ancientcalc.AchievementCounter{Known: true, Value: 1000}
	if err := s.acceptSnapshot(&save, nil); err != nil || s.combat != nil || len(s.state.Completed) != 1 {
		t.Fatal("fresh completion failed to restore ordinary mode")
	}
}

func TestAchievementCombatRevocation(t *testing.T) {
	for _, failure := range []string{"foreign", "read", "write", "missing", "timeout", "explicit", "pending", "startup", "F8"} {
		t.Run(failure, func(t *testing.T) {
			p, save := combatFixture(t, 5, "totalClicks", 0, testPipelineFrame())
			s := p.options.achievements
			if !ordinaryAssist(t, p) {
				t.Fatal("missing initial burst")
			}
			p.frame.at = p.nextMonster
			switch failure {
			case "foreign":
				save.ProfileID = strings.Repeat("b", 64)
				if s.acceptSnapshot(&save, nil) == nil {
					t.Fatal("accepted foreign profile")
				}
			case "read":
				if s.acceptSnapshot(nil, errors.New("read")) == nil {
					t.Fatal("ignored error")
				}
			case "write":
				s.path = t.TempDir()
				if s.acceptSnapshot(&save, nil) == nil {
					t.Fatal("ignored failed write")
				}
			case "missing":
				delete(save.Counters, "totalClicks")
				if err := s.acceptSnapshot(&save, nil); err != nil {
					t.Fatal(err)
				}
			case "timeout":
				p.frame.at = s.until
				p.planAchievementRefresh()
				if !p.export.requested || s.combat != nil {
					t.Fatal("expired burst did not request receipt")
				}
				return
			case "explicit":
				p.options.monster, p.options.clickInterval = true, time.Second
			case "pending":
				p.skill.pending = &skillAttempt{}
			case "startup":
				p.startup = startupHeroes
			case "F8":
				p.reset(p.generation + 1)
				if s.combat != nil {
					t.Fatal("retained stale counter after reset")
				}
				return
			}
			if ordinaryAssist(t, p) {
				t.Fatal("unsafe acceleration")
			}
		})
	}
}

func TestAchievementCombatEvidence(t *testing.T) {
	requireAncientOCR(t)
	frame := startupFrame(t, "../../testdata/hero-panel-max.png")
	progress, err := readProgressionState(context.Background(), frame, [9]skillState{}, false)
	if err != nil || progress.Zone != 5595 {
		t.Fatalf("boss frame: %+v %v", progress, err)
	}
	for _, tc := range []struct {
		id                   int
		counter              string
		zone                 int
		enabled, stale, want bool
	}{
		{21, "totalBossKills", progress.Zone, true, false, true},
		{21, "totalBossKills", 5594, true, false, false},
		{21, "totalBossKills", progress.Zone, false, false, false},
		{21, "totalBossKills", progress.Zone, true, true, false},
		{1, "highestFinishedZone", 9, true, false, true},
		{1, "highestFinishedZone", 11, true, false, false},
		{155, "transcendentHighestFinishedZone", progress.Zone, true, false, true},
	} {
		p, _ := combatFixture(t, tc.id, tc.counter, 0, frame)
		o := observation{frame: p.frame, progression: progress}
		o.progression.Zone, o.progression.Enabled = tc.zone, tc.enabled
		if tc.stale {
			o.frame.at = frame.at.Add(-4 * time.Second)
		}
		p.reads.latest[progressionAnalysis] = o
		if ordinaryAssist(t, p) != tc.want {
			t.Fatalf("unexpected combat rate: %+v", tc)
		}
		if tc.zone == 11 && (!p.options.achievements.dirty || len(p.options.achievements.state.Completed) != 0) {
			t.Fatal("zone crossing must request evidence without completing the goal")
		}
	}
}

func TestAchievementHeroAssistsOnlyWhileSaving(t *testing.T) {
	requireAncientOCR(t)
	p, _ := combatFixture(t, 29, "totalHeroLevels", 99, startupFrame(t, "../../testdata/hero-economy-x1.png"))
	h, err := readHeroObservation(context.Background(), p.frame, heroReaders{readHeroGold, readHeroPrice, readHeroLevel}, nil)
	if err != nil || h.level != 6122 {
		t.Fatalf("hero frame: %+v %v", h, err)
	}
	for _, saving := range []bool{false, true} {
		if saving {
			h.gold = h.nextPrice - 0.5
		}
		p.hero.observe(h, observation{}, p.frame.at)
		p.reads.latest[heroAnalysis] = observation{frame: p.frame, hero: h}
		if ordinaryAssist(t, p) != saving || len(p.queue) != 0 {
			t.Fatal("hero assist bypassed normal saving policy")
		}
		p.frame.at = p.nextMonster
	}
}
