package timelapse

import (
	"errors"
	"fmt"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/rubybudget"
)

// Steam's 8-hour offer has a separate prompt. Production still lacks a
// verified end-to-end payment adapter and must never submit a shop purchase.
const NativeRecognitionAvailable = false

type Stage uint8

const (
	Ordinary Stage = iota
	AwaitShop
	AwaitDurations
	AwaitConfirmation
	AwaitOutcome
	AwaitFreshPreparation
	Uncertain
	AwaitCancellation
)

type Action uint8

const (
	NoAction Action = iota
	OpenShop
	OpenDurations
	CloseDurations
	SelectOffer
	ConfirmPurchase
	CancelOffer
	CloseShop
	DismissResult
)

// Preparation is a contract for the other feature owners and the main pipeline.
// These fields must come from a fresh export and newer recognized shared frames,
// not from the ideal forecast or an existing advisory gild plan.
type Preparation struct {
	ProfileID, AscensionID, Build, Scene string
	// Only the saved run start and Timelapse counter can establish
	// continuity of an offer. The visible HUD zone can move backward.
	runID                                                         string
	timelapses                                                    int64
	Generation                                                    uint64
	ExportedAt, ObservedAt                                        time.Time
	Zone                                                          int
	HighestZone                                                   int // Fresh highestFinishedZonePersist; QA reward uses this rather than Zone.
	Rubies                                                        uint64
	HybridVerified, HeroVerified, GildsVerified, UpgradesVerified bool
	IdleMechanicsVerified                                         bool // Includes native Nogardnit behavior; no invented wait rule.
	ClickerReservationActive                                      bool
	FreeClickers                                                  int
	// Pending input or an ambiguous placement without a newer reconciled pool.
	// The Active planner's monster-only replay block is not this readiness fact.
	ClickerPlacementUncertain bool
	Hero                      string
	HeroLevel                 int
}

// PreparationFromSave binds an offer to immutable readouts from ReadOfferState.
// The dispatch owner must still supply capture identity and actual readiness.
func PreparationFromSave(s ancientcalc.TimelapseState, exportedAt time.Time) Preparation {
	p := Preparation{ProfileID: s.ProfileID, AscensionID: s.AscensionID, Build: s.Build, ExportedAt: exportedAt,
		Zone: int(s.TimelapseStart()), HighestZone: int(s.HighestZone), Rubies: s.Rubies}
	if s.Timelapses != nil && *s.Timelapses >= 0 && (s.Build != SteamBuild || s.RunHighestFinished != nil) {
		p.runID, p.timelapses = s.CurrentRunID, *s.Timelapses
	}
	return p
}

func (p Preparation) fresh(now time.Time, maxAge time.Duration) bool {
	if maxAge <= 0 {
		maxAge = 30 * time.Second
	}
	return p.ProfileID != "" && p.AscensionID != "" && p.Scene != "" && p.Generation != 0 &&
		!p.ExportedAt.IsZero() && !p.ObservedAt.Before(p.ExportedAt) && !p.ObservedAt.After(now) &&
		now.Sub(p.ExportedAt) <= maxAge && now.Sub(p.ObservedAt) <= 5*time.Second
}

// The budget can see a newer save while a command is waiting for input.
func (p Preparation) matchesWallet(s rubybudget.Snapshot) bool {
	return s.ProfileID == p.ProfileID && (!s.Observed || s.ObservedBalance == p.Rubies)
}

type Policy struct {
	Enabled         bool
	ProtectedBuild  string
	MinZones        int
	MinZonesPerRuby float64
	MinSavedTime    time.Duration
	// Observed active return speed, not the calculator's ideal 8050 zones/hour.
	ActiveZonesPerHour float64
	MaxEvidenceAge     time.Duration
}

type NativeEvidence struct {
	Build                                                                  string
	OffersAndPricesVerified, ConfirmationAndCancelVerified, ResultVerified bool
}

func (n NativeEvidence) verified(build string) bool {
	return n.Build != "" && n.Build == build && n.OffersAndPricesVerified && n.ConfirmationAndCancelVerified && n.ResultVerified
}

