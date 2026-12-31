package rubybudget

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestReceiptMustMatchReservedOfferAndExports(t *testing.T) {
	cfg := testConfig(t, 900, 100, 800)
	l, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	bindFirst(t, l, 1000)
	order := testOrder(500, "0/1", 1000)
	order.Kind, order.Hours = QuickAscension, 0
	for _, change := range []func(*Order){
		func(o *Order) { o.Before.SaveHash = "" },
		func(o *Order) { o.Before.Timelapses = -1 },
		func(o *Order) { o.Before.SaveHash = strings.Repeat("x", 64) },
		func(o *Order) { o.Before.ProfileID = "other" },
		func(o *Order) { o.Before.Balance++ },
		func(o *Order) { o.Hours = 8 },
		func(o *Order) { o.Kind = "unknown" },
	} {
		bad := order
		change(&bad)
		if _, err := l.Reserve(bad); !errors.Is(err, ErrReceipt) {
			t.Fatal("reserved a mismatched offer", err)
		}
	}
	r, err := l.Reserve(order)
	if err != nil {
		t.Fatal(err)
	}
	before, err := l.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Observe(testWallet("0/1", 500)); !errors.Is(err, ErrPending) {
		t.Fatal("observation changed the wallet while payment was pending", err)
	}
	receipt := testReceipt(r)
	receipt.After.Current = "0/2"
	if err := l.ConfirmSpent("unrelated", receipt); !errors.Is(err, ErrUnknownReservation) {
		t.Fatal(err)
	}
	for reason, change := range map[string]func(*Receipt){
		"different before":     func(v *Receipt) { v.Before.SaveHash = strings.Repeat("c", 64) },
		"wrong wallet":         func(v *Receipt) { v.Before.Balance++; v.After.Balance++ },
		"same price Timelapse": func(v *Receipt) { v.Kind, v.Hours, v.After.Current = Timelapse, 168, "0/1" },
		"wrong price":          func(v *Receipt) { v.Amount--; v.After.Balance++ },
		"other player":         func(v *Receipt) { v.After.ProfileID = "other" },
		"duplicate export":     func(v *Receipt) { v.After.SaveHash = v.Before.SaveHash },
		"absent export":        func(v *Receipt) { v.After.SaveHash = "" },
		"no counter advance":   func(v *Receipt) { v.After.Current = "0/1" },
		"extra advance":        func(v *Receipt) { v.After.Current = "0/3" },
		"unexpected Timelapse": func(v *Receipt) { v.After.Timelapses++ },
		"another cycle":        func(v *Receipt) { v.After.Current = "1/2" },
		"wrong debit":          func(v *Receipt) { v.After.Balance++ },
	} {
		t.Run(reason, func(t *testing.T) {
			bad := receipt
			change(&bad)
			if err := l.ConfirmSpent(r.ID, bad); !errors.Is(err, ErrReceipt) {
				t.Fatal("incorrect receipt accepted", err)
			}
			if after, err := l.Snapshot(); err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("inconsistent receipt changed pending state", err)
			}
		})
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for range cap(results) {
		wg.Go(func() { results <- l.ConfirmSpent(r.ID, receipt) })
	}
	wg.Wait()
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, ErrUnknownReservation) {
		t.Fatal("concurrent confirmation did not record exactly one debit", first, second)
	}
	if _, err := l.Reserve(order); !errors.Is(err, ErrNoFunds) {
		t.Fatal("old offer replayed", err)
	}
}

