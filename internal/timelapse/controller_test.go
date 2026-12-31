package timelapse

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clicker-heroes-bot/internal/rubybudget"
)

func prepared(now time.Time) (purchasePolicy, purchasePreparation, Row) {
	p := purchasePolicy{Enabled: true, Policy: Policy{
		ProtectedBuild: "1.0e12-6144", ActiveZonesPerHour: 8050, MinZonesPerRuby: 200, MinSavedTime: time.Hour,
	}}
	prep := purchasePreparation{
		Preparation: Preparation{
			ProfileID: "p1", AscensionID: "0/1", Build: p.ProtectedBuild, Scene: "game1", Generation: 1,
			ExportedAt: now, ObservedAt: now, Zone: 40, Rubies: 500,
			IdleMechanicsVerified: true, ClickerReservationActive: true, FreeClickers: 1,
		},
		runID: "run-one", saveHash: strings.Repeat("a", 64), HybridVerified: true, HeroVerified: true, GildsVerified: true, UpgradesVerified: true,
		Hero: "Skogur", HeroLevel: 7299,
	}
	row := Row{Hours: 8, Hero: "Skogur", Level: 7299, StartZone: 40, Zone: 36040, Rubies: 100}
	return p, prep, row
}
func nativeFor(prep purchasePreparation) NativeEvidence {
	return NativeEvidence{Build: prep.Build, OffersAndPricesVerified: true, ConfirmationAndCancelVerified: true, ResultVerified: true}
}
func ledger(t *testing.T, allowance, cap uint64) *rubybudget.Ledger {
	t.Helper()
	_, prep, _ := prepared(time.Now())
	return offerLedger(t, prep.wallet(), allowance, cap)
}
func offerLedger(t *testing.T, wallet rubybudget.Wallet, allowance, cap uint64) *rubybudget.Ledger {
	t.Helper()
	l, err := rubybudget.Open(rubybudget.Config{Path: filepath.Join(t.TempDir(), "ruby.json"), ProfileID: wallet.ProfileID, InitialAllowance: allowance, ProtectedBalance: 200, PerAscensionCap: cap})
	if errors.Is(err, rubybudget.ErrUnsupportedDurability) {
		t.Skip("positive budgets intentionally unsupported on this platform")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	if err := l.Observe(wallet); err != nil {
		t.Fatal(err)
	}
	return l
}
func observation(now time.Time, frame uint64, s Screen, prep purchasePreparation, row Row) Observation {
	return Observation{Frame: frame, Generation: prep.Generation, ObservedAt: now, Scene: prep.Scene, Build: prep.Build, Screen: s, Hours: row.Hours, Price: uint64(row.Rubies), Balance: prep.Rubies, EntryKnown: true, DurationsKnown: s == ShopScreen, OfferKnown: s == DurationScreen, ConfirmKnown: true, CancelKnown: true, CloseKnown: true}
}
func fixtureController(t *testing.T, now time.Time) *Controller {
	p, prep, row := prepared(now)
	c := NewController(p, nativeFor(prep), ledger(t, 200, 100))
	c.recognition = true
	if r := c.Begin(now, prep, row); !r.Ready {
		t.Fatal(r)
	}
	return c
}
func advanceToDurations(t *testing.T, c *Controller, now time.Time, prep purchasePreparation, row Row) {
	t.Helper()
	c.Observe(now, observation(now, 1, GameScreen, prep, row))
	cmd := c.Command(now)
	if cmd.Action != OpenShop || c.BeforeInput(now, cmd, prep) != nil {
		t.Fatal(cmd)
	}
	c.Observe(now, observation(now, 2, ShopScreen, prep, row))
	cmd = c.Command(now)
	if cmd.Action != OpenDurations || c.BeforeInput(now, cmd, prep) != nil {
		t.Fatal(cmd)
	}
}

func advanceToConfirmation(t *testing.T, c *Controller, now time.Time, prep purchasePreparation, row Row) Command {
	t.Helper()
	advanceToDurations(t, c, now, prep, row)
	c.Observe(now, observation(now, 3, DurationScreen, prep, row))
	cmd := c.Command(now)
	if cmd.Action != SelectOffer || c.BeforeInput(now, cmd, prep) != nil {
		t.Fatal(cmd)
	}
	c.Observe(now, observation(now, 4, ConfirmationScreen, prep, row))
	return c.Command(now)
}

func TestDurationMismatchClosesBothWindowsWithoutDebit(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	c := fixtureController(t, now)
	advanceToDurations(t, c, now, prep, row)
	c.Observe(now, observation(now, 3, ShopScreen, prep, row))
	if c.Command(now).Action != NoAction {
		t.Fatal("delayed shop frame repeated the opening action")
	}
	o := observation(now, 4, DurationScreen, prep, row)
	o.Price++
	c.Observe(now, o)
	cmd := c.Command(now)
	if cmd.Action != CloseDurations || c.BeforeInput(now, cmd, prep) != nil {
		t.Fatal("wrong price did not dismiss selector", cmd)
	}
	c.Observe(now, observation(now, 5, DurationScreen, prep, row))
	if c.Command(now).Action != NoAction {
		t.Fatal("selector close replayed")
	}
	c.Observe(now, observation(now, 6, ShopScreen, prep, row))
	cmd = c.Command(now)
	if cmd.Action != CloseShop || c.BeforeInput(now, cmd, prep) != nil {
		t.Fatal("shop was not dismissed", cmd)
	}
	c.Observe(now, observation(now, 7, GameScreen, prep, row))
	if s, err := c.budget.Snapshot(); err != nil || c.HoldsInputs() || s.Spent != 0 || s.Pending != nil {
		t.Fatal("cancellation affected budget or blocked play", s, err)
	}
}

func TestReadinessRequiresActualPreparationAndEconomics(t *testing.T) {
	now := time.Now()
	p, prep, row := prepared(now)
	if !Assess(now, p, prep, row).Ready {
		t.Fatal("prepared case failed")
	}
	cases := []struct {
		name   string
		mutate func(*purchasePolicy, *purchasePreparation, *Row)
	}{
		{"default-off", func(p *purchasePolicy, _ *purchasePreparation, _ *Row) { p.Enabled = false }},
		{"ordinary", func(_ *purchasePolicy, _ *purchasePreparation, r *Row) { r.Hours = 0 }},
		{"empty-hero", func(_ *purchasePolicy, s *purchasePreparation, r *Row) { s.Hero, r.Hero = "", "" }},
		{"invalid-level", func(_ *purchasePolicy, _ *purchasePreparation, r *Row) { r.Level = 0 }},
		{"Active", func(_ *purchasePolicy, s *purchasePreparation, _ *Row) { s.HybridVerified = false }},
		{"gild-preview", func(_ *purchasePolicy, s *purchasePreparation, _ *Row) { s.GildsVerified = false }},
		{"no-free", func(_ *purchasePolicy, s *purchasePreparation, _ *Row) { s.FreeClickers = 0 }},
		{"uncertain-clicker", func(_ *purchasePolicy, s *purchasePreparation, _ *Row) { s.ClickerPlacementUncertain = true }},
		{"unreserved", func(_ *purchasePolicy, s *purchasePreparation, _ *Row) { s.ClickerReservationActive = false }},
		{"missing order export", func(_ *purchasePolicy, s *purchasePreparation, _ *Row) { s.saveHash = "" }},
		{"unknown run", func(_ *purchasePolicy, s *purchasePreparation, _ *Row) { s.runID = "" }},
		{"stale-save", func(_ *purchasePolicy, s *purchasePreparation, _ *Row) { s.ExportedAt = now.Add(-time.Minute) }},
		{"frame before export", func(_ *purchasePolicy, s *purchasePreparation, _ *Row) { s.ObservedAt = now.Add(-time.Millisecond) }},
		{"stale-frame", func(_ *purchasePolicy, s *purchasePreparation, _ *Row) { s.ObservedAt = now.Add(-6 * time.Second) }},
		{"wrong-build", func(_ *purchasePolicy, s *purchasePreparation, _ *Row) { s.Build = "mobile" }},
		{"underleveled", func(_ *purchasePolicy, s *purchasePreparation, _ *Row) { s.HeroLevel = 1 }},
		{"price-change", func(_ *purchasePolicy, _ *purchasePreparation, r *Row) { r.Rubies = 10 }},
		{"poor-value", func(p *purchasePolicy, _ *purchasePreparation, _ *Row) { p.MinZonesPerRuby = 1000 }},
		{"unmeasured-time", func(p *purchasePolicy, _ *purchasePreparation, _ *Row) { p.ActiveZonesPerHour = 0 }},
		{"idle-rule-unverified", func(_ *purchasePolicy, s *purchasePreparation, _ *Row) { s.IdleMechanicsVerified = false }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, s, r := prepared(now)
			tc.mutate(&p, &s, &r)
			if Assess(now, p, s, r).Ready {
				t.Fatal("unsafe readiness")
			}
		})
	}
}
func TestNativeRecognitionStaysOffAndZeroNeverStarts(t *testing.T) {
	now := time.Now()
	p, prep, row := prepared(now)
	c := NewController(p, nativeFor(prep), ledger(t, 200, 100))
	if r := c.Begin(now, prep, row); r.Ready || !strings.Contains(r.Reason, "recognition") || c.Stage() != Ordinary {
		t.Fatal(r)
	}
	for _, limits := range [][2]uint64{{0, 100}, {99, 100}, {200, 99}} {
		c := NewController(p, nativeFor(prep), ledger(t, limits[0], limits[1]))
		c.recognition = true
		if c.Begin(now, prep, row).Ready {
			t.Fatal("budget bypass")
		}
	}
}
func TestPaidInputReservesBeforeSubmissionAndNeverReplays(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	c := fixtureController(t, now)
	cmd := advanceToConfirmation(t, c, now, prep, row)
	if cmd.Action != ConfirmPurchase {
		t.Fatal(cmd)
	}
	if err := c.BeforeInput(now, cmd, prep); err != nil {
		t.Fatal(err)
	}
	s, err := c.budget.Snapshot()
	if err != nil || s.Pending == nil || s.Pending.Amount != 100 {
		t.Fatalf("missing durable debit %+v %v", s, err)
	}
	if c.Allowed(now, cmd, prep) || c.Command(now).Action != NoAction {
		t.Fatal("paid command replay")
	}
	c.Interrupt()
	if c.Stage() != Uncertain || !c.HoldsClickerReserve() {
		t.Fatal(c.Stage())
	}
	if c.Begin(now, prep, row).Ready {
		t.Fatal("F8 reset uncertain action")
	}
}
func TestChangedOfferCancelsWithoutDebit(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	c := fixtureController(t, now)
	advanceToConfirmation(t, c, now, prep, row)
	o := observation(now, 5, ConfirmationScreen, prep, row)
	o.Price = 200
	c.Observe(now, o)
	cmd := c.Command(now)
	if cmd.Action != CancelOffer {
		t.Fatal(cmd)
	}
	if c.Allowed(now.Add(-time.Second), cmd, prep) {
		t.Fatal("future cancel frame accepted at dispatch")
	}
	if err := c.BeforeInput(now, cmd, prep); err != nil {
		t.Fatal(err)
	}
	s, _ := c.budget.Snapshot()
	if s.Pending != nil || s.Spent != 0 || c.Stage() != AwaitCancellation || !c.HoldsInputs() || !c.HoldsClickerReserve() {
		t.Fatal(s)
	}
	c.Observe(now, o) // The pre-cancel frame cannot prove closure.
	if c.Stage() != AwaitCancellation || c.Command(now).Action != NoAction {
		t.Fatal("cancel replayed or released input before closure")
	}
	c.Observe(now, observation(now, 6, UnknownScreen, prep, row))
	if !c.HoldsInputs() {
		t.Fatal("unknown screen released the modal")
	}
	c.Observe(now, observation(now, 7, GameScreen, prep, row))
	if c.Stage() != Ordinary || c.HoldsInputs() || c.HoldsClickerReserve() {
		t.Fatal("fresh game frame did not release canceled preparation")
	}
}
func TestFreshDispatchAndBalancePreventPayment(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	c := fixtureController(t, now)
	cmd := advanceToConfirmation(t, c, now, prep, row)
	changed := prep
	changed.FreeClickers = 0
	if c.Allowed(now, cmd, changed) {
		t.Fatal("old queue consumed reserved clicker")
	}
	if c.Allowed(now.Add(6*time.Second), cmd, prep) {
		t.Fatal("stale input")
	}
	o := observation(now, 5, ConfirmationScreen, prep, row)
	o.Balance = 250
	c.Observe(now, o)
	cmd = c.Command(now)
	if cmd.Action != CancelOffer || c.BeforeInput(now, cmd, prep) != nil {
		t.Fatal("wallet below reserve must use the recognized No button")
	}
	s, _ := c.budget.Snapshot()
	if s.Pending != nil || s.Spent != 0 {
		t.Fatal(s)
	}
}
func TestUnknownScreensSuppressAndResultNeedsFreshExport(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	c := fixtureController(t, now)
	c.Observe(now, observation(now, 1, UnknownScreen, prep, row))
	if c.Command(now).Action != NoAction {
		t.Fatal("unknown UI input")
	}
	// Use a separate transaction to retain monotonically increasing frames.
	c = fixtureController(t, now)
	cmd := advanceToConfirmation(t, c, now, prep, row)
	if err := c.BeforeInput(now, cmd, prep); err != nil {
		t.Fatal(err)
	}
	c.Observe(now, observation(now, 5, UnknownScreen, prep, row))
	if c.Stage() != AwaitOutcome {
		t.Fatal("unreadable frame counted as purchase")
	}
	o := observation(now, 6, ResultScreen, prep, row)
	o.ResultKnown = true
	o.ZonesBeaten, o.Hours, o.Price, o.Balance = row.Zone-prep.Zone, 0, 0, prep.Rubies-uint64(row.Rubies)
	c.Observe(now, o)
	if c.Stage() != AwaitFreshPreparation {
		t.Fatal(c.Stage(), c.Reason())
	}
	s, _ := c.budget.Snapshot()
	if s.Spent != 0 || s.Pending == nil {
		t.Fatal(s)
	}
	restarted := NewController(c.policy, c.native, c.budget)
	if restarted.Stage() != Uncertain || !restarted.HoldsInputs() {
		t.Fatal("restart skipped export verification")
	}
	if err := c.CompletePreparation(now, prep); err == nil {
		t.Fatal("stale outcome export accepted")
	}
	prep.ExportedAt = now.Add(time.Second)
	prep.saveHash = strings.Repeat("b", 64)
	prep.timelapses++
	prep.Zone = row.Zone
	prep.Rubies -= uint64(row.Rubies)
	if err := c.CompletePreparation(now.Add(time.Second), prep); err == nil || !c.HoldsInputs() {
		t.Fatal("result modal released before a new ordinary frame")
	}
	c.Observe(now, observation(now, 7, GameScreen, prep, row))
	if err := c.CompletePreparation(now, prep); err == nil {
		t.Fatal("future export accepted")
	}
	changed := prep
	changed.Build = "another-build"
	if err := c.CompletePreparation(now.Add(time.Second), changed); err == nil {
		t.Fatal("different build outcome accepted")
	}
	if err := c.CompletePreparation(now.Add(time.Second), prep); err != nil {
		t.Fatal(err)
	}
	if s, err := c.budget.Snapshot(); err != nil || s.Spent != 100 || s.Pending != nil || s.ObservedBalance != prep.Rubies {
		t.Fatal(s, err)
	}
	if c.HoldsClickerReserve() || c.HoldsInputs() {
		t.Fatal("ordinary play did not resume")
	}
}

