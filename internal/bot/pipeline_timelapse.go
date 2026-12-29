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
	budget          *rubyBudget
	resetZone       int
	check           *timelapseCheck
	nextOfferExport time.Time
	nextOfferZone   int64
	hybridFloor     *hybridFloor
}

// Preserve the first offer's absolute soul reserve while taking new
// snapshots. Never reuse estimates, prices or planned purchases.
type hybridFloor struct {
	profile, ascension, build string
	rubies                    uint64
	amount                    string
}

func (t *timelapseRun) preparationReserve(wallet ancientcalc.TimelapseState, configured string) string {
	f := t.hybridFloor
	if f != nil && f.profile == wallet.ProfileID && f.ascension == wallet.AscensionID && f.build == wallet.Build && f.rubies == wallet.Rubies {
		return f.amount
	}
	t.hybridFloor = nil
	return configured
}

type timelapseSource struct {
	saveHash string
	wallet   ancientcalc.TimelapseState
	err      error
	save     *ancientcalc.DecodedSave
}

type timelapseJob struct {
	save  *ancientcalc.DecodedSave
	build ancientcalc.BuildOptions
	rate  float64
}

func (j *timelapseJob) calculate(ctx context.Context) (*timelapsePreview, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	result, err := calculateTimelapsePreview(ctx, j.save, j.build, j.rate)
	return &result, err
}

type timelapseCheck struct {
	source               gameFrame
	exportedAt, deadline time.Time
	saveHash             string
	save                 *ancientcalc.DecodedSave // Shared only for this check, never cached with the saved state.
	wallet               ancientcalc.TimelapseState
	limits               rubybudget.Snapshot
	budgetErr            error
	waitingForPool       bool
	visit                *timelapseOfferVisit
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
		if t.check.waitingForPool || t.check.visit != nil {
			p.clickers.endIdlePreparation()
		}
		discardWaitingJob(p.reads.jobs[timelapseAnalysis])
		discardWaitingJob(p.reads.jobs[quickOfferAnalysis])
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
		t.hybridFloor = nil
		t.nextOfferZone = 0
		t.nextOfferExport = time.Time{}
	}
}

func (p *gamePipeline) acceptTimelapseSave(result exportResult, source gameFrame, now time.Time) bool {
	t := p.options.timelapse
	if t == nil {
		return false
	}
	s := result.forecast
	resetZone := t.resetZone
	t.resetZone = 0
	if s == nil || result.at.IsZero() || result.at.After(now) || now.Sub(result.at) > 30*time.Second ||
		source.id == 0 || source.generation != p.generation || source.layout != p.layout ||
		source.context != p.frame.context || p.options.export == nil || source.context.window == "" || source.context.window == "!outside-game" {
		return false
	}
	if s.err != nil {
		fmt.Println("Timelapse wallet unavailable:", s.err)
		return false
	}
	c := &timelapseCheck{source: source, wallet: s.wallet, exportedAt: result.at, deadline: result.at.Add(30 * time.Second)}
	c.source.image = nil
	if t.budget != nil {
		c.limits, c.budgetErr = t.budget.observe(s.wallet, resetZone)
		if c.budgetErr != nil {
			fmt.Println("Timelapse budget unavailable:", c.budgetErr)
		}
	}
	if s.save == nil || p.reads.jobs[timelapseAnalysis] == nil || p.prestige.exclusive() || p.prestige.holdAncients() {
		return false
	}
	c.saveHash = s.saveHash
	if result.ascension != nil {
		c.saveHash = result.ascension.SaveHash
	} else if result.plan != nil {
		c.saveHash = result.plan.SaveHash
	} else if result.gilds != nil {
		c.saveHash = result.gilds.SaveHash
	}
	if c.saveHash == "" || c.saveHash != s.save.SaveHash() {
		fmt.Println("Timelapse: no verified source for this export")
		return false
	}
	t.nextOfferZone = 0
	if t.nextOfferExport.IsZero() {
		t.nextOfferExport = now.Add(time.Minute)
	}
	o := p.options.export
	c.save = s.save
	t.check = c
	replaceJob(p.reads.jobs[timelapseAnalysis], analysisJob{frame: c.source, forecast: &timelapseJob{
		save: s.save, rate: p.metrics.returnRate.zonesPerHour(),
		build: ancientcalc.BuildOptions{Mode: ancientcalc.HybridBuild, Reserve: t.preparationReserve(s.wallet, o.reserve), SkillRate: o.skillRate, Beyond8k: o.beyond8k},
	}})
	return true
}

func (p *gamePipeline) expireTimelapseCheck(now time.Time) {
	t := p.options.timelapse
	if t == nil || t.check == nil {
		return
	}
	c := t.check
	if c.visit != nil && !c.waitingForPool {
		f := p.frame
		if !now.Before(c.deadline) || c.source.generation != p.generation || c.source.context.window != f.context.window ||
			c.source.context.geometry != f.context.geometry || c.source.context.bounds != f.context.bounds || !p.offerLaneFree() {
			p.finishTimelapseOffer(rubyShopObservation{}, "UI changed or live observation timed out")
		}
		return
	}
	if !now.Before(c.deadline) || c.source.generation != p.generation || c.source.layout != p.layout ||
		c.source.context != p.frame.context || p.export.requested || p.ascension.active || p.prestige.exclusive() {
		if c.waitingForPool && c.visit != nil && !now.Before(c.deadline) &&
			now.Before(c.exportedAt.Add(30*time.Second)) && c.source.generation == p.generation &&
			c.source.layout == p.layout && c.source.context == p.frame.context && p.offerLaneFree() {
			p.beginTimelapseOffer(c.visit.preview, -1, now)
			return
		}
		if c.waitingForPool {
			fmt.Println("Timelapse: free clicker unverified, releasing temporary hold")
		}
		p.cancelTimelapseCheck()
	}
}

