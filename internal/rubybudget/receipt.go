package rubybudget

import (
	"encoding/hex"
	"strings"
)

const (
	QuickAscension = "quick-ascension"
	Timelapse      = "timelapse"
)

// Wallet identifies a single export. The shop reader verifies the game run
// and native result before passing the pair to the ledger.
type Wallet struct {
	ProfileID  string `json:"profile_id"`
	Current    string `json:"current"`
	Balance    uint64 `json:"balance"`
	SaveHash   string `json:"save_hash"`
	Timelapses int64  `json:"timelapses"` // -1 when the export lacks this counter.
}

type Order struct {
	Before Wallet `json:"before"`
	Kind   string `json:"kind"`
	Amount uint64 `json:"amount"`
	Hours  int    `json:"hours"` // Positive for Timelapse, zero for Quick Ascension.
}

type Reservation struct {
	ID        string `json:"id"`
	Ascension string `json:"ascension"` // Original ordinary run, including prior Quick Ascensions.
	Order
}

type Receipt struct {
	Order
	After Wallet
}

// Valid checks the exported profile, exact save identity and integer range.
func (w Wallet) Valid() bool {
	_, _, ok := counters(w.Current)
	if !ok || strings.TrimSpace(w.ProfileID) == "" || w.Balance > 1<<53-1 ||
		w.Timelapses < -1 || w.Timelapses > 1<<53-1 || len(w.SaveHash) != 64 {
		return false
	}
	_, err := hex.DecodeString(w.SaveHash)
	return err == nil && strings.ToLower(w.SaveHash) == w.SaveHash
}

func (o Order) valid() bool {
	return o.Before.Valid() && o.Before.Timelapses >= 0 && o.Amount > 0 && o.Amount <= o.Before.Balance &&
		((o.Kind == QuickAscension && o.Hours == 0) || (o.Kind == Timelapse && o.Hours > 0))
}

// Check verifies accounting only. UI recognition, save continuity and
// ownership of the submitted command belong to the shop controller.
func (r Receipt) Check() error {
	a, b := r.Before, r.After
	if !r.Order.valid() || !b.Valid() || a.ProfileID != b.ProfileID || a.SaveHash == b.SaveHash ||
		b.Balance != a.Balance-r.Amount {
		return ErrReceipt
	}
	t, n, _ := counters(a.Current)
	u, m, _ := counters(b.Current)
	count := a.Timelapses
	if r.Kind == QuickAscension {
		n++
	} else {
		count++
	}
	if t != u || m != n || b.Timelapses != count {
		return ErrReceipt
	}
	return nil
}
