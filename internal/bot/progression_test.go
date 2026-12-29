package bot

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"math"
	"os"
	"os/exec"
	"testing"
	"time"

	xdraw "golang.org/x/image/draw"
)

func TestProgressionZoneOCRLabels(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{"Desert LVIL 2109", 2109},
		{"Desert LVL 2109", 2109},
		{"Drylands LviI 1984\n", 1984},
		{"Forest ivI 42", 42},
		{"Rocklands Lv1I922", 922},
		{"Rocklands Lv1927", 927},
		{"Rocklands Lvl1927", 1927},
		{"Rocklands LvI1927", 1927},
		{"Rocklands Lv11927", 1927},
		{"Rocklands Lv1", 0},
		{"Rocklands Lv10", 0},
		{"Rocklands Lv1 927", 0},
		{"Rocklands Lv1II927", 0},
		{"Rocklands Lv1927 Lv1928", 0},
		{"Rocklands notLv1927", 0},
		{"o TundraLlvi2 03", 0},
		{"o Tundralvl2 09", 0},
		{"Desert 2109", 0},
		{"Desert LVIL 0", 0},
		{"Desert LVIL -2109", 0},
		{"Desert LVIL 2109 extra", 0},
		{"DesertLVIL 2109", 2109},
		{"Desert LVIII 2109", 0},
		{"", 0},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			fakeMercenaryTesseract(t, tc.raw)
			zone, err := readProgressionZone(context.Background(), image.NewRGBA(image.Rect(0, 0, 640, 360)))
			if tc.want == 0 {
				if err == nil {
					t.Fatalf("invalid zone label accepted: %q -> %d", tc.raw, zone)
				}
			} else if err != nil || zone != tc.want {
				t.Fatalf("%q: zone=%d error=%v, want %d", tc.raw, zone, err, tc.want)
			}
		})
	}
}

func TestProgressionZoneOnBrightScenery(t *testing.T) {
	requireAncientOCR(t)
	// At a lower white threshold the final 6 joins the snow at the crop
	// boundary and is discarded, leaving the plausible but wrong zone 172.
	label := loadTestImage(t, "../../testdata/zone-tundra.png")
	screen := image.NewRGBA(image.Rect(0, 0, 3408, 1917))
	region := progressionZoneRegion(screen)
	if region.Size() != label.Bounds().Size() {
		t.Fatalf("zone crop %v does not match fixture %v", region, label.Bounds())
	}
	draw.Draw(screen, region, label, label.Bounds().Min, draw.Src)
	if zone, err := readProgressionZone(t.Context(), screen); err != nil || zone != 1726 {
		t.Fatalf("Tundra: zone=%d, err=%v, want 1726", zone, err)
	}
}

func TestCompactProgressionZone(t *testing.T) {
	requireAncientOCR(t)
	for _, tc := range []struct {
		file        string
		width, zone int
	}{
		{"hero-owned-disabled.png", 640, 5707},
		{"hero-owned-disabled.png", 1920, 5707},
		{"hero-panel-max.png", 640, 5595},
		{"fish-over-scrollbar.png", 640, 8171},
		{"hero-economy-x1.png", 960, 6344},
		{"hero-gog-before.png", 960, 2404},
		{"hero-scrollbar-before.png", 1152, 8127},
	} {
		s := exportFixture(t, tc.file, tc.width)
		if zone, err := readProgressionZone(t.Context(), s); err != nil || zone != tc.zone {
			t.Errorf("%s width=%d: zone=%d, err=%v, want %d", tc.file, tc.width, zone, err, tc.zone)
		}
	}
}

func TestProgressionDamageRequiresBothAmounts(t *testing.T) {
	if value, ok := progressionDamage("4.612e135 DPS (idle)\r\n1.118e136 Click Damage\r\n"); !ok || math.Abs(value-136-math.Log10(1.118)) > 0.001 {
		t.Fatalf("damage=%f, known=%t", value, ok)
	}
	for _, raw := range []string{
		"4.6126136 DPS (idle)\n1. 1180136 Click Damage",
		"4.612e135 DPS\n1.1180136 Click Damage",
		"4.612e135 DPS\n1 118e136 Click Damage",
		"4.612e135 DPS\n1.118e136 DPS",
		"4.612e135 DPS",
		"4.612e135 DPS\n1.118e136 Click Damage\n42",
	} {
		if _, ok := progressionDamage(raw); ok {
			t.Errorf("accepted ambiguous damage %q", raw)
		}
	}
}