func TestPendingRestartKeepsReserveAndNeverReplays(t *testing.T) {
	now := time.Now()
	p, prep, row := prepared(now)
	l := ledger(t, 200, 100)
	if _, err := l.Reserve(prep.order(8, 100)); err != nil {
		t.Fatal(err)
	}
	c := NewController(p, nativeFor(prep), l)
	if c.Stage() != Uncertain || !c.HoldsClickerReserve() || c.Command(now).Action != NoAction || c.Begin(now, prep, row).Ready {
		t.Fatal("restart replayed or released pending preparation")
	}
}
func TestGenerationChangeAndTimeoutDoNotReplay(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	c := fixtureController(t, now)
	o := observation(now, 1, GameScreen, prep, row)
	o.Generation++
	c.Observe(now, o)
	if c.Stage() != Ordinary || c.Command(now).Action != NoAction {
		t.Fatal("changed geometry received input")
	}
	c = fixtureController(t, now)
	cmd := advanceToConfirmation(t, c, now, prep, row)
	if err := c.BeforeInput(now, cmd, prep); err != nil {
		t.Fatal(err)
	}
	later := now.Add(21 * time.Second)
	c.Observe(later, observation(later, 5, GameScreen, prep, row))
	if c.Stage() != Uncertain || c.Command(later).Action != NoAction {
		t.Fatal("timeout replayed paid action")
	}
}

