// Package rubybudget implements a small, durable, fail-closed ruby budget.
package rubybudget

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"clicker-heroes-bot/internal/statefile"
)

var (
	ErrLocked                = errors.New("ruby budget is locked by another process")
	ErrPending               = errors.New("ruby spending has an unresolved pending reservation")
	ErrNoFunds               = errors.New("ruby budget has insufficient spendable rubies")
	ErrProtectedBalance      = errors.New("protected ruby balance would be breached")
	ErrCap                   = errors.New("per-Ascension ruby cap exceeded")
	ErrRun                   = errors.New("unverified or stale ordinary run")
	ErrUnknownReservation    = errors.New("unknown ruby reservation")
	ErrReceipt               = errors.New("ruby debit does not match the reserved offer and exports")
	ErrClosed                = errors.New("ruby budget is closed")
	ErrPoisoned              = errors.New("ruby budget is poisoned after a persistence failure")
	ErrUnsupportedDurability = errors.New("ruby budget durability is unsupported on this platform")
)

type Config struct {
	Path             string
	ProfileID        string
	InitialAllowance uint64
	ProtectedBalance uint64
	PerAscensionCap  uint64
}

// OrdinaryRun keeps the first counter identity as its spending bucket. Current
// tracks the latest fresh export, including QA increments within that bucket.
type OrdinaryRun struct {
	Start   string `json:"start"`
	Current string `json:"current"`
}

// ReadTimelapseState emits canonical "transcensions/worldResets" counters.
func counters(id string) (uint64, uint64, bool) {
	a, b, _ := strings.Cut(id, "/")
	trans, e1 := strconv.ParseUint(a, 10, 53)
	resets, e2 := strconv.ParseUint(b, 10, 53)
	return trans, resets, e1 == nil && e2 == nil && strconv.FormatUint(trans, 10) == a && strconv.FormatUint(resets, 10) == b
}

func ordered(first, last string) bool {
	t, n, ok := counters(first)
	u, m, valid := counters(last)
	return ok && valid && (t < u || t == u && n <= m)
}

func (r OrdinaryRun) valid() bool {
	t, _, _ := counters(r.Start)
	u, _, _ := counters(r.Current)
	return t == u && ordered(r.Start, r.Current)
}

// Observe binds a fresh export and its balance in one write. Never infer a
// new spending bucket from counters alone, even after an unobserved reset.
func (l *Ledger) Observe(wallet Wallet) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.canObserve(wallet); err != nil {
		return err
	}
	run := l.st.Run
	if run.Start == "" {
		run.Start = wallet.Current
	} else if !ordered(run.Current, wallet.Current) {
		return ErrRun
	}
	run.Current = wallet.Current
	if !run.valid() {
		return ErrRun
	}
	return l.observe(run, wallet)
}

func (l *Ledger) canObserve(w Wallet) error {
	if err := l.ensure(); err != nil {
		return err
	}
	if l.st.Pending != nil {
		return ErrPending
	}
	if w.ProfileID != l.st.ProfileID || !w.Valid() {
		return ErrRun
	}
	return nil
}

// Only a wallet observed in this session can back a new order. Restoring
// the same balance after a purchase does not restore the previous export.
func (l *Ledger) observe(run OrdinaryRun, w Wallet) error {
	// Within one counter identity a Timelapse cannot be undone by
	// earning rubies or reopening an older export after a restart.
	if l.st.Observed && l.st.Run.Current == w.Current && w.Timelapses < l.st.Timelapses {
		return ErrRun
	}
	l.fresh = w
	if l.st.Run == run && l.st.Observed && l.st.ObservedBalance == w.Balance && l.st.Timelapses == w.Timelapses {
		return nil
	}
	l.st.Run, l.st.ObservedBalance, l.st.Observed = run, w.Balance, true
	l.st.Timelapses = w.Timelapses
	return l.save()
}