func TestCompactProgressionWithoutDamage(t *testing.T) {
	requireAncientOCR(t)
	s := exportFixture(t, "hero-tsuchi-x1.png", 960)
	f := gameFrame{image: s, context: gameContext{known: true, heroes: true}}
	visible, err := readProgressionState(t.Context(), f, [9]skillState{}, false)
	if err != nil || !visible.DamageKnown || math.Abs(visible.Damage-819-math.Log10(2.502)) > .001 {
		t.Fatalf("compact damage=%+v err=%v", visible, err)
	}

	covered := compactCrop(s, s.Bounds())
	draw.Draw(covered, image.Rect(30, 128, 172, 170), image.Black, image.Point{}, draw.Src)
	f.image = covered
	var skills [9]skillState
	for _, key := range []int{1, 2, 3, 7} {
		skills[key-1] = skillState{Known: true, Active: true}
	}
	got, err := readProgressionState(t.Context(), f, skills, false)
	if err != nil || !got.Known || got.Enabled || got.Zone != 12654 || got.DamageKnown || !got.FullCombat {
		t.Fatalf("lost progression with obscured damage: %+v, %v", got, err)
	}
	var planner progressionPlanner
	now := time.Now()
	if !planner.observe(got, now) {
		t.Fatal("missing damage blocked initial progression")
	}
	planner.wallZone, planner.wallFullCombat, planner.wallBuffs = 12655, true, got.Buffs
	planner.wallDamageKnown, planner.wallDamage = true, -1
	if planner.observe(got, now.Add(time.Minute)) {
		t.Fatal("missing damage triggered a growth retry")
	}
	draw.Draw(covered, progressionZoneRegion(covered), image.Black, image.Point{}, draw.Src)
	if _, err := readProgressionState(t.Context(), f, skills, false); err == nil {
		t.Fatal("accepted a missing zone")
	}
}

func TestProgressionScreen(t *testing.T) {
	for _, tc := range []struct {
		path    string
		enabled bool
		zone    int
		damage  float64
		buffs   uint8
	}{
		{"hero-scrollbar-before.png", true, 8127, 0, 0}, {"fish-over-scrollbar.png", true, 8171, 0, 0},
		{"hero-owned-disabled.png", true, 5707, 0, 0}, {"hero-economy-x1.png", true, 6344, 0, 0}, {"hero-panel-max.png", true, 5595, 349 + math.Log10(4.505), 0},
		{"hero-tsuchi-x1.png", false, 12654, 819 + math.Log10(2.502), 2 | 32}, {"hero-gog-before.png", false, 2404, 158 + math.Log10(6.893), 0}, {"hero-gog-tooltip.png", false, 2404, 289 + math.Log10(1.168), 0},
	} {
		original := loadTestImage(t, "../../testdata/"+tc.path)
		for _, divisor := range []int{1, 2} {
			screen := image.NewRGBA(image.Rect(0, 0, original.Bounds().Dx()/divisor, original.Bounds().Dy()/divisor))
			xdraw.CatmullRom.Scale(screen, screen.Bounds(), original, original.Bounds(), draw.Src, nil)
			known, enabled, err := progressionMode(screen)
			if err != nil || !known || enabled != tc.enabled {
				t.Errorf("%s /%d known=%t enabled=%t err=%v", tc.path, divisor, known, enabled, err)
			}
		}
		if _, err := exec.LookPath("tesseract"); err != nil {
			if os.Getenv("REQUIRE_OCR_TESTS") == "1" {
				t.Fatal(err)
			}
			continue
		}
		for _, divisor := range []int{1, 2} {
			screen := image.NewRGBA(image.Rect(0, 0, original.Bounds().Dx()/divisor, original.Bounds().Dy()/divisor))
			xdraw.CatmullRom.Scale(screen, screen.Bounds(), original, original.Bounds(), draw.Src, nil)
			skills, skillErr := readSkillStates(context.Background(), screen)
			if skillErr != nil {
				t.Fatal(skillErr)
			}
			state, err := readProgressionState(context.Background(), gameFrame{image: screen, context: gameContext{heroes: true}}, skills, false)
			wantDamageKnown := !tc.enabled || tc.zone%5 == 0
			if err != nil || !state.Known || state.Enabled != tc.enabled || state.Zone != tc.zone || state.DamageKnown != wantDamageKnown || math.Abs(state.Damage-tc.damage) > .001 || state.Buffs != tc.buffs {
				t.Errorf("%s /%d state=%+v err=%v", tc.path, divisor, state, err)
			}
		}
	}
	screen := loadTestImage(t, "../../testdata/hero-tsuchi-x1.png")
	covered := image.NewRGBA(screen.Bounds())
	draw.Draw(covered, covered.Bounds(), screen, screen.Bounds().Min, draw.Src)
	draw.Draw(covered, image.Rect(2430, 360, 2560, 480), image.NewUniform(color.Black), image.Point{}, draw.Src)
	for _, invalid := range []image.Image{nil, image.NewRGBA(image.Rect(0, 0, 2560, 1440)), covered} {
		known, _, err := progressionMode(invalid)
		if err != nil || known {
			t.Fatalf("unknown UI accepted: %t %v", known, err)
		}
	}
}