type Readiness struct {
	Ready     bool
	Reason    string
	SavedTime time.Duration
}

func Assess(now time.Time, policy Policy, prep Preparation, row Row) Readiness {
	fail := func(reason string) Readiness { return Readiness{Reason: reason} }
	if !policy.Enabled {
		return fail("Timelapse disabled")
	}
	if row.Hours == 0 {
		return fail("ordinary progression row")
	}
	price := offerForHours(row.Hours).Rubies
	if price == 0 {
		return fail("unsupported duration")
	}
	if row.Rubies != price || row.Hero == "" || row.Level < 1 || prep.Zone < 1 || row.StartZone != prep.Zone || row.Zone <= prep.Zone || row.Zone-prep.Zone > row.Hours*MaxZonesPerHour {
		return fail("invalid or stale forecast row")
	}
	if !prep.fresh(now, policy.MaxEvidenceAge) {
		return fail("fresh export and shared-frame preparation required")
	}
	if prep.runID == "" {
		return fail("saved run identity, progress and Timelapse count required")
	}
	if policy.ProtectedBuild == "" || prep.Build != policy.ProtectedBuild {
		return fail("unsupported game build")
	}
	if !prep.HybridVerified || !prep.HeroVerified || !prep.GildsVerified || !prep.UpgradesVerified || prep.Hero != row.Hero || prep.HeroLevel < row.Level {
		return fail("Hybrid Ancient, hero, upgrade and gild preparation required")
	}
	if !prep.IdleMechanicsVerified {
		return fail("native Timelapse idle mechanics unverified")
	}
	if !prep.ClickerReservationActive || prep.FreeClickers < 1 || prep.ClickerPlacementUncertain {
		return fail("positively recognized reserved free Auto Clicker required")
	}
	return assessBenefit(policy, row.Zone-prep.Zone, row.Rubies, true)
}

// A preview without a measured pace can still compare zones and prices.
func assessBenefit(policy Policy, zones, rubies int, requirePace bool) Readiness {
	fail := func(reason string) Readiness { return Readiness{Reason: reason} }
	minimum := policy.MinZones
	if minimum <= 0 {
		minimum = 20000
	}
	if zones <= minimum {
		return fail("insufficient zones saved")
	}
	if !validFloat(policy.ActiveZonesPerHour) || policy.ActiveZonesPerHour < 0 || rubies <= 0 || !validFloat(policy.MinZonesPerRuby) || policy.MinZonesPerRuby < 0 || policy.MinSavedTime < 0 {
		return fail("measured active return speed and valid economics required")
	}
	if float64(zones)/float64(rubies) < policy.MinZonesPerRuby {
		return fail("poor zones per ruby")
	}
	if policy.ActiveZonesPerHour == 0 {
		if requirePace || policy.MinSavedTime > 0 {
			return fail("measured active return speed and valid economics required")
		}
		return Readiness{Ready: true}
	}
	seconds := float64(zones) / policy.ActiveZonesPerHour * 3600
	if seconds > float64((24*365*time.Hour)/time.Second) {
		return fail("unsupported active-time estimate")
	}
	saved := time.Duration(seconds * float64(time.Second))
	if saved < policy.MinSavedTime {
		return fail("insufficient active time saved")
	}
	return Readiness{Ready: true, SavedTime: saved}
}

// Screen is a native-reader contract; Known must only be set by a calibrated
// reader on the existing shared capture. Unknown/modal screens suppress input.
type Screen uint8

const (
	UnknownScreen Screen = iota
	GameScreen
	ShopScreen
	DurationScreen
	ConfirmationScreen
	ResultScreen
)

type Observation struct {
	Frame, Generation uint64
	ObservedAt        time.Time
	Scene, Build      string
	Screen            Screen
	// ConfirmKnown and CancelKnown identify Timelapse controls. Steam
	// repeats the wallet and price, but omits hours on its short prompt.
	Hours                                                                         int
	Price, Balance                                                                uint64
	EntryKnown, DurationsKnown, OfferKnown, ConfirmKnown, CancelKnown, CloseKnown bool
	// ResultKnown requires both the displayed wallet and zone count.
	ResultKnown bool
	ZonesBeaten int
}

