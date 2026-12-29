package bot

import (
	"context"
	"image"
	"testing"
	"time"
)

func clickerPreparationFrame(t *testing.T) gameFrame {
	t.Helper()
	f := startupFrame(t, "../../testdata/hero-startup-zero.png")
	f.id, f.generation, f.layout = 10, 2, 3
	return f
}

func TestClickerReserveNativePools(t *testing.T) {
	for _, tc := range []struct {
		path string
		pool autoClickerPool
	}{
		{"../../testdata/hero-startup-zero.png", autoClickerPool{known: true, available: 3, total: 3}},
		{"../../testdata/hero-startup-bottom-hire.png", autoClickerPool{known: true, available: 1, total: 3}},
		{"../../testdata/hero-economy-x1.png", autoClickerPool{known: true, total: 3}},
		{"../../testdata/autoclicker-snow.png", autoClickerPool{known: true, total: 3}},
		{"../../testdata/hero-panel-max.png", autoClickerPool{known: true, total: 3}},
		{"../../testdata/hero-startup-clipped-price.png", autoClickerPool{known: true, total: 3}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			f := startupFrame(t, tc.path)
			pool, err := readAutoClickerPool(context.Background(), f)
			if err != nil || pool != tc.pool {
				t.Fatalf("native pool=%+v, want %+v: %v", pool, tc.pool, err)
			}
			p := autoClickerPlanner{}
			p.beginIdlePreparation(f)
			f.id++
			p.observe(f, pool, f.at)
			if ready := p.idlePreparationReady(f, pool); ready != (pool.known && pool.available > 0) {
				t.Fatalf("native free pool readiness=%t: %+v", ready, pool)
			}
		})
	}
}

func TestClickerReserveKeepsLastFreeForBothTargets(t *testing.T) {
	f := clickerPreparationFrame(t)
	b := f.context.bounds
	monster, footer := image.Pt(b.Dx()*3/4, b.Dy()/2), image.Pt(b.Dx()*34/100, b.Dy()*9/10)
	for _, total := range []int{1, 3} {
		pool := autoClickerPool{known: true, available: 1, total: total}
		p := autoClickerPlanner{footerAttempted: true}
		before, ok := p.command(f, pool, autoClickerMonster, monster)
		if !ok {
			t.Fatal("default Active combat policy changed")
		}
		p.beginIdlePreparation(f)
		if p.commandAllowed(before) {
			t.Fatal("queued Active command can consume the newly reserved clicker")
		}
		for target, point := range map[autoClickerTarget]image.Point{autoClickerMonster: monster, autoClickerUpgrades: footer} {
			if _, ok := p.command(f, pool, target, point); ok {
				t.Fatalf("target %d consumed the last free clicker", target)
			}
		}
		p.endIdlePreparation()
		if _, ok := p.command(f, pool, autoClickerMonster, monster); !ok || !p.commandAllowed(before) {
			t.Fatal("ending preparation did not restore Active policy")
		}
	}
	// Two spare placements may proceed; both acknowledge before reporting ready.
	p := autoClickerPlanner{}
	p.beginIdlePreparation(f)
	pool := autoClickerPool{known: true, available: 3, total: 3}
	for _, target := range []autoClickerTarget{autoClickerMonster, autoClickerUpgrades} {
		point := monster
		if target == autoClickerUpgrades {
			point = footer
		}
		a, ok := p.command(f, pool, target, point)
		if !ok {
			t.Fatal("spare clicker unnecessarily withheld")
		}
		p.sent(a, f.at)
		if !p.commandAllowed(a) || p.idlePreparationReady(f, pool) {
			t.Fatal("policy rejected its own submitted command or readiness ignored it")
		}
		f.id++
		f.at = f.at.Add(time.Second)
		pool.available--
		p.observe(f, pool, f.at)
	}
	if !p.idlePreparationReady(f, pool) || !p.upgrades {
		t.Fatal("remaining free clicker not ready after acknowledged placements")
	}
	for target, point := range map[autoClickerTarget]image.Point{autoClickerMonster: monster, autoClickerUpgrades: footer} {
		if _, ok := p.command(f, pool, target, point); ok {
			t.Fatal("acknowledged placements reclaimed idle reserve")
		}
	}
}

func TestClickerReserveReadinessRequiresFreshObservation(t *testing.T) {
	f := clickerPreparationFrame(t)
	pool := autoClickerPool{known: true, available: 1, total: 3}
	p := autoClickerPlanner{}
	p.observe(f, pool, f.at)
	p.beginIdlePreparation(f)
	if p.idlePreparationReady(f, pool) {
		t.Fatal("preparation trusted an observation taken before activation")
	}
	f.id++
	p.observe(f, pool, f.at)
	if !p.idlePreparationReady(f, pool) {
		t.Fatal("fresh recognized free clicker not ready")
	}
	// Repeated activation is idempotent; a periodic planner cannot move the barrier forever.
	p.beginIdlePreparation(f)
	if !p.idlePreparationReady(f, pool) {
		t.Fatal("repeated activation discarded fresh readiness")
	}
	for _, mutation := range []func(*gameFrame){
		func(f *gameFrame) { f.generation++ },
		func(f *gameFrame) { f.layout++ },
		func(f *gameFrame) { f.context.saveMenu = true },
		func(f *gameFrame) { f.image = image.NewRGBA(f.image.Bounds()) },
	} {
		current := f
		mutation(&current)
		if p.idlePreparationReady(current, pool) {
			t.Fatal("stale/covered/different-scene observation accepted")
		}
	}
	for _, unknown := range []autoClickerPool{{}, {known: true, total: 3}, {known: true}, {known: true, available: 2, total: 3}} {
		if p.idlePreparationReady(f, unknown) {
			t.Fatal("unknown, exhausted or unreconciled pool accepted")
		}
	}
	p.endIdlePreparation()
	if p.idlePreparationReady(f, pool) {
		t.Fatal("inactive preparation reports ready")
	}
	p.beginIdlePreparation(f)
	if p.idlePreparationReady(f, pool) {
		t.Fatal("new preparation reused old readiness")
	}
}

