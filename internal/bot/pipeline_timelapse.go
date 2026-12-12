package bot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/rubybudget"
	"clicker-heroes-bot/internal/timelapse"
)

// The queue owner reconciles accepted receipts and holds at most one temporary
// clicker reservation. Forecast workers never own input or ledger access.
type timelapseRun struct {
	budget    *rubyBudget
	jobs      chan analysisJob
	resetZone int
	check     *timelapseCheck
}

type timelapseSource struct {
	wallet ancientcalc.TimelapseState
	err    error
	data   []byte
}

type timelapseJob struct {
	data  []byte
	build ancientcalc.BuildOptions
	rate  float64
}

func (j *timelapseJob) calculate(ctx context.Context) (*timelapsePreview, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	result, err := calculateTimelapsePreview(ctx, j.data, j.build, j.rate)
	return &result, err
}

type timelapseCheck struct {
	source               gameFrame
	exportedAt, deadline time.Time
	saveHash             string
	wallet               ancientcalc.TimelapseState
	limits               rubybudget.Snapshot
	budgetErr            error
	waitingForPool       bool
}

func configureTimelapse(mode string, enabled bool, allowance, reserve, capPerRun uint64, outputs ...string) (*timelapseRun, error) {
	if !enabled {
		if allowance != 0 || reserve != 0 || capPerRun != 0 {
			return nil, errors.New("ruby limits require -timelapse")
		}
		return nil, nil
	}
	if mode != "run" {
		return nil, errors.New("-timelapse requires run mode")
	}
	if allowance == 0 {
		if reserve != 0 || capPerRun != 0 {
			return nil, errors.New("ruby limits require a positive -ruby-budget")
		}
		return &timelapseRun{}, nil
	}
	if capPerRun == 0 {
		capPerRun = allowance
	}
	const maxWallet = 1<<53 - 1
	if capPerRun > allowance || allowance > maxWallet || reserve > maxWallet {
		return nil, errors.New("invalid ruby limits: check total budget, per-Ascension cap and reserve")
	}
	path := filepath.Join("artifacts", "ruby-budget.json")
	for _, output := range outputs {
		if output == "" {
			continue
		}
		for _, protected := range []string{path, path + ".lock"} {
			a, err := filepath.Abs(output)
			if err != nil {
				return nil, err
			}
			b, err := filepath.Abs(protected)
			if err != nil {
				return nil, err
			}
			info, _ := os.Stat(a)
			file, _ := os.Stat(b)
			if strings.EqualFold(a, b) || info != nil && file != nil && os.SameFile(info, file) {
				return nil, errors.New("output path conflicts with the ruby budget ledger")
			}
		}
	}
	return &timelapseRun{budget: &rubyBudget{config: rubybudget.Config{
		Path: path, InitialAllowance: allowance, ProtectedBalance: reserve, PerAscensionCap: capPerRun,
	}}}, nil
}

func (p *gamePipeline) cancelTimelapseCheck() {
	if t := p.options.timelapse; t != nil && t.check != nil {
		if t.check.waitingForPool {
			p.clickers.endIdlePreparation()
		}
		t.check = nil
	}
}

func (p *gamePipeline) interruptTimelapse() {
	if t := p.options.timelapse; t != nil {
		p.cancelTimelapseCheck()
		t.resetZone = 0
	}
}

// A changed counter alone can be a Quick Ascension. Only an owned reset
// observed at zone one can change the ledger's per-Ascension spending bucket.
func (p *gamePipeline) timelapseReset() {
	if t := p.options.timelapse; t != nil {
		p.cancelTimelapseCheck()
		t.resetZone = 1
	}
}