type Command struct {
	Action            Action
	Frame, Generation uint64
	Hours             int
	Price             uint64
}

type Budget interface {
	Snapshot() (rubybudget.Snapshot, error)
	Reserve(uint64, string, uint64) (rubybudget.Reservation, error)
	ConfirmSpent(string) error
}

// Controller only returns abstract commands. The pipeline owns coordinate
// recognition and serialized input, independent fish analysis, modal click
// suppression and F8. Call Allowed again at dequeue and immediately before input.
// All methods must run under that serialized dispatch owner.
type Controller struct {
	reserveHeld             bool
	openAttempts            int
	screen                  Screen
	stage                   Stage
	policy                  Policy
	native                  NativeEvidence
	budget                  Budget
	row                     Row
	prep                    Preparation
	latest                  Observation
	outcome                 Observation
	lastInput, minimumFrame uint64
	lastAction              Action
	notBefore, deadline     time.Time
	returnedAt              time.Time
	reservation             string
	reason                  string
	// Tests exercise future native stages without turning on production recognition.
	recognition bool
}

func NewController(policy Policy, native NativeEvidence, budget Budget) *Controller {
	c := &Controller{policy: policy, native: native, budget: budget, recognition: NativeRecognitionAvailable}
	if budget != nil {
		c.checkPending()
	}
	return c
}

// An unreadable ledger may contain a pending debit. Recreate the controller
// after explicit reconciliation, never clear this hold on a game frame or F8.
func (c *Controller) checkPending() (rubybudget.Snapshot, bool) {
	s, err := c.budget.Snapshot()
	if err == nil && s.Pending == nil {
		return s, true
	}
	c.stage, c.reserveHeld = Uncertain, true
	c.reason = "pending ruby debit requires explicit reconciliation"
	if err != nil {
		c.reason = err.Error()
	}
	return s, false
}

func (c *Controller) Stage() Stage   { return c.stage }
func (c *Controller) Reason() string { return c.reason }

// HoldsInputs suppresses ordinary/fish input under a Timelapse modal. Analysis
// can continue independently. Unknown outcome keeps the clicker reserve intact.
func (c *Controller) HoldsInputs() bool         { return c.reserveHeld }
func (c *Controller) HoldsClickerReserve() bool { return c.reserveHeld }

func (c *Controller) Begin(now time.Time, prep Preparation, row Row) Readiness {
	if c.HoldsInputs() {
		return Readiness{Reason: "Timelapse transaction already active"}
	}
	r := Assess(now, c.policy, prep, row)
	if !r.Ready {
		c.reason = r.Reason
		return r
	}
	if !c.recognition || !c.native.verified(prep.Build) {
		c.reason = "native Timelapse recognition/fixtures unverified"
		return Readiness{Reason: c.reason}
	}
	if c.budget == nil {
		c.reason = "durable ruby allowance required"
		return Readiness{Reason: c.reason}
	}
	s, ok := c.checkPending()
	if !ok {
		return Readiness{Reason: c.reason}
	}
	if !prep.matchesWallet(s) || s.Check(uint64(row.Rubies), prep.AscensionID, prep.Rubies) != nil {
		c.reason = "ruby allowance, reserve, pending debit or Ascension cap blocks purchase"
		return Readiness{Reason: c.reason}
	}
	c.reserveHeld = true
	c.openAttempts = 0
	c.screen = UnknownScreen
	c.returnedAt = time.Time{}
	c.lastAction = NoAction
	c.notBefore = now
	c.prep, c.row = prep, row
	c.stage = AwaitShop
	c.deadline = now.Add(20 * time.Second)
	c.reason = ""
	return r
}

