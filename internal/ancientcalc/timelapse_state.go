package ancientcalc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
)

// TimelapseState contains facts from one export, never permission to spend.
// Actual Hybrid, hero/gild preparation and a free-clicker shared frame are
// separate dependencies; possession of idle Ancients is not optimal allocation.
type TimelapseState struct {
	SaveHash                     string `json:"-"`           // Identifies this export without copying its payload.
	ProfileID                    string `json:"profileId"`   // Hash; raw client/account IDs are not returned.
	AscensionID                  string `json:"ascensionId"` // Counter identity; QA increments it without a hero/zone reset. Not a stable QA budget key.
	Build                        string `json:"build"`
	Zone, HighestZone            int64
	RunHighestFinished           *int64 `json:"runHighestFinished,omitempty"`
	Rubies                       uint64
	AutoClickers                 int64
	LogAscensionStartSouls       float64
	TotalHeroSoulsFromAscensions string `json:"totalHeroSoulsFromAscensions,omitempty"`
	Ancients, Outsiders          map[string]string
	QuickEffects                 QuickAscensionEffects `json:"-"`
	QuickError                   error                 `json:"-"`
	// Missing counters allow previews but cannot authorize a purchase.
	AscensionsThisTranscension *int64 `json:"-"`
	// Quick Ascension advances both counters without starting a new run.
	CurrentRunID      string `json:"-"`
	Transcendent      *bool  `json:"-"`
	Timelapses        *int64 `json:"-"`
	ClickerPlacements *int64 `json:"-"`
	// A non-nil empty slice records a verified empty loadout. An unknown
	// reward multiplier does not make the saved equipment unreadable.
	EquippedRelics []Relic `json:"-"`
	EquipmentError error   `json:"-"`
}

type timelapseSave struct {
	ancientSave
	UniqueID                                       string `json:"uniqueId"`
	CurrentZoneHeight, Rubies, Autoclickers        json.Number
	IAPAutoClickers, DLCAutoClickers               json.RawMessage
	HighestFinishedZone, NumTimesAutoclickerPlaced json.RawMessage
	TotalHeroSoulsFromAscensions                   json.RawMessage
	Timelapses                                     json.RawMessage
	Stats                                          json.RawMessage `json:"stats"`
}

// The Steam shop starts at the next unfinished zone in this run. The HUD
// can show an earlier farming zone and HighestZone can belong to a past run.
func (s TimelapseState) TimelapseStart() int64 {
	if s.Build == SteamBuild && s.RunHighestFinished != nil {
		return *s.RunHighestFinished + 1
	}
	return s.Zone
}

func offerCounter(raw json.RawMessage) *int64 {
	var count json.Number
	if json.Unmarshal(raw, &count) == nil {
		if n, err := gildInteger(count, "offer counter"); err == nil {
			return &n
		}
	}
	return nil
}

// Only the comparison needs run metadata. A damaged optional timestamp
// must not prevent wallet reconciliation or an independent forecast.
func (save timelapseSave) offerRun(cycle int64, count *int64) (string, error) {
	var stats struct {
		CurrentAscension    struct{ ID, TranscensionID, StartTime json.Number }
		CurrentTranscension struct{ ID json.Number }
	}
	if len(save.Stats) == 0 {
		return "", nil
	}
	if err := json.Unmarshal(save.Stats, &stats); err != nil {
		return "", fmt.Errorf("invalid offer run metadata")
	}
	active := stats.CurrentAscension
	for _, raw := range []json.Number{active.TranscensionID, stats.CurrentTranscension.ID} {
		if raw == "" {
			continue
		}
		if id, err := gildInteger(raw, "run Transcension"); err != nil || id != cycle {
			return "", fmt.Errorf("offer Transcension context does not match the active run")
		}
	}
	if active.ID == "" || active.StartTime == "" || active.TranscensionID == "" || stats.CurrentTranscension.ID == "" {
		return "", nil
	}
	id, err := gildInteger(active.ID, "active Ascension ID")
	if err != nil || count != nil && id > *count {
		return "", fmt.Errorf("invalid active Ascension ID")
	}
	start, err := gildInteger(active.StartTime, "active Ascension start")
	if err != nil || start == 0 {
		return "", fmt.Errorf("invalid active Ascension start")
	}
	return fmt.Sprintf("%d/%d/%d", cycle, id, start), nil
}

type timelapseReadMode uint8

const (
	rubyWallet timelapseReadMode = iota
	timelapseForecast
	offerObservation
)

// ReadRubyState also works immediately after Transcension, when there is no
// starting soul capital for a forecast. It never grants spending permission.
func ReadRubyState(ctx context.Context, exported []byte) (TimelapseState, error) {
	return DecodeSave(ctx, exported).ReadRubyState(ctx)
}

func (d *DecodedSave) ReadRubyState(ctx context.Context) (TimelapseState, error) {
	return d.readTimelapseSave(ctx, rubyWallet)
}