// ConfirmReset requires the owned normal Ascension or Transcension receipt
// and matching before/after exports. Supply the observed reset zone before
// startup moves on. A QA counter increment alone cannot satisfy this check.
func (l *Ledger) ConfirmReset(before string, after Wallet, beforeZone, resetZone int, ownedReset bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.canObserve(after); err != nil {
		return err
	}
	t, n, ok := counters(before)
	u, m, valid := counters(after.Current)
	// A Transcension receipt verifies numAscensionsThisTranscension == 0.
	// The separate numWorldResets counter can retain the previous total.
	ascended := u == t && m == n+1
	transcended := u == t+1 && (m == n || m == 0)
	if !ownedReset || beforeZone <= 1 || resetZone != 1 || before != l.st.Run.Current ||
		!ok || !valid || !(ascended || transcended) {
		return ErrRun
	}
	return l.observe(OrdinaryRun{Start: after.Current, Current: after.Current}, after)
}

type Snapshot struct {
	Run              OrdinaryRun
	ProfileID        string
	InitialAllowance uint64
	ProtectedBalance uint64
	PerAscensionCap  uint64
	Spent            uint64
	ObservedBalance  uint64
	Observed         bool
	Pending          *Reservation
	SpentByAscension map[string]uint64
}

// Check is the shared read-only policy for Timelapse and Quick Ascension.
// InitialAllowance is the persisted cap for this authorized run, not a wallet
// or a new allowance on process restart. The caller supplies the raw counter
// identity from the export. Only the ledger selects the accounting key.
func (s Snapshot) Check(amount uint64, ascension string, balance uint64) error {
	if amount == 0 || ascension == "" {
		return errors.New("invalid reservation")
	}
	if s.Pending != nil {
		return ErrPending
	}
	if s.Spent > s.InitialAllowance || amount > s.InitialAllowance-s.Spent {
		return ErrNoFunds
	}
	if s.Run.Current != ascension || !s.Run.valid() {
		return ErrRun
	}
	used := s.SpentByAscension[s.Run.Start]
	if used > s.PerAscensionCap || amount > s.PerAscensionCap-used {
		return ErrCap
	}
	if balance < s.ProtectedBalance {
		return ErrProtectedBalance
	}
	if amount > balance-s.ProtectedBalance {
		return ErrNoFunds
	}
	return nil
}

type diskState struct {
	Run              OrdinaryRun       `json:"run"`
	Version          uint32            `json:"version"`
	ProfileID        string            `json:"profile_id"`
	InitialAllowance uint64            `json:"initial_allowance"`
	ProtectedBalance uint64            `json:"protected_balance"`
	PerAscensionCap  uint64            `json:"per_ascension_cap"`
	Spent            uint64            `json:"spent"`
	ObservedBalance  uint64            `json:"observed_balance"`
	Timelapses       int64             `json:"timelapses"`
	Observed         bool              `json:"observed"`
	Pending          *Reservation      `json:"pending,omitempty"`
	SpentByAscension map[string]uint64 `json:"spent_by_ascension"`
}

type Ledger struct {
	cfg      Config
	lock     *os.File
	st       diskState
	fresh    Wallet
	mu       sync.Mutex
	dead     bool
	poisoned bool
}

var syncFile = func(f *os.File) error { return f.Sync() }
var renameFile = statefile.Replace