func (c *Controller) Observe(now time.Time, o Observation) {
	if c.stage == Uncertain {
		return
	}
	if c.stage != Ordinary && !now.Before(c.deadline) {
		c.stop("Timelapse stage timeout")
		if c.stage == Uncertain {
			return
		}
	}
	if c.stage == Ordinary {
		if c.reserveHeld {
			// A timeout or interruption alone cannot establish that the shop closed.
			_ = c.ReleaseUnpaidPreparation(now, o)
		}
		return
	}
	if !c.acceptFrame(now, o) {
		return
	}
	if o.Generation != c.prep.Generation || o.Scene != c.prep.Scene || o.Build != c.prep.Build {
		c.stop("Timelapse scene/build changed")
		return
	}
	if !c.ownsScreen(o.Screen) {
		c.stop("unexpected Timelapse screen transition")
		return
	}
	c.latest = o
	if o.Screen != UnknownScreen {
		c.screen = o.Screen
	}
	if c.stage == AwaitCancellation && o.Frame > c.lastInput && o.Screen == GameScreen {
		if _, ok := c.checkPending(); !ok {
			return
		}
		c.release(o.Frame)
		c.reason = "Timelapse offer canceled"
		return
	}
	if c.stage == AwaitOutcome && o.Frame > c.lastInput && o.Screen == ResultScreen && o.ResultKnown {
		if o.ZonesBeaten < 0 || o.ZonesBeaten > c.row.Hours*MaxZonesPerHour || o.Balance != c.prep.Rubies-uint64(c.row.Rubies) {
			c.stop("Timelapse result does not match the confirmed offer")
			return
		}
		// Keep the durable debit pending across an interruption or restart
		// until the independent export also confirms the outcome.
		c.stage = AwaitFreshPreparation
		c.outcome = o
		c.deadline = now.Add(20 * time.Second)
		c.reason = "fresh outcome export/preparation required"
		return
	}
	if c.stage == AwaitFreshPreparation {
		// Only a save exported after the shop has closed can settle the debit.
		if o.Screen == GameScreen && c.returnedAt.IsZero() {
			c.returnedAt = o.ObservedAt
		}
		if o.Screen == ResultScreen && o.ResultKnown && (o.ZonesBeaten != c.outcome.ZonesBeaten || o.Balance != c.outcome.Balance) {
			c.stop("Timelapse receipt changed")
		}
	}
}

// Each shop action owns at most one transition. Delayed or unreadable
// frames can keep the old screen, but walking back and reopening a dialog
// cannot transfer our reservation to someone else's purchase.
func (c *Controller) ownsScreen(next Screen) bool {
	if next == UnknownScreen || next == c.screen {
		return true
	}
	if next == GameScreen {
		return c.lastAction == NoAction || c.stage == AwaitCancellation || c.stage == AwaitFreshPreparation
	}
	if !c.returnedAt.IsZero() {
		return false
	}
	switch c.lastAction {
	case OpenShop, CloseDurations:
		return next == ShopScreen
	case OpenDurations, DismissResult:
		return next == DurationScreen
	case SelectOffer:
		return next == ConfirmationScreen
	case ConfirmPurchase:
		return next == ResultScreen
	case CancelOffer:
		return c.screen == ConfirmationScreen && (next == DurationScreen || next == ShopScreen)
	}
	return false
}

func (c *Controller) acceptFrame(now time.Time, o Observation) bool {
	if o.Frame <= c.minimumFrame {
		return false
	}
	// Even a newer unusable frame invalidates a queued command. Delayed
	// analysis of a pre-input capture cannot acknowledge that input.
	c.minimumFrame = o.Frame
	c.latest = Observation{}
	if o.ObservedAt.IsZero() || o.ObservedAt.Before(c.notBefore) || o.ObservedAt.After(now) || now.Sub(o.ObservedAt) > 5*time.Second {
		return false
	}
	c.notBefore = o.ObservedAt
	return true
}

