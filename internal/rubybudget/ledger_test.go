package rubybudget

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testWallet(current string, balance uint64) Wallet {
	return Wallet{ProfileID: "profile-1", Current: current, Balance: balance, SaveHash: strings.Repeat("a", 64)}
}

func testOrder(amount uint64, current string, balance uint64) Order {
	return Order{Before: testWallet(current, balance),
		Amount: amount, Kind: Timelapse, Hours: 8}
}

func testReceipt(r Reservation) Receipt {
	after := r.Before
	after.Balance -= r.Amount
	if r.Kind == Timelapse {
		after.Timelapses++
	}
	after.SaveHash = strings.Repeat("b", 64)
	return Receipt{Order: r.Order, After: after}
}

func testConfig(t *testing.T, allowance, protected, cap uint64) Config {
	t.Helper()
	if allowance > 0 && !durabilityAvailable() {
		t.Skip("positive budgets intentionally unsupported on this platform")
	}
	return Config{Path: filepath.Join(t.TempDir(), "ruby.json"), ProfileID: "profile-1", InitialAllowance: allowance, ProtectedBalance: protected, PerAscensionCap: cap}
}

func bindFirst(t *testing.T, l *Ledger, balance uint64) {
	t.Helper()
	if err := l.Observe(testWallet("0/1", balance)); err != nil {
		t.Fatal(err)
	}
}

func TestZeroAndCapsAndProtectedBalance(t *testing.T) {
	c := testConfig(t, 0, 2, 3)
	l, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err = l.Reserve(testOrder(1, "0/1", 10)); !errors.Is(err, ErrNoFunds) {
		t.Fatalf("zero allowance: %v", err)
	}

	c = testConfig(t, 10, 2, 3)
	l, err = Open(c)
	if err != nil {
		t.Fatal(err)
	}
	bindFirst(t, l, 10)
	if _, err = l.Reserve(testOrder(2, "0/1", 3)); !errors.Is(err, ErrNoFunds) {
		t.Fatalf("protected balance: %v", err)
	}
	r, err := l.Reserve(testOrder(3, "0/1", 10))
	if err != nil {
		t.Fatal(err)
	}
	if err = l.ConfirmSpent(r.ID, testReceipt(r)); err != nil {
		t.Fatal(err)
	}
	if _, err = l.Reserve(testOrder(1, "0/1", 10)); !errors.Is(err, ErrCap) {
		t.Fatalf("cap: %v", err)
	}
	l.Close()
}