func (p *gamePipeline) acceptTimelapseSave(result exportResult, source gameFrame, now time.Time) {
	t := p.options.timelapse
	if t == nil {
		return
	}
	s := result.forecast
	resetZone := t.resetZone
	t.resetZone = 0
	if s == nil || result.at.IsZero() || result.at.After(now) || now.Sub(result.at) > 30*time.Second ||
		source.id == 0 || source.generation != p.generation || source.layout != p.layout ||
		source.context != p.frame.context || source.context.window == "" || source.context.window == "!outside-game" {
		return
	}
	if s.err != nil {
		fmt.Println("Timelapse wallet unavailable:", s.err)
		return
	}
	c := &timelapseCheck{source: source, wallet: s.wallet, exportedAt: result.at, deadline: result.at.Add(30 * time.Second)}
	c.source.image = nil
	if t.budget != nil {
		c.limits, c.budgetErr = t.budget.observe(s.wallet, resetZone)
		if c.budgetErr != nil {
			fmt.Println("Timelapse budget unavailable:", c.budgetErr)
		}
	}
	if len(s.data) == 0 || t.jobs == nil || p.prestige.exclusive() || p.prestige.holdAncients() {
		return
	}
	if result.ascension != nil {
		c.saveHash = result.ascension.SaveHash
	} else if result.plan != nil {
		c.saveHash = result.plan.SaveHash
	} else if result.gilds != nil {
		c.saveHash = result.gilds.SaveHash
	}
	if c.saveHash == "" {
		fmt.Println("Timelapse: no verified source for this export")
		return
	}
	o := p.options.export
	t.check = c
	replaceJob(t.jobs, analysisJob{frame: c.source, forecast: &timelapseJob{
		data: s.data, rate: p.metrics.returnRate.zonesPerHour(),
		build: ancientcalc.BuildOptions{Mode: ancientcalc.HybridBuild, Reserve: o.reserve, SkillRate: o.skillRate, Beyond8k: o.beyond8k},
	}})
}

func (p *gamePipeline) expireTimelapseCheck(now time.Time) {
	t := p.options.timelapse
	if t == nil || t.check == nil {
		return
	}
	c := t.check
	if !now.Before(c.deadline) || c.source.generation != p.generation || c.source.layout != p.layout ||
		c.source.context != p.frame.context || p.export.requested || p.ascension.active || p.prestige.exclusive() {
		if c.waitingForPool {
			fmt.Println("Timelapse: free clicker unverified, releasing temporary hold")
		}
		p.cancelTimelapseCheck()
	}
}

func (c *timelapseCheck) budgetStatus(cost uint64) string {
	if c.budgetErr != nil {
		return c.budgetErr.Error()
	}
	if c.limits.InitialAllowance == 0 {
		return "no allowance"
	}
	if err := c.limits.Check(cost, c.wallet.AscensionID, c.wallet.Rubies); err != nil {
		return err.Error()
	}
	return "within limits"
}

func (p *gamePipeline) acceptTimelapseForecast(out observation, now time.Time) {
	p.expireTimelapseCheck(now)
	t := p.options.timelapse
	if t == nil || t.check == nil || t.check.waitingForPool || t.check.source.id != out.frame.id || out.frame.generation != p.generation {
		return
	}
	c := t.check
	v := out.forecast
	if out.err != nil {
		fmt.Println("Timelapse forecast unavailable:", out.err)
		p.cancelTimelapseCheck()
		return
	}
	if v == nil || v.Hybrid.SaveHash != c.saveHash || v.State.ProfileID != c.wallet.ProfileID ||
		v.State.AscensionID != c.wallet.AscensionID || v.State.Zone != c.wallet.Zone || v.State.Rubies != c.wallet.Rubies ||
		v.State.Build != c.wallet.Build || v.State.AutoClickers != c.wallet.AutoClickers || v.Gilds != nil && v.Gilds.SaveHash != c.saveHash {
		p.cancelTimelapseCheck()
		return
	}
	if q := v.QuickAscension; q != nil && q.RushWindow {
		fmt.Printf("Quick Ascension preview: ~%s Hero Souls for %d rubies, %s. Shop input disabled.\n", q.HeroSoulsEstimate, q.Rubies, c.budgetStatus(q.Rubies))
	}
	if len(v.Forecast.Rows) == 0 || v.Forecast.Rows[0].Hours == 0 {
		fmt.Println("Timelapse: ordinary progression first")
		p.cancelTimelapseCheck()
		return
	}
	row := v.Forecast.Rows[0]
	fmt.Println(c.summary(v, row))
	level, err := ancientcalc.Value(v.State.Ancients["32"])
	if row.Rubies <= 0 || v.State.Rubies < uint64(row.Rubies) || c.budgetErr != nil || t.budget != nil && c.limits.Check(uint64(row.Rubies), v.State.AscensionID, v.State.Rubies) != nil {
		p.cancelTimelapseCheck()
		return
	}
	if err != nil || level.Sign() <= 0 || v.State.AutoClickers < 1 || !p.options.autoClickers || !bootstrapHeroes(p.frame.context) ||
		p.frame.context.overlayOpen() || p.clickers.pending != nil || p.relic.active || p.ancient.active {
		fmt.Println("Timelapse: Nogardnit or a free clicker could not be verified")
		p.cancelTimelapseCheck()
		return
	}
	p.clickers.beginIdlePreparation(p.frame)
	delete(p.queue, placeOwnedClicker)
	p.state[autoClickerAnalysis] = observation{}
	p.nextClickerRead = time.Time{}
	c.waitingForPool = true
	if limit := now.Add(5 * time.Second); limit.Before(c.deadline) {
		c.deadline = limit
	}
}