func TestProgressionModeAt640(t *testing.T) {
	for _, test := range []struct {
		path    string
		enabled bool
	}{{"../../testdata/hero-panel-max.png", true}, {"../../testdata/hero-tsuchi-x1.png", false}} {
		im := mercenaryScaled(t, test.path, 4)
		known, enabled, err := progressionMode(im)
		if err != nil || !known || enabled != test.enabled {
			t.Fatalf("%s: known=%t enabled=%t err=%v", test.path, known, enabled, err)
		}
		for _, size := range []image.Point{{639, 360}, {640, 359}} {
			clipped := compactCrop(im, image.Rectangle{Max: size})
			if known, _, err := progressionMode(clipped); err != nil || known {
				t.Fatalf("undersized progression HUD accepted: %v err=%v", size, err)
			}
		}
		covered := image.NewRGBA(im.Bounds())
		draw.Draw(covered, covered.Bounds(), im, im.Bounds().Min, draw.Src)
		draw.Draw(covered, image.Rect(607, 90, 640, 120), image.NewUniform(color.Black), image.Point{}, draw.Src)
		if known, _, err := progressionMode(covered); err != nil || known {
			t.Fatalf("covered 640px progression control accepted: known=%t err=%v", known, err)
		}
	}
}

func TestProgressionCombatContinuity(t *testing.T) {
	for _, scenario := range []string{"continuous expiry", "gap after proof", "gap before fallback", "unknown", "cancelled context", "new attempt", "delayed analysis"} {
		t.Run(scenario, func(t *testing.T) {
			now := time.Unix(1000, 0)
			boss := progressionState{Known: true, Enabled: true, Zone: 110, FullCombat: true}
			farm := progressionState{Known: true, Zone: 109}
			p := progressionPlanner{}
			p.observe(boss, now)
			p.observe(boss, now.Add(2*time.Second))
			failedAt := now.Add(4 * time.Second)
			switch scenario {
			case "continuous expiry":
				boss.FullCombat = false
				for sec := 3; sec <= 30; sec++ {
					p.observe(boss, now.Add(time.Duration(sec)*time.Second))
				}
				failedAt = now.Add(31 * time.Second)
			case "gap after proof":
				p.observe(boss, now.Add(13*time.Second))
				failedAt = now.Add(14 * time.Second)
			case "gap before fallback":
				failedAt = now.Add(13 * time.Second)
			case "unknown":
				p.observe(progressionState{}, now.Add(3*time.Second))
			case "cancelled context":
				p.invalidateCombat()
			case "new attempt":
				p.observe(farm, now.Add(3*time.Second))
				p.observe(boss, now.Add(4*time.Second))
				failedAt = now.Add(5 * time.Second)
			case "delayed analysis":
				p = progressionPlanner{}
				boss.observedAt = now
				p.observe(boss, now.Add(100*time.Second))
				boss.observedAt = now.Add(time.Second)
				p.observe(boss, now.Add(102*time.Second))
				farm.observedAt = now.Add(2 * time.Second)
				failedAt = now.Add(103 * time.Second)
			}
			p.observe(farm, failedAt)
			if p.wallZone != 110 || p.wallFullCombat != (scenario == "continuous expiry") {
				t.Fatalf("wall=%d fullCombat=%t", p.wallZone, p.wallFullCombat)
			}
		})
	}
}