func TestRestartPendingBlocksUntilExplicitOutcome(t *testing.T) {
	c := testConfig(t, 10, 0, 10)
	l, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	bindFirst(t, l, 10)
	r, err := l.Reserve(testOrder(4, "0/1", 10))
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	l, err = Open(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = l.Reserve(testOrder(1, "0/2", 10)); !errors.Is(err, ErrPending) {
		t.Fatalf("pending did not survive restart: %v", err)
	}
	if err = l.ConfirmSpent(r.ID, testReceipt(r)); err != nil {
		t.Fatal(err)
	}
	if err := l.Observe(testWallet("0/2", 6)); err != nil {
		t.Fatal(err)
	}
	if _, err = l.Reserve(testOrder(1, "0/2", 6)); err != nil {
		t.Fatal(err)
	}
	l.Close()
}

func TestObservedBalanceDoesNotReplenishAllowance(t *testing.T) {
	c := testConfig(t, 5, 0, 5)
	l, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	bindFirst(t, l, 5)
	r, err := l.Reserve(testOrder(5, "0/1", 5))
	if err != nil {
		t.Fatal(err)
	}
	if err = l.ConfirmSpent(r.ID, testReceipt(r)); err != nil {
		t.Fatal(err)
	}
	earned := testWallet("0/1", 100)
	earned.Timelapses = 1
	if err = l.Observe(earned); err != nil {
		t.Fatal(err)
	}
	if _, err = l.Reserve(testOrder(1, "0/2", 100)); !errors.Is(err, ErrNoFunds) {
		t.Fatalf("earned rubies replenished allowance: %v", err)
	}
	l.Close()
}

func TestSharedPreviewAndReservationLimitsSurviveRestart(t *testing.T) {
	c := testConfig(t, 700, 100, 600)
	l, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	// Both purchase kinds use one ordinary-Ascension key and one allowance.
	bindFirst(t, l, 1000)
	tl, err := l.Reserve(testOrder(100, "0/1", 1000))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := l.Snapshot()
	if !errors.Is(s.Check(500, "0/1", 1000), ErrPending) {
		t.Fatal("QA preview ignored pending Timelapse")
	}
	if err := l.ConfirmSpent(tl.ID, testReceipt(tl)); err != nil {
		t.Fatal(err)
	}
	s, _ = l.Snapshot()
	if err := s.Check(500, "0/1", 900); err != nil {
		t.Fatal(err)
	}
	order := testOrder(500, "0/1", 900)
	order.Before.Timelapses = 1
	if err := l.Observe(order.Before); err != nil {
		t.Fatal(err)
	}
	order.Kind, order.Hours = QuickAscension, 0
	qa, err := l.Reserve(order)
	if err != nil {
		t.Fatal(err)
	}
	receipt := testReceipt(qa)
	receipt.After.Current = "0/2"
	if err := l.ConfirmSpent(qa.ID, receipt); err != nil {
		t.Fatal(err)
	}
	l.Close()
	l, err = Open(c)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s, _ = l.Snapshot()
	for _, check := range []struct {
		amount uint64
		key    string
		want   error
	}{{100, "0/1", ErrRun}, {100, "0/2", ErrCap}, {500, "0/2", ErrNoFunds}} {
		if err := s.Check(check.amount, check.key, 10000); !errors.Is(err, check.want) {
			t.Fatalf("preview: %v want %v", err, check.want)
		}
		if _, err := l.Reserve(testOrder(check.amount, check.key, 10000)); !errors.Is(err, check.want) {
			t.Fatalf("reserve: %v want %v", err, check.want)
		}
	}
	c.InitialAllowance = 1000
	l.Close()
	if _, err := Open(c); err == nil {
		t.Fatal("restart changed the authorized allowance")
	}
}

func TestOnlyOwnedResetAdvancesRun(t *testing.T) {
	c := testConfig(t, 700, 0, 500)
	l, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := l.Reserve(testOrder(100, "0/1", 700)); !errors.Is(err, ErrRun) {
		t.Fatal(err)
	}
	bindFirst(t, l, 700)
	r, err := l.Reserve(testOrder(500, "0/1", 700))
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Observe(testWallet("0/2", 200)); !errors.Is(err, ErrPending) {
		t.Fatal(err)
	}
	if err := l.ConfirmReset("0/1", testWallet("0/2", 200), 100, 1, true); !errors.Is(err, ErrPending) {
		t.Fatal(err)
	}
	if err := l.ConfirmSpent(r.ID, testReceipt(r)); err != nil {
		t.Fatal(err)
	}
	for _, current := range []string{"0/0", "0/01", "0/2/0", "1/0", "0/9007199254740992"} {
		if err := l.Observe(testWallet(current, 700)); !errors.Is(err, ErrRun) {
			t.Fatal(current, err)
		}
	}
	if err := l.Observe(Wallet{ProfileID: "other", Current: "0/2", SaveHash: strings.Repeat("a", 64)}); !errors.Is(err, ErrRun) {
		t.Fatal(err)
	}
	for _, err := range []error{
		l.ConfirmReset("0/1", testWallet("0/2", 200), 100, 100, true),
		l.ConfirmReset("0/1", testWallet("0/2", 200), 100, 1, false),
		l.ConfirmReset("0/1", testWallet("0/3", 200), 100, 1, true),
		l.ConfirmReset("0/1", Wallet{ProfileID: "other", Current: "0/2", SaveHash: strings.Repeat("a", 64)}, 100, 1, true),
		l.ConfirmReset("0/0", testWallet("0/1", 200), 100, 1, true),
	} {
		if !errors.Is(err, ErrRun) {
			t.Fatal(err)
		}
	}
	if err := l.Observe(testWallet("0/2", 700)); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Reserve(testOrder(100, "0/2", 700)); !errors.Is(err, ErrCap) {
		t.Fatal(err)
	}
	if err := l.ConfirmReset("0/2", testWallet("0/3", 200), 100, 1, true); err != nil {
		t.Fatal(err)
	}
	if err := l.ConfirmReset("0/2", testWallet("0/3", 200), 100, 1, true); !errors.Is(err, ErrRun) {
		t.Fatal(err)
	}
	if _, err := l.Reserve(testOrder(201, "0/3", 700)); !errors.Is(err, ErrNoFunds) {
		t.Fatal(err)
	}
	if _, err := l.Reserve(testOrder(200, "0/3", 200)); err != nil {
		t.Fatal(err)
	}
}

func TestOwnedTranscensionRetainsOverallAllowance(t *testing.T) {
	for _, current := range []string{"1/0", "1/1"} {
		t.Run(current, func(t *testing.T) {
			c := testConfig(t, 600, 0, 500)
			l, err := Open(c)
			if err != nil {
				t.Fatal(err)
			}
			bindFirst(t, l, 600)
			r, err := l.Reserve(testOrder(500, "0/1", 600))
			if err != nil {
				t.Fatal(err)
			}
			if err := l.ConfirmSpent(r.ID, testReceipt(r)); err != nil {
				t.Fatal(err)
			}
			for _, invalid := range []string{"1/2", "2/0"} {
				if err := l.ConfirmReset("0/1", testWallet(invalid, 100), 300, 1, true); !errors.Is(err, ErrRun) {
					t.Fatal(invalid, err)
				}
			}
			if err := l.ConfirmReset("0/1", testWallet(current, 100), 300, 1, true); err != nil {
				t.Fatal(err)
			}
			l.Close()
			l, err = Open(c)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			if _, err := l.Reserve(testOrder(101, current, 1000)); !errors.Is(err, ErrNoFunds) {
				t.Fatal("Transcension replenished allowance", err)
			}
			if _, err := l.Reserve(testOrder(100, current, 100)); !errors.Is(err, ErrReceipt) {
				t.Fatal("reused a wallet after restart", err)
			}
			if err := l.Observe(testWallet(current, 100)); err != nil {
				t.Fatal(err)
			}
			if _, err := l.Reserve(testOrder(100, current, 100)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLegacyRunCannotReplenishCap(t *testing.T) {
	c := testConfig(t, 700, 0, 500)
	const legacy = `{"version":1,"profile_id":"profile-1","initial_allowance":700,"per_ascension_cap":500,"spent":500,"spent_by_ascension":`
	for _, suffix := range []string{`{"0/1":200,"0/2":300}}`, `{"0/1":500},"pending":{"id":"old","amount":100,"ascension":"0/2"}}`} {
		if err := os.WriteFile(c.Path, []byte(legacy+suffix), 0600); err != nil {
			t.Fatal(err)
		}
		if l, err := Open(c); err == nil {
			l.Close()
			t.Fatal("accepted ambiguous historical accounting")
		}
	}
	if err := os.WriteFile(c.Path, []byte(legacy+`{"0/1":500}}`), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.Observe(testWallet("0/2", 1000)); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Reserve(testOrder(1, "0/2", 1000)); !errors.Is(err, ErrCap) {
		t.Fatal(err)
	}
}

func TestMissingLedgerDoesNotRefreshAllowance(t *testing.T) {
	c := testConfig(t, 500, 0, 500)
	l, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	bindFirst(t, l, 500)
	if _, err := l.Reserve(testOrder(500, "0/1", 500)); err != nil {
		t.Fatal(err)
	}
	l.Close()
	if err := os.Rename(c.Path, c.Path+".lost"); err != nil {
		t.Fatal(err)
	}
	if next, err := Open(c); err == nil {
		next.Close()
		t.Fatal("lost ledger treated as new authorization")
	}
}

func TestCorruptionIdentityAndLock(t *testing.T) {
	c := testConfig(t, 4, 0, 4)
	l, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Open(c); !errors.Is(err, ErrLocked) {
		t.Fatalf("lock: %v", err)
	}
	l.Close()
	if err = os.WriteFile(c.Path, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(c); err == nil {
		t.Fatal("corruption accepted")
	}
	if err = os.WriteFile(c.Path, []byte(`{"version":1,"profile_id":"wrong"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(c); err == nil {
		t.Fatal("identity mismatch accepted")
	}
}

func TestOpenRejectsSymlinkedBudgetAndLock(t *testing.T) {
	for _, suffix := range []string{"", ".lock"} {
		c := testConfig(t, 0, 0, 1)
		target := c.Path + ".missing"
		if err := os.Symlink(target, c.Path+suffix); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if l, err := Open(c); err == nil {
			l.Close()
			t.Fatal("followed or replaced a dangling budget symlink")
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatalf("unexpected symlink target: %v", err)
		}
	}
}

func TestPersistenceFailurePoisonsLedgerAfterRename(t *testing.T) {
	c := testConfig(t, 5, 0, 5)
	l, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	oldSync := syncFile
	defer func() { syncFile = oldSync }()
	calls := 0
	syncFile = func(f *os.File) error {
		calls++
		if calls == 2 {
			return errors.New("injected directory fsync failure")
		}
		return f.Sync()
	}
	if err = l.Observe(testWallet("0/1", 5)); err == nil {
		t.Fatal("fsync failure was ignored")
	}
	if !errors.Is(l.Observe(testWallet("0/1", 5)), ErrPoisoned) {
		t.Fatal("ledger did not remain poisoned")
	}
	if !errors.Is(l.ConfirmSpent("anything", Receipt{}), ErrPoisoned) {
		t.Fatal("confirm was allowed after persistence failure")
	}
	l.Close()
}

func TestReserveAndConfirmPersistenceFailuresFailClosed(t *testing.T) {
	c := testConfig(t, 5, 0, 5)
	l, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	bindFirst(t, l, 5)
	oldSync, oldRename := syncFile, renameFile
	defer func() { syncFile, renameFile = oldSync, oldRename }()
	syncFile = func(*os.File) error { return errors.New("injected file fsync failure") }
	if _, err = l.Reserve(testOrder(1, "0/1", 5)); err == nil {
		t.Fatal("Reserve ignored file fsync failure")
	}
	if !errors.Is(l.Observe(testWallet("0/1", 5)), ErrPoisoned) {
		t.Fatal("Reserve fsync failure did not poison")
	}
	l.Close()

	l, err = Open(c)
	if err != nil {
		t.Fatal(err)
	}
	syncFile = oldSync
	bindFirst(t, l, 5)
	r, err := l.Reserve(testOrder(1, "0/1", 5))
	if err != nil {
		t.Fatal(err)
	}
	renameFile = func(string, string) error { return errors.New("injected rename failure") }
	if err = l.ConfirmSpent(r.ID, testReceipt(r)); err == nil {
		t.Fatal("ConfirmSpent ignored rename failure")
	}
	if _, err = l.Reserve(testOrder(1, "0/2", 5)); !errors.Is(err, ErrPoisoned) {
		t.Fatal("ConfirmSpent failure allowed later Reserve")
	}
	l.Close()
}

func TestFailureAfterRenameLeavesCommittedStateOnReopen(t *testing.T) {
	c := testConfig(t, 5, 0, 5)
	l, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	bindFirst(t, l, 5)
	r, err := l.Reserve(testOrder(2, "0/1", 5))
	if err != nil {
		t.Fatal(err)
	}
	oldSync := syncFile
	defer func() { syncFile = oldSync }()
	calls := 0
	syncFile = func(f *os.File) error {
		calls++
		if calls == 2 {
			return errors.New("directory sync failure after rename")
		}
		return f.Sync()
	}
	if err = l.ConfirmSpent(r.ID, testReceipt(r)); err == nil {
		t.Fatal("post-rename sync failure was ignored")
	}
	l.Close()
	l, err = Open(c)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	s, err := l.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if s.Spent != 2 || s.Pending != nil {
		t.Fatalf("reopen lost committed state: %+v", s)
	}
}

func TestUnsupportedPlatformFailsClosedAndZeroPreviewReopens(t *testing.T) {
	if durabilityAvailable() {
		t.Skip("positive budgets supported on this platform")
	}
	c := Config{Path: filepath.Join(t.TempDir(), "ruby.json"), ProfileID: "p", InitialAllowance: 1, PerAscensionCap: 1}
	if _, err := Open(c); !errors.Is(err, ErrUnsupportedDurability) {
		t.Fatalf("positive budget: %v", err)
	}
	c.InitialAllowance = 0
	l, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := Open(c); !errors.Is(err, ErrLocked) {
		second.Close()
		t.Fatal("zero-budget lock", err)
	}
	l.Close()
	l, err = Open(c)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := l.Reserve(testOrder(1, "0/1", 100)); !errors.Is(err, ErrNoFunds) {
		t.Fatalf("zero budget: %v", err)
	}
}