func TestMissedShopInputsAreBounded(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	c := fixtureController(t, now)
	for i := uint64(1); i <= 7; i++ {
		c.Observe(now, observation(now, i, GameScreen, prep, row))
		cmd := c.Command(now)
		err := c.BeforeInput(now, cmd, prep)
		if i < 7 && err != nil {
			t.Fatal(err)
		}
		if i == 7 && (err == nil || c.Stage() != Ordinary) {
			t.Fatal("unbounded missed shop clicks")
		}
	}
	s, _ := c.budget.Snapshot()
	if s.Pending != nil || s.Spent != 0 {
		t.Fatal(s)
	}
}

func TestF8BeforePaymentPreservesReserveUntilFreshOrdinaryFrame(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	c := fixtureController(t, now)
	c.Observe(now, observation(now, 1, GameScreen, prep, row))
	c.Interrupt()
	if !c.HoldsClickerReserve() {
		t.Fatal("F8 released reserve")
	}
	if err := c.ReleaseUnpaidPreparation(now, observation(now, 1, GameScreen, prep, row)); err == nil {
		t.Fatal("old frame released reserve")
	}
	if err := c.ReleaseUnpaidPreparation(now, observation(now, 2, UnknownScreen, prep, row)); err == nil {
		t.Fatal("modal/unknown released reserve")
	}
	if err := c.ReleaseUnpaidPreparation(now, observation(now, 3, GameScreen, prep, row)); err != nil {
		t.Fatal(err)
	}
	if c.HoldsClickerReserve() {
		t.Fatal("ordinary allocation not released")
	}
}