func (c *Controller) Command(now time.Time) Command {
	o := c.latest
	if c.stage == Ordinary || c.stage == Uncertain || o.Frame == 0 || o.Frame <= c.lastInput || o.ObservedAt.After(now) || now.Sub(o.ObservedAt) > 5*time.Second || !now.Before(c.deadline) {
		return Command{}
	}
	cmd := Command{Frame: o.Frame, Generation: o.Generation, Hours: c.row.Hours, Price: uint64(c.row.Rubies)}
	switch c.stage {
	case AwaitShop:
		if o.Screen == GameScreen && o.EntryKnown {
			cmd.Action = OpenShop
		} else if o.Screen == ShopScreen && o.CloseKnown {
			cmd.Action = CloseShop
			if o.DurationsKnown && o.Balance == c.prep.Rubies {
				cmd.Action = OpenDurations
			}
		}
	case AwaitDurations:
		if o.Screen == DurationScreen && o.CloseKnown {
			cmd.Action = CloseDurations
			if o.OfferKnown && o.Hours == cmd.Hours && o.Price == cmd.Price && o.Balance == c.prep.Rubies {
				cmd.Action = SelectOffer
			}
		}
	case AwaitConfirmation:
		if o.Screen == ConfirmationScreen && o.CancelKnown {
			hoursMatch := o.Hours == cmd.Hours || o.Build == SteamBuild && o.Hours == 0 && cmd.Hours == 8
			if o.ConfirmKnown && hoursMatch && o.Price == cmd.Price && o.Balance == c.prep.Rubies {
				cmd.Action = ConfirmPurchase
			} else {
				cmd.Action = CancelOffer
			}
		}
	case AwaitFreshPreparation, AwaitCancellation:
		if !o.CloseKnown || !c.returnedAt.IsZero() {
			break
		}
		switch {
		case c.lastAction == ConfirmPurchase && o.Screen == ResultScreen && o.ResultKnown:
			cmd.Action = DismissResult
		case (c.lastAction == CancelOffer || c.lastAction == DismissResult) && o.Screen == DurationScreen:
			cmd.Action = CloseDurations
		case (c.lastAction == CancelOffer || c.lastAction == CloseDurations) && o.Screen == ShopScreen:
			cmd.Action = CloseShop
		}
	}
	return cmd
}

func (c *Controller) Allowed(now time.Time, cmd Command, prep Preparation) bool {
	if cmd.Action == NoAction || cmd != c.Command(now) || prep.ProfileID != c.prep.ProfileID || prep.AscensionID != c.prep.AscensionID || prep.Generation != c.prep.Generation || prep.Scene != c.prep.Scene || prep.Build != c.prep.Build {
		return false
	}
	s, err := c.budget.Snapshot()
	if err != nil || s.ProfileID != prep.ProfileID || s.Run.Current != prep.AscensionID {
		return false
	}
	if c.stage == AwaitFreshPreparation {
		return c.reservation != "" && s.Pending != nil && s.Pending.ID == c.reservation &&
			s.Pending.Amount == cmd.Price && s.Pending.Ascension == s.Run.Start &&
			(cmd.Action == DismissResult || cmd.Action == CloseDurations || cmd.Action == CloseShop)
	}
	if s.Pending != nil {
		return false
	}
	if cmd.Action == CancelOffer || cmd.Action == CloseDurations || cmd.Action == CloseShop {
		return true
	}
	return prep.matchesWallet(s) && prep.runID == c.prep.runID && prep.timelapses == c.prep.timelapses &&
		prep.Rubies == c.prep.Rubies && prep.FreeClickers == c.prep.FreeClickers &&
		Assess(now, c.policy, prep, c.row).Ready && s.Check(cmd.Price, prep.AscensionID, prep.Rubies) == nil
}

// BeforeInput reserves the debit and advances BEFORE the irreversible click.
// If input is missed, canceled, paused or its acknowledgement is lost, never
// replay it. No pending debit is refunded automatically from a balance delta.
func (c *Controller) BeforeInput(now time.Time, cmd Command, prep Preparation) error {
	if !c.Allowed(now, cmd, prep) {
		if c.reserveHeld && c.stage != Uncertain && c.reservation == "" {
			c.checkPending()
		}
		return fmt.Errorf("stale or unready Timelapse command")
	}
	if cmd.Action == OpenShop {
		// Only the free entrance can repeat. Cleanup always gets its turn.
		if c.openAttempts >= 6 {
			c.stop("Timelapse shop entry attempt bound exceeded")
			return errors.New(c.reason)
		}
		c.openAttempts++
	} else if cmd.Action == ConfirmPurchase {
		r, err := c.budget.Reserve(cmd.Price, prep.AscensionID, c.latest.Balance)
		if err != nil {
			c.stop(err.Error())
			c.checkPending()
			return err
		}
		c.reservation = r.ID
		c.stage = AwaitOutcome
	} else if cmd.Action == OpenDurations {
		c.stage = AwaitDurations
	} else if cmd.Action == SelectOffer {
		c.stage = AwaitConfirmation
	} else if c.stage != AwaitFreshPreparation && (cmd.Action == CancelOffer || cmd.Action == CloseDurations || cmd.Action == CloseShop) {
		c.stage = AwaitCancellation
	}
	c.lastInput = cmd.Frame
	c.lastAction = cmd.Action
	c.notBefore = now
	c.deadline = now.Add(20 * time.Second)
	return nil
}