func TestProgressionAllCombatBuffRetries(t *testing.T) {
	now := time.Unix(1000, 0)
	var states [9]skillState
	for _, key := range []int{1, 2, 3, 7} {
		states[key-1] = skillState{Known: true, Active: true}
	}
	for _, key := range []int{1, 2, 3, 7} {
		t.Run(string(rune('0'+key)), func(t *testing.T) {
			p := progressionPlanner{}
			boss := progressionState{Known: true, Enabled: true, Zone: 110, FullCombat: true, Buffs: progressionBuffs(states)}
			p.observe(boss, now)
			p.observe(boss, now.Add(2*time.Second))
			farm := boss
			farm.Zone, farm.Enabled = 109, false
			if p.observe(farm, now.Add(3*time.Second)) {
				t.Fatal("unchanged failed full combat retried")
			}
			stronger := states
			stronger[key-1].Energized = true
			farm.Buffs = progressionBuffs(stronger)
			if !p.observe(farm, now.Add(4*time.Second)) {
				t.Fatal("new energized combat buff ignored")
			}
			boss.Buffs = farm.Buffs
			p.observe(boss, now.Add(5*time.Second))
			p.observe(boss, now.Add(7*time.Second))
			if p.observe(farm, now.Add(8*time.Second)) || p.observe(farm, now.Add(3*time.Minute)) {
				t.Fatal("already tried energized window retried")
			}
		})
	}
}

func TestProgressionPlanner(t *testing.T) {
	now := time.Unix(1000, 0)
	farm := progressionState{Known: true, Zone: 109, Damage: 100, DamageKnown: true}
	p := progressionPlanner{}
	if !p.observe(farm, now) {
		t.Fatal("startup farm should enable once")
	}
	boss := farm
	boss.Zone = 110
	boss.Enabled = true
	boss.Buffs = 1
	boss.Damage = 101
	if p.observe(boss, now) {
		t.Fatal("already enabled")
	}
	if p.observe(farm, now) || p.wallZone != 110 || p.failures != 1 {
		t.Fatalf("failed boss not retained: %+v", p)
	}
	if p.observe(farm, now.Add(2*time.Minute)) {
		t.Fatal("unchanged damage retried")
	}
	sameBuff := farm
	sameBuff.Buffs = 1
	if p.observe(sameBuff, now.Add(2*time.Minute)) {
		t.Fatal("same expired buff retried")
	}
	growth := farm
	growth.Damage = 101 + math.Log10(2) + 0.001
	if p.observe(growth, now.Add(30*time.Second)) {
		t.Fatal("cooldown ignored")
	}
	if !p.observe(growth, now.Add(2*time.Minute)) {
		t.Fatal("damage growth ignored")
	}
	stronger := farm
	stronger.Buffs = 5
	if !p.observe(stronger, now.Add(2*time.Minute)) {
		t.Fatal("new energized buff ignored")
	}
	boss.Buffs = 5
	boss.Damage = growth.Damage
	p.observe(boss, now.Add(2*time.Minute))
	p.observe(farm, now.Add(3*time.Minute))
	if p.failures != 2 || !p.nextAttempt.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("repeated failure backoff: %+v", p)
	}
	if p.observe(stronger, now.Add(6*time.Minute)) {
		t.Fatal("already tried energized buff retried")
	}
	advanced := boss
	advanced.Zone = 111
	p.observe(advanced, now.Add(6*time.Minute))
	if p.wallZone != 0 || p.failures != 0 {
		t.Fatal("passed boss retains wall")
	}
	reset := farm
	reset.Zone = 1
	if !p.observe(reset, now.Add(6*time.Minute)) || p.wallZone != 0 {
		t.Fatal("reset does not enable progression")
	}
	if p.observe(progressionState{}, now.Add(7*time.Minute)) {
		t.Fatal("unknown UI acted")
	}
}

