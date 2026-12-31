package bot

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/rubybudget"
)

func newTestRubyBudget(t *testing.T, allowance uint64) *rubyBudget {
	t.Helper()
	if allowance > 0 && runtime.GOOS == "windows" {
		t.Skip("positive budgets intentionally unsupported on Windows")
	}
	b := &rubyBudget{config: rubybudget.Config{Path: filepath.Join(t.TempDir(), "rubies.json"), InitialAllowance: allowance, ProtectedBalance: 10, PerAscensionCap: 50}}
	t.Cleanup(func() { _ = b.close() })
	return b
}

func rubyBudgetState(id string, zone int64) ancientcalc.TimelapseState {
	return ancientcalc.TimelapseState{SaveHash: strings.Repeat("a", 64), Timelapses: new(int64(0)), ProfileID: "profile", AscensionID: id, Zone: zone, Rubies: 1000}
}

func observeRubyBudget(t *testing.T, b *rubyBudget, state ancientcalc.TimelapseState, resetZone int) rubybudget.Snapshot {
	t.Helper()
	s, err := b.observe(state, resetZone)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func testRubyOrder(amount uint64, id string) rubybudget.Order {
	w := rubybudget.Wallet{ProfileID: "profile", Current: id, Balance: 1000, SaveHash: strings.Repeat("a", 64)}
	return rubybudget.Order{Before: w, Amount: amount, Kind: rubybudget.Timelapse, Hours: 8}
}

func spendTestRubyBudget(t *testing.T, b *rubyBudget, amount uint64, id string) {
	t.Helper()
	r, err := b.ledger.Reserve(testRubyOrder(amount, id))
	if err != nil {
		t.Fatal(err)
	}
	after := r.Before
	after.Balance -= amount
	after.Timelapses++
	after.SaveHash = strings.Repeat("b", 64)
	if err := b.ledger.ConfirmSpent(r.ID, rubybudget.Receipt{Order: r.Order, After: after}); err != nil {
		t.Fatal(err)
	}
}

func TestRubyBudgetOrdinaryExportsAndReopenPreserveLimits(t *testing.T) {
	b := newTestRubyBudget(t, 100)
	s := observeRubyBudget(t, b, rubyBudgetState("0/1", 100), 0)
	if s.ProfileID != "profile" || s.InitialAllowance != 100 || !s.Observed || s.ObservedBalance != 1000 {
		t.Fatalf("initial observation: %+v", s)
	}
	spendTestRubyBudget(t, b, 50, "0/1")
	// A failed boss may decrease the zone without changing counters.
	earned := rubyBudgetState("0/1", 99)
	earned.Timelapses = new(int64(1))
	earned.SaveHash = strings.Repeat("c", 64)
	observeRubyBudget(t, b, earned, 0)
	s = observeRubyBudget(t, b, rubyBudgetState("0/2", 100), 0)
	if s.Run.Start != "0/1" || !errors.Is(s.Check(1, "0/2", 1000), rubybudget.ErrCap) {
		t.Fatalf("ordinary increment replenished cap: %+v", s)
	}
	if err := b.close(); err != nil {
		t.Fatal(err)
	}
	if err := b.close(); err != nil {
		t.Fatal(err)
	}
	s = observeRubyBudget(t, b, rubyBudgetState("0/2", 101), 0)
	if s.Spent != 50 || s.Run.Start != "0/1" {
		t.Fatalf("reopen lost accounting: %+v", s)
	}
	// A new adapter/process must also retain the durable spending bucket.
	if err := b.close(); err != nil {
		t.Fatal(err)
	}
	next := &rubyBudget{config: b.config}
	defer next.close()
	s = observeRubyBudget(t, next, rubyBudgetState("0/3", 102), 0)
	if s.Spent != 50 || !errors.Is(s.Check(1, "0/3", 1000), rubybudget.ErrCap) {
		t.Fatalf("restart replenished cap: %+v", s)
	}
}

func TestRubyBudgetOwnedResetRequiresPreviousObservation(t *testing.T) {
	for _, after := range []string{"0/2", "1/0", "1/1"} {
		t.Run(after, func(t *testing.T) {
			b := newTestRubyBudget(t, 100)
			if _, err := b.observe(rubyBudgetState(after, 5), 1); !errors.Is(err, rubybudget.ErrRun) {
				t.Fatal("accepted reset without before export", err)
			}
			observeRubyBudget(t, b, rubyBudgetState("0/1", 100), 0)
			spendTestRubyBudget(t, b, 50, "0/1")
			if err := b.close(); err != nil {
				t.Fatal(err)
			}
			s := observeRubyBudget(t, b, rubyBudgetState(after, 5), 1)
			if s.Run.Start != after || s.Spent != 50 || s.Check(50, after, 1000) != nil {
				t.Fatalf("owned reset: %+v", s)
			}
			if _, err := b.observe(rubyBudgetState(after, 5), 1); !errors.Is(err, rubybudget.ErrRun) {
				t.Fatal("replayed reset", err)
			}
		})
	}
}

func TestRubyBudgetInvalidObservationsDoNotMutateLedger(t *testing.T) {
	b := newTestRubyBudget(t, 100)
	before := observeRubyBudget(t, b, rubyBudgetState("0/2", 100), 0)
	cases := []struct {
		state ancientcalc.TimelapseState
		reset int
	}{
		{rubyBudgetState("0/1", 100), 0},
		{rubyBudgetState("0/02", 100), 0},
		{rubyBudgetState("0/2/0", 100), 0},
		{rubyBudgetState("0/9007199254740992", 100), 0},
		{rubyBudgetState("0/3", 0), 1},
		{rubyBudgetState("0/3", 1<<53), 1},
		{rubyBudgetState("0/3", 1), 2},
		{rubyBudgetState("0/4", 1), 1},
		{rubyBudgetState("1/0", 100), 0},
		{rubyBudgetState("2/0", 1), 1},
	}
	wrong := rubyBudgetState("0/3", 1)
	wrong.ProfileID = "other"
	cases = append(cases, struct {
		state ancientcalc.TimelapseState
		reset int
	}{wrong, 1})
	malformed := rubyBudgetState("0/3", 1)
	malformed.Rubies = ^uint64(0)
	cases = append(cases, struct {
		state ancientcalc.TimelapseState
		reset int
	}{malformed, 1})
	for _, c := range cases {
		if _, err := b.observe(c.state, c.reset); !errors.Is(err, rubybudget.ErrRun) {
			t.Fatalf("accepted invalid observation %+v reset=%d: %v", c.state, c.reset, err)
		}
		after, err := b.ledger.Snapshot()
		if err != nil || after.Run != before.Run || after.ObservedBalance != before.ObservedBalance || b.last.AscensionID != "0/2" {
			t.Fatalf("invalid observation mutated budget: %+v, %v", after, err)
		}
	}
}

func TestRubyBudgetPendingSurvivesReopenAndBlocksReset(t *testing.T) {
	b := newTestRubyBudget(t, 100)
	observeRubyBudget(t, b, rubyBudgetState("0/1", 100), 0)
	if _, err := b.ledger.Reserve(testRubyOrder(50, "0/1")); err != nil {
		t.Fatal(err)
	}
	if err := b.close(); err != nil {
		t.Fatal(err)
	}
	for _, reset := range []int{0, 1} {
		state := rubyBudgetState("0/2", 1)
		state.Rubies = 2000
		if _, err := b.observe(state, reset); !errors.Is(err, rubybudget.ErrPending) {
			t.Fatal("pending observation", err)
		}
	}
	s, err := b.ledger.Snapshot()
	if err != nil || s.Pending == nil || s.Run.Current != "0/1" || s.ObservedBalance != 1000 {
		t.Fatalf("pending state changed: %+v, %v", s, err)
	}
}

func TestRubyBudgetRequiresAnExportBeforeOpening(t *testing.T) {
	b := newTestRubyBudget(t, 0)
	state := rubyBudgetState("0/2", 1)
	state.SaveHash = ""
	if _, err := b.observe(state, 0); !errors.Is(err, rubybudget.ErrRun) || b.ledger != nil {
		t.Fatal("opened the budget without a source export", err)
	}
}

func TestRubyBudgetZeroAllowanceAndProfileMismatch(t *testing.T) {
	b := newTestRubyBudget(t, 0)
	s := observeRubyBudget(t, b, rubyBudgetState("0/1", 100), 0)
	if !errors.Is(s.Check(1, "0/1", 1000), rubybudget.ErrNoFunds) {
		t.Fatal("zero allowance permitted spending")
	}
	if err := b.close(); err != nil {
		t.Fatal(err)
	}
	wrong := rubyBudgetState("0/1", 100)
	wrong.ProfileID = "other"
	next := &rubyBudget{config: b.config}
	defer next.close()
	if _, err := next.observe(wrong, 0); err == nil {
		t.Fatal("reopened ledger with another profile")
	}
	observeRubyBudget(t, next, rubyBudgetState("0/1", 100), 0)
	if err := next.close(); err != nil {
		t.Fatal(err)
	}
	next.config.InitialAllowance = 1
	if _, err := next.observe(rubyBudgetState("0/1", 100), 0); err == nil {
		t.Fatal("reopened ledger with replenished allowance")
	}
}