func TestSameBalanceCannotReplayTimelapse(t *testing.T) {
	cfg := testConfig(t, 400, 0, 400)
	l, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	bindFirst(t, l, 1000)
	order := testOrder(100, "0/1", 1000)
	r, err := l.Reserve(order)
	if err != nil {
		t.Fatal(err)
	}
	receipt := testReceipt(r)
	if err := l.ConfirmSpent(r.ID, receipt); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	l, err = Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.Observe(order.Before); !errors.Is(err, ErrRun) {
		t.Fatal("old export accepted after restart", err)
	}
	// Earn the same amount during ordinary play. Even with the correct
	// purchase counter, a different export cannot authorize this order.
	fresh := order
	fresh.Before.Timelapses++
	fresh.Before.SaveHash = strings.Repeat("c", 64)
	if err := l.Observe(fresh.Before); err != nil {
		t.Fatal(err)
	}
	wrongSource := fresh
	wrongSource.Before.SaveHash = order.Before.SaveHash
	if _, err := l.Reserve(wrongSource); !errors.Is(err, ErrReceipt) {
		t.Fatal("old order accepted", err)
	}
	next, err := l.Reserve(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.ConfirmSpent(next.ID, receipt); !errors.Is(err, ErrReceipt) {
		t.Fatal("replayed receipt under a fresh reservation", err)
	}
	s, err := l.Snapshot()
	if err != nil || s.Pending == nil || *s.Pending != next || s.Spent != 100 {
		t.Fatal("the fresh order did not remain pending", err)
	}
}

func TestLedgerUpgradeKeepsPreviousBudgetAndBlocksUnboundDebit(t *testing.T) {
	cfg := testConfig(t, 800, 0, 600)
	old := `{"version":2,"profile_id":"profile-1","initial_allowance":800,"per_ascension_cap":600,"spent":100,"spent_by_ascension":{"0/1":100},"run":{"start":"0/1","current":"0/2"},"observed_balance":700,"observed":true`
	pending := old + `,"pending":{"id":"legacy","amount":500,"ascension":"0/1"}}`
	if err := os.WriteFile(cfg.Path, []byte(pending), 0600); err != nil {
		t.Fatal(err)
	}
	if l, err := Open(cfg); !errors.Is(err, ErrPending) {
		if l != nil {
			l.Close()
		}
		t.Fatal("opened an old debit without proof", err)
	}
	if raw, err := os.ReadFile(cfg.Path); err != nil || string(raw) != pending {
		t.Fatal("rewrote unknown debit", err)
	}
	if err := os.WriteFile(cfg.Path, []byte(old+"}"), 0600); err != nil {
		t.Fatal(err)
	}
	l, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, err := l.Reserve(testOrder(501, "0/2", 700)); !errors.Is(err, ErrCap) {
		t.Fatal("migration replenished the ordinary-run cap", err)
	}
	if _, err := l.Reserve(testOrder(100, "0/2", 700)); !errors.Is(err, ErrReceipt) {
		t.Fatal("used the persisted balance as a fresh export", err)
	}
	if err := l.Observe(testWallet("0/2", 700)); err != nil {
		t.Fatal(err)
	}
	r, err := l.Reserve(testOrder(100, "0/2", 700))
	if err != nil {
		t.Fatal(err)
	}
	out := testReceipt(r)
	out.After.Timelapses--
	if err := l.ConfirmSpent(r.ID, out); !errors.Is(err, ErrReceipt) {
		t.Fatal("missing Timelapse counter increment", err)
	}
	out = testReceipt(r)
	out.After.Current = "0/3"
	if err := l.ConfirmSpent(r.ID, out); !errors.Is(err, ErrReceipt) {
		t.Fatal("Timelapse changed the counter", err)
	}
	out = testReceipt(r)
	out.Hours = 24
	if err := l.ConfirmSpent(r.ID, out); !errors.Is(err, ErrReceipt) {
		t.Fatal("swapped the selected duration", err)
	}
	if err := l.ConfirmSpent(r.ID, testReceipt(r)); err != nil {
		t.Fatal(err)
	}
	s, err := l.Snapshot()
	if err != nil || s.Spent != 200 || s.SpentByAscension["0/1"] != 200 || s.ObservedBalance != 600 || s.Run.Current != "0/2" {
		t.Fatal(s, err)
	}
}