func TestTimedOutShopCloseWaitsForFreshGameFrame(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	c := fixtureController(t, now)
	c.Observe(now, observation(now, 1, GameScreen, prep, row))
	if err := c.BeforeInput(now, c.Command(now), prep); err != nil {
		t.Fatal(err)
	}
	o := observation(now, 2, ShopScreen, prep, row)
	o.DurationsKnown = false
	c.Observe(now, o)
	cmd := c.Command(now)
	if cmd.Action != CloseShop || c.BeforeInput(now, cmd, prep) != nil {
		t.Fatal("shop close not submitted")
	}
	later := now.Add(21 * time.Second)
	c.Observe(later, observation(later, 3, UnknownScreen, prep, row))
	prep.ObservedAt, prep.ExportedAt = later, later
	if !c.HoldsInputs() || c.Begin(later, prep, row).Ready || c.Command(later).Action != NoAction {
		t.Fatal("timeout released inputs or allowed a second transaction")
	}
	c.Interrupt()
	c.Observe(later, observation(later, 1, GameScreen, prep, row))
	if !c.HoldsInputs() {
		t.Fatal("old frame released the shop")
	}
	prep.Generation++
	c.Observe(later, observation(later, 4, GameScreen, prep, row))
	if c.HoldsInputs() || c.HoldsClickerReserve() || !c.Begin(later, prep, row).Ready {
		t.Fatal("fresh game frame did not allow recovery")
	}
	c.Observe(later, observation(later, 4, GameScreen, prep, row))
	if c.Command(later).Action != NoAction {
		t.Fatal("reused the previous transaction's release frame")
	}
}

