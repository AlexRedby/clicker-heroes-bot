package bot

import (
	"fmt"
	"sync"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/rubybudget"
	"clicker-heroes-bot/internal/timelapse"
)

// rubyBudget connects fresh exports to the durable accounting ledger. The caller
// owns export freshness and the reset receipt; this adapter never spends rubies.
type rubyBudget struct {
	config rubybudget.Config
	mu     sync.Mutex
	ledger *rubybudget.Ledger
	last   *ancientcalc.TimelapseState
}

// observe accepts only fresh exports supplied by the pipeline. resetZone is zero
// for ordinary exports, or one after an owned reset was observed at zone one.
// The export itself may already show a later zone when startup resumes.
func (b *rubyBudget) observe(state ancientcalc.TimelapseState, resetZone int) (rubybudget.Snapshot, error) {
	if b == nil {
		return rubybudget.Snapshot{}, rubybudget.ErrClosed
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	wallet := timelapse.OfferWallet(state)
	if !wallet.Valid() || state.Zone < 1 || state.Zone > 1<<53-1 || int64(int(state.Zone)) != state.Zone ||
		(resetZone != 0 && resetZone != 1) ||
		(b.config.ProfileID != "" && b.config.ProfileID != state.ProfileID) ||
		(b.last != nil && b.last.ProfileID != state.ProfileID) {
		return rubybudget.Snapshot{}, rubybudget.ErrRun
	}
	if resetZone == 1 && (b.last == nil || b.last.Zone <= 1) {
		return rubybudget.Snapshot{}, rubybudget.ErrRun
	}
	if b.ledger == nil {
		cfg := b.config
		cfg.ProfileID = state.ProfileID
		ledger, err := rubybudget.Open(cfg)
		if err != nil {
			return rubybudget.Snapshot{}, fmt.Errorf("open ruby budget: %w", err)
		}
		b.ledger = ledger
	}
	var err error
	if resetZone == 1 {
		err = b.ledger.ConfirmReset(b.last.AscensionID, wallet, int(b.last.Zone), resetZone, true)
	} else {
		err = b.ledger.Observe(wallet)
	}
	if err != nil {
		return rubybudget.Snapshot{}, fmt.Errorf("observe ruby budget: %w", err)
	}
	snapshot, err := b.ledger.Snapshot()
	if err != nil {
		return rubybudget.Snapshot{}, err
	}
	// Keep reset evidence across close/reopen, including an F8 pause. Ordinary
	// counter increments (including QA) never create a fresh spending bucket.
	b.last = &ancientcalc.TimelapseState{ProfileID: state.ProfileID, AscensionID: state.AscensionID, Zone: state.Zone}
	return snapshot, nil
}

// close releases the process lock without resetting authorization or receipts.
func (b *rubyBudget) close() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ledger == nil {
		return nil
	}
	err := b.ledger.Close()
	b.ledger = nil
	return err
}