// LogTimelapseCapital reads the full forecast range, including six-digit
// exponents. The purchase and reserve parsers keep their separate limits.
func LogTimelapseCapital(raw string) (float64, error) {
	if len(raw) > 10000 {
		return 0, fmt.Errorf("invalid Timelapse capital")
	}
	mantissa, power, scientific := strings.Cut(strings.ToLower(raw), "e")
	var scale int64
	if scientific {
		exponent, err := strconv.ParseInt(power, 10, 32)
		if err != nil || len(strings.TrimLeft(power, "+-")) > 6 || exponent < -99999 || exponent > 200000 {
			return 0, fmt.Errorf("invalid Timelapse exponent")
		}
		scale = exponent
	}
	n, err := Value(mantissa)
	if err != nil || n.Sign() <= 0 {
		return 0, fmt.Errorf("invalid Timelapse capital")
	}
	fraction := new(big.Float)
	exponent := n.MantExp(fraction)
	m, _ := fraction.Float64()
	log := math.Log10(m) + float64(exponent)*math.Log10(2) + float64(scale)
	if log > 200000 {
		return 0, fmt.Errorf("Timelapse capital outside the forecast range")
	}
	return log, nil
}

func ReadTimelapseState(ctx context.Context, exported []byte) (TimelapseState, error) {
	return DecodeSave(ctx, exported).ReadTimelapseState(ctx)
}

func (d *DecodedSave) ReadTimelapseState(ctx context.Context) (TimelapseState, error) {
	return d.readTimelapseSave(ctx, timelapseForecast)
}

// ReadOfferState checks exported balances and progression independently of
// the capital needed to predict how many zones a Timelapse could skip.
func ReadOfferState(ctx context.Context, exported []byte) (TimelapseState, error) {
	return DecodeSave(ctx, exported).ReadOfferState(ctx)
}

func (d *DecodedSave) ReadOfferState(ctx context.Context) (TimelapseState, error) {
	return d.readTimelapseSave(ctx, offerObservation)
}