// Interrupt handles F8 without clearing an uncertain debit. Resume must obtain
// newer frames and fresh preparation; an uncertain payment requires manual review.
func (c *Controller) Interrupt() { c.stop("Timelapse interrupted") }
func (c *Controller) stop(reason string) {
	c.reason = reason
	if c.reservation != "" || c.stage == AwaitOutcome || c.stage == Uncertain {
		c.stage = Uncertain
	} else {
		c.stage = Ordinary
	}
	c.latest = Observation{}
}

// CompletePreparation releases this controller after a newly exported result.
// The clicker owner may then endIdlePreparation and resume ordinary Active play.
func (c *Controller) CompletePreparation(now time.Time, prep Preparation) error {
	if c.stage == AwaitFreshPreparation && !now.Before(c.deadline) {
		c.stop("Timelapse outcome export timeout")
		return errors.New(c.reason)
	}
	age := c.policy.MaxEvidenceAge
	if age <= 0 {
		age = 30 * time.Second
	}
	if c.stage != AwaitFreshPreparation || prep.ProfileID != c.prep.ProfileID || prep.AscensionID != c.prep.AscensionID ||
		prep.Build != c.prep.Build || prep.Generation != c.prep.Generation || prep.Scene != c.prep.Scene ||
		c.returnedAt.IsZero() || !prep.ExportedAt.After(c.returnedAt) || prep.ExportedAt.After(now) || now.Sub(prep.ExportedAt) > age ||
		c.latest.Screen != GameScreen || c.latest.Frame <= c.lastInput ||
		c.latest.ObservedAt.After(now) || now.Sub(c.latest.ObservedAt) > 5*time.Second {
		return fmt.Errorf("fresh Timelapse outcome export required")
	}
	// The receipt counts only purchased zones. Combat can advance the
	// run independently while the shop is open.
	if prep.runID != c.prep.runID || prep.timelapses-c.prep.timelapses != 1 ||
		prep.Zone-c.prep.Zone < c.outcome.ZonesBeaten || prep.Rubies != c.outcome.Balance {
		c.stop("Timelapse run, count, zones or balance differ from the receipt")
		return errors.New(c.reason)
	}
	if err := c.budget.ConfirmSpent(c.reservation); err != nil {
		c.stop(fmt.Sprintf("Timelapse debit acknowledgement failed: %v", err))
		return err
	}
	c.release(c.latest.Frame)
	return nil
}

func (c *Controller) release(frame uint64) {
	c.stage = Ordinary
	c.reserveHeld = false
	c.reservation = ""
	c.minimumFrame = frame
	c.latest = Observation{}
	c.outcome = Observation{}
}

// ReleaseUnpaidPreparation lets the dispatch owner resume Active allocation
// after a skipped/canceled preparation only on a newer ordinary game frame.
// F8 alone never releases the reserve, and pending payment cannot use this path.
func (c *Controller) ReleaseUnpaidPreparation(now time.Time, o Observation) error {
	if !c.reserveHeld || c.stage != Ordinary || c.reservation != "" || !c.acceptFrame(now, o) || o.Screen != GameScreen || o.Generation < c.prep.Generation || o.Scene != c.prep.Scene || o.Build != c.prep.Build {
		return fmt.Errorf("new ordinary game frame required to release unpaid preparation")
	}
	if _, ok := c.checkPending(); !ok {
		return errors.New(c.reason)
	}
	c.release(o.Frame)
	return nil
}