func TestForeignShopAndInvalidNewerFrameSuppressCommands(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	for _, screen := range []Screen{ShopScreen, DurationScreen, ConfirmationScreen} {
		c := fixtureController(t, now)
		c.Observe(now, observation(now, 1, screen, prep, row))
		if c.Command(now).Action != NoAction || !c.HoldsInputs() {
			t.Fatal("foreign modal received a command or released input")
		}
	}
	c := fixtureController(t, now)
	cmd := advanceToConfirmation(t, c, now, prep, row)
	c.Observe(now, observation(now.Add(-time.Millisecond), 5, ConfirmationScreen, prep, row))
	c.Observe(now, observation(now, 4, ConfirmationScreen, prep, row))
	if c.Allowed(now, cmd, prep) || c.Command(now).Action != NoAction {
		t.Fatal("delayed frame authorized stale confirmation")
	}
}

func TestCancelReturnsToOwnedShopOnlyOnce(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	c := fixtureController(t, now)
	advanceToConfirmation(t, c, now, prep, row)
	o := observation(now, 5, ConfirmationScreen, prep, row)
	o.Hours++
	c.Observe(now, o)
	cmd := c.Command(now)
	changed := prep
	changed.Build = "other"
	later := now.Add(time.Second)
	if cmd.Action != CancelOffer || c.Allowed(now, cmd, changed) || c.BeforeInput(later, cmd, prep) != nil {
		t.Fatal("cancel dispatch")
	}
	c.Observe(later, observation(now, 6, GameScreen, prep, row))
	if !c.HoldsInputs() {
		t.Fatal("pre-cancel capture released input")
	}
	c.Observe(later, observation(later, 7, ShopScreen, prep, row))
	cmd = c.Command(later)
	if cmd.Action != CloseShop || c.BeforeInput(later, cmd, prep) != nil {
		t.Fatal("owned close not submitted")
	}
	c.Observe(later, observation(later, 8, ShopScreen, prep, row))
	if !c.HoldsInputs() || c.Command(later).Action != NoAction {
		t.Fatal("shop close replayed")
	}
	c.Observe(later, observation(later, 9, GameScreen, prep, row))
	if s, err := c.budget.Snapshot(); err != nil || c.HoldsInputs() || s.Spent != 0 || s.Pending != nil {
		t.Fatal("unpaid cancellation", s, err)
	}
}