func (d *DecodedSave) readTimelapseSave(ctx context.Context, mode timelapseReadMode) (TimelapseState, error) {
	var out TimelapseState
	payload, err := d.payloadFor(ctx)
	if err != nil {
		return out, err
	}
	var save timelapseSave
	if err := json.Unmarshal(payload, &save); err != nil {
		return out, fmt.Errorf("invalid Timelapse save")
	}
	if strings.TrimSpace(save.UniqueID) == "" || len(save.UniqueID) > 256 || strings.TrimSpace(save.Build) == "" || len(save.Build) > 64 {
		return out, fmt.Errorf("Timelapse profile/build identity unavailable")
	}
	hash := sha256.Sum256([]byte("clicker-heroes-bot/timelapse-profile/" + save.UniqueID))
	out.ProfileID = hex.EncodeToString(hash[:])
	out.SaveHash = d.SaveHash()
	out.Build = save.Build
	var resets, trans int64
	for _, f := range []struct {
		raw  json.Number
		name string
		dest *int64
	}{
		{save.CurrentZoneHeight, "current zone", &out.Zone}, {save.HighestFinishedZonePersist, "highest zone", &out.HighestZone},
		{save.Autoclickers, "Auto Clickers", &out.AutoClickers}, {save.NumWorldResets, "Ascensions", &resets}, {save.NumberOfTranscensions, "Transcensions", &trans},
	} {
		value, err := gildInteger(f.raw, f.name)
		if err != nil {
			return TimelapseState{}, err
		}
		*f.dest = value
	}
	balance, err := gildInteger(save.Rubies, "rubies")
	if err != nil {
		return TimelapseState{}, err
	}
	out.Rubies = uint64(balance)
	if out.Build == SteamBuild {
		// The Steam HUD includes regular, DLC and in-app purchases. Temporary
		// skill clickers do not contribute to the unassigned count.
		for _, raw := range []json.RawMessage{save.DLCAutoClickers, save.IAPAutoClickers} {
			if len(raw) == 0 {
				continue
			}
			n := offerCounter(raw)
			if n == nil || *n > 2000000000-out.AutoClickers {
				return TimelapseState{}, fmt.Errorf("unsupported Steam Auto Clicker count")
			}
			out.AutoClickers += *n
		}
	}
	if out.Zone < 1 || out.Zone > out.HighestZone+1 || out.AutoClickers > 2000000000 {
		return TimelapseState{}, fmt.Errorf("unsupported Timelapse zone/clicker state")
	}
	out.AscensionID = fmt.Sprintf("%d/%d", trans, resets)
	out.Timelapses = offerCounter(save.Timelapses)
	if mode == rubyWallet {
		return out, nil
	}
	if out.Build == SteamBuild && len(save.HighestFinishedZone) > 0 {
		out.RunHighestFinished = offerCounter(save.HighestFinishedZone)
		if out.RunHighestFinished == nil || *out.RunHighestFinished > out.HighestZone || *out.RunHighestFinished < out.Zone-1 {
			return TimelapseState{}, fmt.Errorf("invalid Steam run zone")
		}
	}
	if mode == offerObservation {
		out.Transcendent = save.Transcendent
		if raw := save.AscensionsThisTranscension; raw != "" {
			n, err := gildInteger(raw, "Ascensions this Transcension")
			if err != nil {
				return TimelapseState{}, err
			}
			out.AscensionsThisTranscension = &n
		}
		out.CurrentRunID, err = save.offerRun(trans, out.AscensionsThisTranscension)
		if err != nil {
			return TimelapseState{}, err
		}
		out.ClickerPlacements = offerCounter(save.NumTimesAutoclickerPlaced)
	}
	var capital struct {
		CurrentAscension struct{ HeroSoulsStart json.Number }
	}
	if err = json.Unmarshal(save.Stats, &capital); err == nil {
		out.LogAscensionStartSouls, err = LogTimelapseCapital(string(capital.CurrentAscension.HeroSoulsStart))
	}
	if err != nil && mode == timelapseForecast {
		return TimelapseState{}, fmt.Errorf("Ascension-start soul capital unavailable")
	}
	// Optional capital for the reference allocation check. A missing or
	// malformed value must not suppress the independent zone or QA forecasts.
	var total json.Number
	if json.Unmarshal(save.TotalHeroSoulsFromAscensions, &total) == nil {
		if _, err := LogTimelapseCapital(string(total)); err == nil {
			out.TotalHeroSoulsFromAscensions = string(total)
		}
	}
	out.Ancients = make(map[string]string)
	out.Outsiders = make(map[string]string)
	for _, set := range []struct {
		entries map[string]ancientSaveEntry
		dest    map[string]string
	}{{save.Ancients.Ancients, out.Ancients}, {save.Outsiders.Outsiders, out.Outsiders}} {
		if set.entries == nil {
			return TimelapseState{}, fmt.Errorf("missing Timelapse Ancient/Outsider state")
		}
		for id, entry := range set.entries {
			if _, err := Value(string(entry.Level)); err != nil {
				return TimelapseState{}, fmt.Errorf("invalid Timelapse Ancient/Outsider level")
			}
			set.dest[id] = string(entry.Level)
		}
	}
	snapshot, inventoryErr := readRelicsFromSave(ctx, save.ancientSave)
	out.EquipmentError = inventoryErr
	if inventoryErr == nil {
		out.EquippedRelics = make([]Relic, 0, snapshot.EquipmentSlots)
		for _, item := range snapshot.Items {
			if item.Slot >= 1 && item.Slot <= snapshot.EquipmentSlots {
				out.EquippedRelics = append(out.EquippedRelics, item)
			}
		}
	}
	switch {
	case save.Transcendent == nil || !*save.Transcendent:
		out.QuickError = fmt.Errorf("Quick Ascension forecast requires a transcendent save")
	case inventoryErr != nil:
		out.QuickError = inventoryErr
	default:
		out.QuickEffects, out.QuickError = quickAscensionEffects(save.AncientSoulsTotal, snapshot, out.EquippedRelics)
	}
	if ctx != nil && ctx.Err() != nil {
		return TimelapseState{}, ctx.Err()
	}
	return out, nil
}

type QuickAscensionEffects struct {
	AncientSoulsTotal        int
	LogSoulMultiplier        float64
	PrimalChanceBonusPercent float64
}

// Only the equipped relics and the current levels affect the saved reward.
// A projected Hybrid build would overstate what the shop offers now.
func quickAscensionEffects(total json.Number, snapshot RelicSnapshot, equipped []Relic) (QuickAscensionEffects, error) {
	var out QuickAscensionEffects
	var err error
	out.AncientSoulsTotal, err = prestigeInteger(total, "total Ancient Souls")
	if err != nil {
		return out, err
	}
	if relicFloat(snapshot.AncientLevels[3]) > 0 {
		return out, fmt.Errorf("legacy Solomon effect unavailable")
	}
	atman := relicFloat(snapshot.AncientLevels[13])
	for _, item := range equipped {
		for _, bonus := range item.Bonuses {
			switch bonus.AncientID {
			case 0, 3:
				return out, fmt.Errorf("unsupported equipped soul effect")
			case 13:
				atman += relicFloat(bonus.Level)
			}
		}
	}
	ponyboy := relicFloat(snapshot.OutsiderLevels[5])
	rhageist := relicFloat(snapshot.OutsiderLevels[7])
	out.LogSoulMultiplier = math.Log10(1 + 10*ponyboy*ponyboy)
	out.PrimalChanceBonusPercent = primalChanceBonus(atman, rhageist)
	return out, nil
}