func Open(cfg Config) (*Ledger, error) {
	if cfg.Path == "" || cfg.ProfileID == "" || filepath.Base(cfg.Path) == "." {
		return nil, errors.New("invalid ruby budget path or profile ID")
	}
	if cfg.PerAscensionCap == 0 {
		return nil, errors.New("per-Ascension cap must be positive")
	}
	if cfg.InitialAllowance > 0 && !durabilityAvailable() {
		return nil, ErrUnsupportedDurability
	}
	if cfg.ProtectedBalance > ^uint64(0)-cfg.InitialAllowance {
		return nil, errors.New("ruby budget limits overflow")
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Path), 0700); err != nil {
		return nil, err
	}
	lf, newLock, err := statefile.OpenLock(cfg.Path + ".lock")
	if errors.Is(err, statefile.ErrLocked) {
		return nil, ErrLocked
	}
	if err != nil {
		return nil, err
	}

	l := &Ledger{cfg: cfg, lock: lf}
	info, readErr := os.Lstat(cfg.Path)
	if os.IsNotExist(readErr) {
		// The lock survives normal shutdown. Missing state beside an old
		// lock may have contained an outstanding debit or exhausted budget.
		if !newLock {
			l.Close()
			return nil, errors.New("missing state for existing ruby budget lock")
		}
		l.st = diskState{Version: 3, ProfileID: cfg.ProfileID, InitialAllowance: cfg.InitialAllowance, ProtectedBalance: cfg.ProtectedBalance, PerAscensionCap: cfg.PerAscensionCap, SpentByAscension: map[string]uint64{}}
		if err = l.persist(); err != nil {
			l.Close()
			return nil, err
		}
		return l, nil
	}
	if readErr != nil {
		l.Close()
		return nil, readErr
	}
	if !info.Mode().IsRegular() || statefile.CheckMode(info) != nil {
		l.Close()
		return nil, errors.New("ruby budget must be a private regular file")
	}
	reader, err := os.Open(cfg.Path)
	if err != nil {
		l.Close()
		return nil, err
	}
	defer reader.Close()
	if err = statefile.Protect(reader); err == nil {
		err = decodeStrict(reader, &l.st)
	}
	if err != nil {
		l.Close()
		return nil, fmt.Errorf("corrupt ruby budget: %w", err)
	}
	if l.st.Version == 1 && l.st.Run == (OrdinaryRun{}) {
		// Old ledgers stored only the charged counter. Preserve any pending
		// debit and never infer a fresh cap from ambiguous historical entries.
		if len(l.st.SpentByAscension) > 1 {
			l.Close()
			return nil, ErrRun
		}
		for id := range l.st.SpentByAscension {
			l.st.Run = OrdinaryRun{Start: id, Current: id}
		}
		l.st.Version = 2
	}
	if l.st.Version == 2 {
		// Earlier reservations lack an offer and original export. Leave
		// them untouched until independently reconciled.
		if l.st.Pending != nil {
			l.Close()
			return nil, ErrPending
		}
		l.st.Timelapses = -1
		l.st.Version = 3
	}
	if err = validateState(l.st, cfg); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

func decodeStrict(r io.Reader, v any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}

func validateState(s diskState, c Config) error {
	if s.Version != 3 || s.ProfileID != c.ProfileID || s.InitialAllowance != c.InitialAllowance || s.ProtectedBalance != c.ProtectedBalance || s.PerAscensionCap != c.PerAscensionCap {
		return errors.New("ruby budget identity or configuration mismatch")
	}
	if s.Spent > s.InitialAllowance || s.SpentByAscension == nil || s.Timelapses < -1 || s.Timelapses > 1<<53-1 {
		return errors.New("invalid ruby budget state")
	}
	if s.Run != (OrdinaryRun{}) || s.Pending != nil || len(s.SpentByAscension) != 0 {
		if !s.Run.valid() {
			return ErrRun
		}
	}
	var sum uint64
	for a, n := range s.SpentByAscension {
		if !ordered(a, s.Run.Start) || n == 0 || n > c.PerAscensionCap {
			return errors.New("invalid ruby Ascension accounting")
		}
		if sum > ^uint64(0)-n {
			return errors.New("ruby accounting overflow")
		}
		sum += n
	}
	if sum != s.Spent {
		return errors.New("ruby accounting total mismatch")
	}
	if s.Pending != nil {
		before := s.Pending.Before
		if s.Pending.ID == "" || s.Pending.Ascension != s.Run.Start || !s.Pending.Order.valid() ||
			before.ProfileID != s.ProfileID || before.Current != s.Run.Current ||
			!s.Observed || before.Balance != s.ObservedBalance || before.Timelapses != s.Timelapses ||
			before.Balance-s.Pending.Amount < c.ProtectedBalance {
			return errors.New("invalid pending reservation")
		}
		if s.Pending.Amount > s.InitialAllowance-s.Spent {
			return errors.New("pending reservation exceeds allowance")
		}
		used := s.SpentByAscension[s.Pending.Ascension]
		if used > c.PerAscensionCap || s.Pending.Amount > c.PerAscensionCap-used {
			return errors.New("pending reservation exceeds Ascension cap")
		}
	}
	return nil
}