func TestClickerReserveSurvivesRepairAndPause(t *testing.T) {
	f := clickerPreparationFrame(t)
	pool := autoClickerPool{known: true, available: 1, total: 3}
	p := autoClickerPlanner{blocked: true, footerAttempted: true, footerPasses: 1}
	p.beginIdlePreparation(f)
	p.interrupt()
	f.id++
	f.at = f.at.Add(5 * time.Minute)
	if !p.recover(f, pool) {
		t.Fatal("periodic repair did not clear placement failure")
	}
	monster := image.Pt(f.context.bounds.Dx()*3/4, f.context.bounds.Dy()/2)
	footer := image.Pt(f.context.bounds.Dx()*34/100, f.context.bounds.Dy()*9/10)
	for target, point := range map[autoClickerTarget]image.Point{autoClickerMonster: monster, autoClickerUpgrades: footer} {
		if _, ok := p.command(f, pool, target, point); ok {
			t.Fatal("five-minute repair reclaimed reserve")
		}
	}
	if !p.idlePreparationReady(f, pool) {
		t.Fatal("fresh repair lost preparation policy")
	}
	p.endIdlePreparation()
	if _, ok := p.command(f, pool, autoClickerUpgrades, footer); !ok {
		t.Fatal("cancellation/outcome did not restore ordinary footer assignment")
	}
}

func TestClickerReserveDoesNotForgetSubmittedOrUncertainPlacement(t *testing.T) {
	base := clickerPreparationFrame(t)
	t.Chdir(t.TempDir())
	for _, confirmed := range []bool{true, false} {
		f := base
		pool := autoClickerPool{known: true, available: 1, total: 1}
		p := autoClickerPlanner{}
		monster := image.Pt(f.context.bounds.Dx()*3/4, f.context.bounds.Dy()/2)
		a, ok := p.command(f, pool, autoClickerMonster, monster)
		if !ok {
			t.Fatal("missing initial Active command")
		}
		p.sent(a, f.at)
		p.beginIdlePreparation(f)
		p.interrupt()
		f.id++
		f.at = f.at.Add(time.Second)
		p.observe(f, pool, f.at)
		if p.pending == nil || p.idlePreparationReady(f, pool) {
			t.Fatal("activation/F8 forgot previously submitted placement")
		}
		pending := p.pending
		p.endIdlePreparation()
		if p.pending != pending {
			t.Fatal("cancelling preparation forgot submitted placement")
		}
		if _, ok := p.command(f, pool, autoClickerMonster, monster); ok {
			t.Fatal("restored Active policy replayed unreconciled input")
		}
		p.beginIdlePreparation(f)
		f.id++
		f.at = f.at.Add(6 * time.Second)
		if confirmed {
			pool.available = 0
		}
		p.observe(f, pool, f.at)
		if p.pending != nil || p.idlePreparationReady(f, pool) {
			t.Fatal("exhausted/uncertain placement was declared ready")
		}
		blocked := p.blocked
		p.endIdlePreparation()
		if p.blocked != blocked {
			t.Fatal("ending reserve erased uncertain Active placement history")
		}
	}
}

func TestClickerReserveRejectsSupersededPool(t *testing.T) {
	f := clickerPreparationFrame(t)
	pool := autoClickerPool{known: true, available: 1, total: 3}
	p := autoClickerPlanner{}
	p.beginIdlePreparation(f)
	f.id++
	p.observe(f, pool, f.at)
	if !p.idlePreparationReady(f, pool) {
		t.Fatal("fresh recognized pool was not ready")
	}
	f.id++
	p.observe(f, autoClickerPool{}, f.at)
	if p.idlePreparationReady(f, pool) {
		t.Fatal("an unreadable newer observation retained stale readiness")
	}
	f.id++
	p.observe(f, pool, f.at)
	if !p.idlePreparationReady(f, pool) {
		t.Fatal("fresh recognition did not restore readiness")
	}
}

func TestClickerReserveWaitsForAmbiguousFooterRecovery(t *testing.T) {
	f := clickerPreparationFrame(t)
	t.Chdir(t.TempDir())
	pool := autoClickerPool{known: true, available: 2, total: 3}
	footer := image.Pt(f.context.bounds.Dx()*34/100, f.context.bounds.Dy()*9/10)
	p := autoClickerPlanner{}
	p.beginIdlePreparation(f)
	a, ok := p.command(f, pool, autoClickerUpgrades, footer)
	if !ok {
		t.Fatal("spare footer placement not planned")
	}
	p.sent(a, f.at)
	f.id++
	f.at = f.at.Add(6 * time.Second)
	p.observe(f, pool, f.at)
	if p.pending != nil || p.blocked || !p.uncertainFooter || p.idlePreparationReady(f, pool) {
		t.Fatal("ambiguous footer placement was declared ready or blocked ordinary monster input")
	}
	p.interrupt()
	p.endIdlePreparation()
	p.beginIdlePreparation(f)
	f.id++
	p.observe(f, pool, f.at)
	if p.idlePreparationReady(f, pool) {
		t.Fatal("F8 or reactivation erased footer ambiguity")
	}
	f.id++
	if !p.recover(f, pool) || !p.idlePreparationReady(f, pool) {
		t.Fatal("fresh periodic recovery did not reconcile ambiguous footer")
	}
}
