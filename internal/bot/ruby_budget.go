package bot

import (
	"fmt"
	"strconv"
	"strings"
	"sync"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/rubybudget"
)

// rubyBudget connects fresh exports to the durable accounting ledger. The caller
// owns export freshness and the reset receipt; this adapter never spends rubies.
type rubyBudget struct {
	config rubybudget.Config
	mu     sync.Mutex
	ledger *rubybudget.Ledger
	last   *ancientcalc.TimelapseState
}

func validRubyBudgetState(state ancientcalc.TimelapseState) bool {
	const maxSaveInteger = uint64(1<<53 - 1)
	if strings.TrimSpace(state.ProfileID) == "" || state.Zone < 1 ||
		uint64(state.Zone) > maxSaveInteger || uint64(state.Zone) > uint64(^uint(0)>>1) || state.Rubies > maxSaveInteger {
		return false
	}
	parts := strings.Split(state.AscensionID, "/")
	if len(parts) != 2 {
		return false
	}
	for _, part := range parts {
		n, err := strconv.ParseUint(part, 10, 53)
		if err != nil || strconv.FormatUint(n, 10) != part {
			return false
		}
	}
	return true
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
	if !validRubyBudgetState(state) || (resetZone != 0 && resetZone != 1) ||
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
		err = b.ledger.ConfirmReset(state.ProfileID, b.last.AscensionID, state.AscensionID, int(b.last.Zone), resetZone, true)
	} else {
		err = b.ledger.BindRun(state.ProfileID, state.AscensionID)
	}
	if err != nil {
		return rubybudget.Snapshot{}, fmt.Errorf("bind ruby budget run: %w", err)
	}
	if err := b.ledger.Observe(state.Rubies); err != nil {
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