func TestPendingAtDispatchOrUnreadableBudgetKeepsHold(t *testing.T) {
	now := time.Now()
	p, prep, row := prepared(now)
	c := fixtureController(t, now)
	cmd := advanceToConfirmation(t, c, now, prep, row)
	if _, err := c.budget.Reserve(prep.order(8, 100)); err != nil {
		t.Fatal(err)
	}
	if c.Allowed(now, cmd, prep) || c.BeforeInput(now, cmd, prep) == nil || c.Stage() != Uncertain {
		t.Fatal("pending debit at dispatch ignored")
	}
	l := ledger(t, 200, 100)
	l.Close()
	c = NewController(p, nativeFor(prep), l)
	c.Interrupt()
	c.Observe(now, observation(now, 1, GameScreen, prep, row))
	if c.Stage() != Uncertain || !c.HoldsInputs() || c.Begin(now, prep, row).Ready {
		t.Fatal("unreadable ledger treated as resolved")
	}
}

func TestOutcomeCannotSettleAfterMismatchTimeoutOrInterrupt(t *testing.T) {
	for _, scenario := range []string{"result", "balance", "run", "missing", "double", "zones", "timeout", "interrupt"} {
		t.Run(scenario, func(t *testing.T) {
			now := time.Now()
			_, prep, row := prepared(now)
			c := fixtureController(t, now)
			cmd := advanceToConfirmation(t, c, now, prep, row)
			if err := c.BeforeInput(now, cmd, prep); err != nil {
				t.Fatal(err)
			}
			o := observation(now, 5, ResultScreen, prep, row)
			o.ResultKnown, o.ZonesBeaten, o.Hours, o.Price, o.Balance = true, row.Zone-prep.Zone, 0, 0, prep.Rubies-uint64(row.Rubies)
			if scenario == "result" {
				o.Balance++
			}
			c.Observe(now, o)
			later := now.Add(time.Second)
			prep.Zone, prep.ExportedAt = row.Zone, later
			prep.saveHash = strings.Repeat("b", 64)
			prep.Rubies -= uint64(row.Rubies)
			prep.timelapses++
			c.Observe(now, observation(now, 6, GameScreen, prep, row))
			switch scenario {
			case "balance":
				prep.Rubies++
			case "run":
				prep.runID = "another run"
			case "missing":
				prep.timelapses--
			case "double":
				prep.timelapses++
			case "zones":
				prep.Zone--
			case "timeout":
				later = now.Add(20 * time.Second)
			case "interrupt":
				c.Interrupt()
			}
			if err := c.CompletePreparation(later, prep); err == nil || c.Stage() != Uncertain || !c.HoldsInputs() {
				t.Fatal("invalid result released payment")
			}
			if s, err := c.budget.Snapshot(); err != nil || s.Pending == nil || s.Spent != 0 {
				t.Fatal(s, err)
			}
		})
	}
}