func (c *timelapseCheck) summary(v *timelapsePreview, row timelapse.Row) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Timelapse preview: %dh, up to %d zones, %d rubies (%s), %s level %d",
		row.Hours, row.Zone-row.StartZone, row.Rubies, c.budgetStatus(uint64(row.Rubies)), row.Hero, row.Level)
	if v.State.Rubies < uint64(row.Rubies) {
		b.WriteString(", insufficient saved rubies")
	}
	if e := v.Estimate; e != nil && e.SecondsSaved > 0 {
		fmt.Fprintf(&b, ", estimated Active time %s", (time.Duration(e.SecondsSaved) * time.Second).Round(time.Second))
	}
	if g := v.Gilds; g != nil {
		fmt.Fprintf(&b, ", saved level %d, missing upgrades %d", g.Target.Level, len(g.MissingUpgrades))
		if g.RequiredLevel > int64(row.Level) {
			fmt.Fprintf(&b, ", upgrade requires level %d", g.RequiredLevel)
		}
		for _, need := range g.UpgradeNeeds {
			if need.NeedsLevels && need.ID != g.Target.ID {
				fmt.Fprintf(&b, ", prerequisite hero %d needs level %d", need.ID, need.RequiredLevel)
			}
		}
		if e := v.GildEconomics; e != nil && g.MoveGilds > 0 {
			switch {
			case e.BenefitKnown:
				fmt.Fprintf(&b, ", gild transfer costs %s souls for an estimated %+d zones", g.Cost, e.AdditionalZones)
			case len(e.Reasons) > 0:
				fmt.Fprintf(&b, ", gild benefit unknown (%s)", e.Reasons[0])
				if partial := e.ConditionalEstimate; partial != nil {
					fmt.Fprintf(&b, ", Atlas-Madzi subset only %+d zones", partial.AdditionalZones)
				}
			}
		}
	} else if v.GildError != "" {
		fmt.Fprintf(&b, ", %s", v.GildError)
	}
	fmt.Fprintf(&b, ", %d Hybrid purchases pending", len(v.Hybrid.Plan.Rows))
	for _, a := range v.Hybrid.SummoningRequired {
		fmt.Fprintf(&b, ", summon %s", a.Name)
	}
	b.WriteString(". Shop input disabled.")
	return b.String()
}

func (p *gamePipeline) checkTimelapsePool(out observation, now time.Time) {
	p.expireTimelapseCheck(now)
	t := p.options.timelapse
	if t == nil || t.check == nil || !t.check.waitingForPool || out.frame.id <= p.clickers.reserveAfter {
		return
	}
	defer p.cancelTimelapseCheck()
	pool := out.clickerPool
	if out.err != nil || out.frame.at.Before(t.check.exportedAt) || out.frame.at.After(now) || now.Sub(out.frame.at) > 5*time.Second ||
		int64(pool.total) != t.check.wallet.AutoClickers || !p.clickers.idlePreparationReady(p.frame, pool) {
		fmt.Println("Timelapse: no verified free Auto Clicker, continuing Active play")
		return
	}
	fmt.Printf("Timelapse: Nogardnit owned, %d/%d Auto Clickers free. Idle effect unverified, releasing temporary hold.\n", pool.available, pool.total)
}