func (l *Ledger) ensure() error {
	if l == nil || l.dead {
		return ErrClosed
	}
	if l.poisoned {
		return ErrPoisoned
	}
	return nil
}
func (l *Ledger) save() error {
	if err := l.persist(); err != nil {
		l.poisoned = true
		return err
	}
	return nil
}

func (l *Ledger) Snapshot() (Snapshot, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.ensure(); err != nil {
		return Snapshot{}, err
	}
	return l.snapshot(), nil
}

func (l *Ledger) snapshot() Snapshot {
	s := Snapshot{ProfileID: l.st.ProfileID, InitialAllowance: l.st.InitialAllowance, ProtectedBalance: l.st.ProtectedBalance, PerAscensionCap: l.st.PerAscensionCap, Spent: l.st.Spent, ObservedBalance: l.st.ObservedBalance, Observed: l.st.Observed, SpentByAscension: map[string]uint64{}}
	s.Run = l.st.Run
	for k, v := range l.st.SpentByAscension {
		s.SpentByAscension[k] = v
	}
	if l.st.Pending != nil {
		p := *l.st.Pending
		s.Pending = &p
	}
	return s
}

func (l *Ledger) Reserve(order Order) (Reservation, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.ensure(); err != nil {
		return Reservation{}, err
	}
	wallet := order.Before
	if err := l.snapshot().Check(order.Amount, wallet.Current, wallet.Balance); err != nil {
		return Reservation{}, err
	}
	if !order.valid() || wallet != l.fresh {
		return Reservation{}, ErrReceipt
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return Reservation{}, err
	}
	r := Reservation{ID: hex.EncodeToString(id), Order: order, Ascension: l.st.Run.Start}
	l.st.Pending = &r
	l.fresh = Wallet{}
	if err := l.save(); err != nil {
		return Reservation{}, err
	}
	return r, nil
}

// ConfirmSpent applies the entire receipt in one file replacement. A pending
// order survives interruption. A missing or unrelated receipt never releases it.
func (l *Ledger) ConfirmSpent(id string, receipt Receipt) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := l.ensure(); err != nil {
		return err
	}
	p := l.st.Pending
	if p == nil || p.ID != id {
		return ErrUnknownReservation
	}
	if p.Order != receipt.Order {
		return ErrReceipt
	}
	if err := receipt.Check(); err != nil {
		return err
	}
	// The outstanding reservation already counts against both limits.
	l.st.Spent += p.Amount
	l.st.SpentByAscension[p.Ascension] += p.Amount
	l.st.Run.Current = receipt.After.Current
	l.st.ObservedBalance = receipt.After.Balance
	l.st.Timelapses = receipt.After.Timelapses
	l.st.Pending = nil
	return l.save()
}

func (l *Ledger) persist() error {
	if err := validateState(l.st, l.cfg); err != nil {
		return err
	}
	b, err := json.MarshalIndent(l.st, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	dir := filepath.Dir(l.cfg.Path)
	f, err := statefile.Create(filepath.Join(dir, ".rubybudget-"+rand.Text()))
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = statefile.Protect(f); err == nil {
		_, err = f.Write(b)
	}
	if err == nil {
		err = syncFile(f)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = renameFile(name, l.cfg.Path); err != nil {
		return err
	}
	return statefile.SyncDirectory(dir, syncFile)
}

func (l *Ledger) Close() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.dead {
		return nil
	}
	l.dead = true
	return statefile.CloseLock(l.lock)
}