func TestProgressionInput(t *testing.T) {
	for _, scenario := range []string{"enable", "already enabled", "unknown", "missed toggle", "external toggle", "pause during read", "pause during confirmation", "missed boss frame"} {
		t.Run(scenario, func(t *testing.T) {
			now := time.Now()
			controls := pauseControl{}
			generation := controls.snapshot()
			p := progressionPlanner{}
			state := progressionState{Known: scenario != "unknown", Enabled: scenario == "already enabled", Zone: 109, Damage: 100, DamageKnown: true}
			if scenario == "missed boss frame" {
				p = progressionPlanner{seen: true, lastZone: 109, wallZone: 110, wallDamage: 100, wallDamageKnown: true}
				state.Buffs = 1
			}
			if scenario == "pause during read" {
				controls.toggle()
				controls.toggle()
			}
			controls.runClick(context.Background(), generation, func() error { p.observeFrame(state, 1, now); return nil })
			if scenario == "external toggle" {
				state.Enabled = true
				p.observeFrame(state, 2, now)
			}
			want := scenario == "enable" || scenario == "missed toggle" || scenario == "pause during confirmation" || scenario == "missed boss frame"
			if p.wantAction != want {
				t.Fatalf("wantAction=%t, expected %t", p.wantAction, want)
			}
			if !want {
				return
			}
			p.sent(state, 2, now)
			if scenario == "pause during confirmation" {
				controls.toggle()
				controls.toggle()
			}
			for i := 0; i < 3; i++ {
				after := state
				after.Enabled = scenario != "missed toggle"
				controls.runClick(context.Background(), generation, func() error { p.observeFrame(after, uint64(i+3), now.Add(time.Second)); return nil })
			}
			if scenario == "missed toggle" && (p.pending != nil || p.wantAction || !p.nextAttempt.Equal(now.Add(30*time.Second))) {
				t.Fatal("missed toggle lost its backoff")
			}
			if scenario == "pause during confirmation" && p.pending == nil {
				t.Fatal("stale confirmation consumed")
			}
			if scenario == "missed boss frame" {
				state.Enabled = false
				state.Buffs = 0
				p.observe(state, now.Add(2*time.Second))
				state.Buffs = 1
				if p.observe(state, now.Add(2*time.Minute)) {
					t.Fatal("forgot previously tried buff")
				}
			}
		})
	}
}

func TestProgressionUsesDamageOnlyOnHeroes(t *testing.T) {
	requireAncientOCR(t)
	outsiders := loadTestImage(t, "../../testdata/outsiders-bottom.png")
	ctx := t.Context()
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{progression: readProgressionState}, pipelineOptions{progression: true})
	for _, tc := range []struct {
		path    string
		enabled bool
		zone    int
	}{
		{"hero-tsuchi-x1.png", false, 12654},
		{"hero-panel-max.png", true, 5595},
	} {
		t.Run(tc.path, func(t *testing.T) {
			heroes := loadTestImage(t, "../../testdata/"+tc.path)
			other := image.NewRGBA(heroes.Bounds())
			draw.Draw(other, other.Bounds(), heroes, heroes.Bounds().Min, draw.Src)
			// Keep the same combat HUD while switching the left panel.
			panel := image.Rect(0, 0, other.Bounds().Dx()*46/100, other.Bounds().Dy())
			draw.Draw(other, panel, outsiders, outsiders.Bounds().Min, draw.Src)
			for i, screen := range []image.Image{other, heroes} {
				c, err := recognizedGame(screen)
				if err != nil || !c.known || c.heroes != (i == 1) || c.outsiders != (i == 0) {
					t.Fatalf("tab %d: %+v, %v", i, c, err)
				}
				job := analysisJob{frame: gameFrame{image: screen, context: c}}
				for _, key := range []int{1, 2, 3, 7} {
					job.skills[key-1] = skillState{Known: true, Active: true}
				}
				result := p.analyze(ctx, progressionAnalysis, job)
				s := result.progression
				if result.err != nil || !s.Known || s.Enabled != tc.enabled || s.Zone != tc.zone || !s.FullCombat || s.Buffs == 0 || s.DamageKnown != c.heroes {
					t.Errorf("tab %d: state=%+v err=%v", i, s, result.err)
				}
			}
		})
	}
}