func (c *timelapseCheck) budgetError(cost uint64) error {
	if c.budgetErr != nil || c.limits.InitialAllowance == 0 {
		return c.budgetErr
	}
	return c.limits.Check(cost, c.wallet.AscensionID, c.wallet.Rubies)
}

func (c *timelapseCheck) budgetStatus(cost uint64) string {
	if err := c.budgetError(cost); err != nil {
		return err.Error()
	}
	if c.limits.InitialAllowance == 0 {
		return "no allowance"
	}
	return "within limits"
}

func (p *gamePipeline) acceptTimelapseForecast(out observation, now time.Time) {
	p.expireTimelapseCheck(now)
	t := p.options.timelapse
	if t == nil || t.check == nil || t.check.waitingForPool || t.check.visit != nil || t.check.source.id != out.frame.id || out.frame.generation != p.generation {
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
		v.State.AscensionID != c.wallet.AscensionID || v.State.Zone != c.wallet.Zone || v.State.HighestZone != c.wallet.HighestZone || v.State.Rubies != c.wallet.Rubies ||
		v.State.Build != c.wallet.Build || v.State.AutoClickers != c.wallet.AutoClickers || v.Gilds != nil && v.Gilds.SaveHash != c.saveHash {
		p.cancelTimelapseCheck()
		return
	}
	if q := v.QuickAscension; q != nil && q.RushWindow {
		fmt.Printf("Quick Ascension preview: ~%s Hero Souls for %d rubies, %s. Purchases disabled.\n", q.HeroSoulsEstimate, q.Rubies, c.budgetStatus(q.Rubies))
	}
	if len(v.Forecast.Rows) == 0 || v.Forecast.Rows[0].Hours == 0 {
		t.hybridFloor = nil
		// Shared saves always refresh the forecast. Only interrupt a climb
		// for a dedicated export once a predicted offer is within reach.
		for _, row := range v.Forecast.Rows {
			if row.Hours > 0 {
				t.nextOfferZone = max(c.wallet.Zone+1, int64(row.StartZone))
				break
			}
		}
		fmt.Printf("Timelapse: ordinary progression first (ideal immediate gain before duration limits: %d zones)\n", v.Forecast.FirstIdleGain)
		p.cancelTimelapseCheck()
		return
	}
	row := v.Forecast.Rows[0]
	t.nextOfferZone = c.wallet.Zone + 1
	fmt.Println(c.summary(v, row))
	if row.Rubies <= 0 || !bootstrapHeroes(p.frame.context) || !p.offerLaneFree() {
		p.cancelTimelapseCheck()
		return
	}
	if v.State.AutoClickers == 0 || !p.options.autoClickers || p.readers.autoClickers == nil {
		p.beginTimelapseOffer(v, -1, now)
		return
	}
	p.clickers.beginIdlePreparation(p.frame)
	delete(p.queue, placeOwnedClicker)
	p.invalidateReads(autoClickerAnalysis)
	p.nextClickerRead = time.Time{}
	c.visit = &timelapseOfferVisit{preview: v, row: row, free: -1}
	c.waitingForPool = true
	if limit := now.Add(5 * time.Second); limit.Before(c.deadline) {
		c.deadline = limit
	}
}

func (c *timelapseCheck) summary(v *timelapsePreview, row timelapse.Row) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Timelapse preview: %dh, ideal forecast up to %d zones, %d rubies (%s), %s level %d",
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
	} else if v.GildError != "" {
		fmt.Fprintf(&b, ", %s", v.GildError)
	}
	fmt.Fprintf(&b, ", %d Hybrid purchases pending", len(v.Hybrid.Plan.Rows))
	for _, a := range v.Hybrid.SummoningRequired {
		fmt.Fprintf(&b, ", missing Ancient %s", a.Name)
	}
	v.writeHeroRequirements(&b)
	v.writeGildEstimate(&b, nil)
	b.WriteString(".")
	return b.String()
}

func (p *gamePipeline) checkTimelapsePool(out observation, now time.Time) {
	p.expireTimelapseCheck(now)
	t := p.options.timelapse
	if t == nil || t.check == nil || !t.check.waitingForPool || out.frame.id <= p.clickers.reserveAfter {
		return
	}
	c := t.check
	pool := out.clickerPool
	free := -1
	if out.err == nil && pool.known && !out.frame.at.Before(c.exportedAt) && !out.frame.at.After(now) &&
		now.Sub(out.frame.at) <= 5*time.Second && int64(pool.total) == c.wallet.AutoClickers &&
		(p.clickers.idlePreparationReady(p.frame, pool) || pool.available == 0 &&
			p.clickers.pending == nil && autoClickerPoolFrameStable(out.frame, p.frame)) {
		free = pool.available
	}
	if !p.offerLaneFree() {
		p.cancelTimelapseCheck()
		return
	}
	p.beginTimelapseOffer(c.visit.preview, free, now)
}

func (p *gamePipeline) beginTimelapseOffer(preview *timelapsePreview, free int, now time.Time) {
	c := p.options.timelapse.check
	c.waitingForPool = false
	c.visit = &timelapseOfferVisit{preview: preview, row: preview.Forecast.Rows[0], free: free, after: p.frame.id}
	c.deadline = c.exportedAt.Add(30 * time.Second)
	if limit := now.Add(12 * time.Second); limit.Before(c.deadline) {
		c.deadline = limit
	}
}
