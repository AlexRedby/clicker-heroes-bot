package ancientcalc

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// Names and upgrade thresholds from the official 1.0e12-6144 client TextAssets:
// https://cdn.clickerheroes.com/gamebuild/builds/6144_new2/Build/6144.data.unityweb
//
//go:embed assets/gild-heroes.json
var gildHeroData []byte

const maxGildInteger = 9007199254740991 // The client uses native doubles.

type GildHero struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Level  int64  `json:"level"`
	Gilds  int64  `json:"gilds"`
	Locked bool   `json:"locked"`
}

// TimelapseGildForecast is supplied by the Timelapse model for one save.
// HeroID/Level describe preparation BEFORE the Timelapse, not its end state.
// WithTransferZones must include the soul debit and changed gild distribution;
// WithoutTransferZones is the same forecast without that paid preparation.
// Leave both at zero for a requirements-only preview with unknown benefit.
type TimelapseGildForecast struct {
	SaveHash string `json:"saveHash"`
	HeroID   int    `json:"heroID"`
	Level    int64  `json:"level"`
	// StageUpgrade identifies a required catalog upgrade, possibly on a different hero.
	StageUpgrade         int   `json:"stageUpgrade,omitempty"`
	ComparisonKnown      bool  `json:"comparisonKnown,omitempty"`
	WithoutTransferZones int64 `json:"withoutTransferZones"`
	WithTransferZones    int64 `json:"withTransferZones"`
}

type GildPlan struct {
	PreviewOnly           bool            `json:"previewOnly"`
	PreparationReady      bool            `json:"preparationReady,omitempty"`
	PreparationReasons    []string        `json:"preparationReasons,omitempty"`
	Eligible              bool            `json:"eligible"`
	SaveHash              string          `json:"saveHash"`
	Ascensions            int64           `json:"ascensions"`
	Transcensions         int64           `json:"transcensions"`
	TranscensionTimestamp int64           `json:"transcensionTimestamp"`
	Target                GildHero        `json:"target"`
	Heroes                []GildHero      `json:"heroes"`
	TotalGilds            int64           `json:"totalGilds"`
	MoveGilds             int64           `json:"moveGilds"`
	UnitCost              int             `json:"unitCost"`
	Cost                  string          `json:"cost"`
	Allowance             string          `json:"allowance"`
	Souls                 string          `json:"souls"`
	Reserve               string          `json:"reserve"`
	Remaining             string          `json:"remaining"`
	RequiredLevel         int64           `json:"requiredLevel,omitempty"`
	UpgradeNeeds          []HeroSetupHero `json:"upgradeNeeds,omitempty"`
	IncompleteHeroes      []int           `json:"incompleteHeroes,omitempty"`
	MissingUpgrades       []int           `json:"missingUpgrades"`
	Reasons               []string        `json:"reasons"`

	// Saved passive DPS by hero before gilds and Ancients, in log10 space.
	HeroLogDPS map[int]float64 `json:"-"`
	// Include non-damage upgrades when checking offers from the same run.
	PurchasedUpgrades     map[int64]bool `json:"-"`
	PaidForRubyMultiplier bool           `json:"-"`
}

const gildsAlreadyOnTarget = "all gilds are already on the target"

// PreparationBlockers omits the no-op reason that prevents a transfer
// precisely when the desired gild distribution is already in place.
func (p GildPlan) PreparationBlockers() []string {
	var blockers []string
	for _, reason := range p.Reasons {
		if reason != gildsAlreadyOnTarget {
			blockers = append(blockers, reason)
		}
	}
	return blockers
}

type gildSaveHero struct {
	ID, UID, Level, EpicLevel json.Number
	Locked                    *bool
}

type gildSaveHeroes map[string]gildSaveHero

func (heroes *gildSaveHeroes) UnmarshalJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	token, err := d.Token()
	if err != nil || token != json.Delim('{') {
		return errors.New("gild save is missing a hero roster")
	}
	*heroes = make(gildSaveHeroes)
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return err
		}
		key := token.(string)
		if _, exists := (*heroes)[key]; exists || len(*heroes) >= 54 {
			return errors.New("duplicate or oversized gild hero roster")
		}
		var hero gildSaveHero
		if err := d.Decode(&hero); err != nil {
			return err
		}
		(*heroes)[key] = hero
	}
	_, err = d.Token()
	return err
}

func gildDecimal(raw, label string) (*big.Rat, error) {
	if _, err := Value(raw); err != nil {
		return nil, fmt.Errorf("invalid %s", label)
	}
	n, ok := new(big.Rat).SetString(raw)
	if !ok {
		return nil, fmt.Errorf("invalid %s", label)
	}
	return n, nil
}

func gildInteger(raw json.Number, label string) (int64, error) {
	n, err := gildDecimal(string(raw), label)
	if err != nil || !n.IsInt() || !n.Num().IsInt64() || n.Num().Int64() > maxGildInteger {
		return 0, fmt.Errorf("invalid %s: expected a bounded nonnegative integer", label)
	}
	return n.Num().Int64(), nil
}

func gildDecimalPlaces(raw string) int {
	mantissa, exponent, _ := strings.Cut(strings.ToLower(raw), "e")
	e, _ := strconv.Atoi(exponent)
	_, fraction, _ := strings.Cut(mantissa, ".")
	return max(0, len(fraction)-e)
}

func gildDecimalString(n *big.Rat, places int) string {
	text := n.FloatString(places)
	if places > 0 {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	return text
}

// CalculateGilds produces a read-only preview, never an executable action plan.
// Eligible means this snapshot fits the policy; live application still needs
// fresh state, modal ownership and native verification in the shared pipeline.
func CalculateGilds(ctx context.Context, exported []byte, reserve string) (GildPlan, error) {
	return DecodeSave(ctx, exported).CalculateGilds(ctx, reserve)
}

func (d *DecodedSave) CalculateGilds(ctx context.Context, reserve string) (GildPlan, error) {
	return d.calculateGilds(ctx, reserve, TimelapseGildForecast{}, transferPlan)
}

func (forecast TimelapseGildForecast) validate(hash string) error {
	if forecast.SaveHash != hash {
		return errors.New("Timelapse gild forecast does not match the save")
	}
	if forecast.HeroID < 1 || forecast.HeroID > 54 || forecast.Level < 1 || forecast.Level > maxGildInteger || forecast.WithoutTransferZones < 0 || forecast.WithoutTransferZones > maxGildInteger || forecast.WithTransferZones < 0 || forecast.WithTransferZones > maxGildInteger {
		return errors.New("invalid Timelapse gild forecast")
	}
	return nil
}

// ReadTimelapseHeroes checks the forecast target and its prerequisite
// upgrades without quoting a transfer, benefit or spending allowance.
func ReadTimelapseHeroes(ctx context.Context, exported []byte, forecast TimelapseGildForecast) (GildPlan, error) {
	return DecodeSave(ctx, exported).ReadTimelapseHeroes(ctx, forecast)
}

func (d *DecodedSave) ReadTimelapseHeroes(ctx context.Context, forecast TimelapseGildForecast) (GildPlan, error) {
	return d.calculateForecastGilds(ctx, "", forecast, heroRequirements)
}

// CalculateTimelapseGilds checks a forecast-selected hero using current save
// levels, passive damage and budget. It never authorizes gameplay input.
func CalculateTimelapseGilds(ctx context.Context, exported []byte, reserve string, forecast TimelapseGildForecast) (GildPlan, error) {
	return DecodeSave(ctx, exported).CalculateTimelapseGilds(ctx, reserve, forecast)
}

func (d *DecodedSave) CalculateTimelapseGilds(ctx context.Context, reserve string, forecast TimelapseGildForecast) (GildPlan, error) {
	p, err := d.calculateForecastGilds(ctx, reserve, forecast, transferPlan)
	if err != nil {
		return p, err
	}
	if len(p.IncompleteHeroes) > 0 {
		p.Reasons = append(p.Reasons, "saved hero damage upgrades are incomplete or inconsistent")
	}
	if p.Target.Level < p.RequiredLevel {
		p.Reasons = append(p.Reasons, "forecast hero has not reached the required preparation level")
	}
	p.PreparationReasons = p.PreparationBlockers()
	p.PreparationReady = len(p.PreparationReasons) == 0
	if !forecast.ComparisonKnown && forecast.WithTransferZones == 0 && forecast.WithoutTransferZones == 0 {
		if p.MoveGilds > 0 {
			p.Reasons = append(p.Reasons, "zone gain after the gild transfer and soul debit is unknown")
		}
	} else if p.MoveGilds > 0 && forecast.WithTransferZones <= forecast.WithoutTransferZones {
		p.Reasons = append(p.Reasons, "forecast shows no zone gain from transferring gilds")
	}
	p.Eligible = len(p.Reasons) == 0
	return p, nil
}

// ReadOfferRoster returns the saved wallet, heroes, upgrades and passive DPS
// for offline comparison. It does not plan a gild transfer.
func ReadOfferRoster(ctx context.Context, exported []byte) (GildPlan, error) {
	return DecodeSave(ctx, exported).ReadOfferRoster(ctx)
}

func (d *DecodedSave) ReadOfferRoster(ctx context.Context) (GildPlan, error) {
	return d.calculateGilds(ctx, "", TimelapseGildForecast{}, offerRoster)
}

type gildReadMode uint8

const (
	transferPlan gildReadMode = iota
	offerRoster
	heroRequirements
)

func (d *DecodedSave) calculateForecastGilds(ctx context.Context, reserve string, forecast TimelapseGildForecast, mode gildReadMode) (GildPlan, error) {
	if hash := d.SaveHash(); hash != "" {
		if err := forecast.validate(hash); err != nil {
			return GildPlan{PreviewOnly: true}, err
		}
	}
	return d.calculateGilds(ctx, reserve, forecast, mode)
}

func (d *DecodedSave) calculateGilds(ctx context.Context, reserve string, forecast TimelapseGildForecast, mode gildReadMode) (GildPlan, error) {
	targetID := forecast.HeroID
	p := GildPlan{PreviewOnly: true, UnitCost: 80, Heroes: []GildHero{}, MissingUpgrades: []int{}, Reasons: []string{}}
	if ctx == nil {
		ctx = context.Background()
	}
	payload, err := d.payloadFor(ctx)
	if err != nil {
		return p, err
	}
	var save struct {
		HeroSouls, NumWorldResets, NumberOfTranscensions, TranscensionTimestamp json.Number
		HeroCollection                                                          struct{ Heroes gildSaveHeroes }
		Upgrades                                                                map[string]*bool
		PaidForRubyMultiplier                                                   bool
	}
	if err := json.Unmarshal(payload, &save); err != nil {
		return p, fmt.Errorf("invalid gild save: %w", err)
	}
	if len(save.HeroCollection.Heroes) == 0 || save.Upgrades == nil {
		return p, errors.New("gild save is missing heroes or upgrades")
	}
	wallet, err := gildDecimal(string(save.HeroSouls), "Hero Souls")
	if err != nil {
		return p, err
	}
	for _, field := range []struct {
		raw  json.Number
		name string
		out  *int64
	}{{save.NumWorldResets, "Ascension count", &p.Ascensions}, {save.NumberOfTranscensions, "Transcension count", &p.Transcensions}, {save.TranscensionTimestamp, "Transcension timestamp", &p.TranscensionTimestamp}} {
		*field.out, err = gildInteger(field.raw, field.name)
		if err != nil {
			return p, err
		}
	}
	var definitions []setupHero
	if err := json.Unmarshal(gildHeroData, &definitions); err != nil {
		return p, err
	}
	// Missing rows could hide source gilds and understate the transfer cost.
	if len(definitions) != 54 || len(save.HeroCollection.Heroes) != len(definitions) {
		return p, errors.New("incomplete gild hero roster")
	}
	for key := range save.HeroCollection.Heroes {
		id, err := strconv.Atoi(key)
		if err != nil || id < 1 || id > len(definitions) || strconv.Itoa(id) != key {
			return p, errors.New("unknown gild hero ID")
		}
	}
	if mode == offerRoster {
		p.PurchasedUpgrades = make(map[int64]bool, len(save.Upgrades))
		p.PaidForRubyMultiplier = save.PaidForRubyMultiplier
	}
	for key, bought := range save.Upgrades {
		id, err := strconv.ParseInt(key, 10, 64)
		if err != nil || id < 1 || id > maxGildInteger || strconv.FormatInt(id, 10) != key || bought == nil {
			return p, errors.New("invalid gild upgrade data")
		}
		if mode == offerRoster && *bought {
			p.PurchasedUpgrades[id] = true
		}
	}
	for _, def := range definitions {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		hero := save.HeroCollection.Heroes[strconv.Itoa(def.ID)]
		id, e1 := gildInteger(hero.ID, "hero ID")
		uid, e2 := gildInteger(hero.UID, "hero UID")
		level, e3 := gildInteger(hero.Level, "hero level")
		gilds, e4 := gildInteger(hero.EpicLevel, "hero gild count")
		if err := errors.Join(e1, e2, e3, e4); err != nil {
			return p, err
		}
		if id != int64(def.ID) || uid != id || hero.Locked == nil || (*hero.Locked && level > 0) {
			return p, errors.New("mismatched gild hero identity or ownership")
		}
		row := GildHero{def.ID, def.Name, level, gilds, *hero.Locked}
		p.Heroes = append(p.Heroes, row)
		p.TotalGilds += gilds
		if (targetID == 0 && !row.Locked && row.Level > 0) || targetID == def.ID {
			p.Target = row
		}
	}
	if mode == heroRequirements {
		if err := p.checkUpgrades(definitions, save.Upgrades, forecast); err != nil {
			return p, err
		}
		return p, ctx.Err()
	}
	if targetID != 0 || mode == offerRoster {
		p.savedHeroDamage(definitions, save.Upgrades, save.PaidForRubyMultiplier)
	}
	if mode == offerRoster {
		p.Souls = string(save.HeroSouls)
		return p, ctx.Err()
	}
	if p.Target.ID == 0 {
		p.Reasons = append(p.Reasons, "no purchased hero")
	} else {
		p.MoveGilds = p.TotalGilds - p.Target.Gilds
		label := "latest hero"
		if targetID != 0 {
			label = "forecast hero"
			if p.Target.Locked || p.Target.Level == 0 {
				p.Reasons = append(p.Reasons, "forecast hero is not purchased")
			}
		}
		// Only the offline Timelapse catalog extends past active progression.
		if targetID == 0 && (p.Target.ID < 28 || p.Target.ID > 46) {
			p.Reasons = append(p.Reasons, "latest hero is outside the supported Atlas-Xavira progression")
		}
		if targetID != 0 && targetID < 28 && targetID != 6 && targetID != 7 && targetID != 16 {
			p.Reasons = append(p.Reasons, "forecast hero is outside the supported Timelapse catalog")
		}
		if p.Target.Level < 1000 {
			p.Reasons = append(p.Reasons, label+" has not reached level 1000")
		}
		if err := p.checkUpgrades(definitions, save.Upgrades, forecast); err != nil {
			return p, err
		}
	}
	if p.TotalGilds == 0 {
		p.Reasons = append(p.Reasons, "no gilds")
	} else if p.Target.ID != 0 && p.MoveGilds == 0 {
		p.Reasons = append(p.Reasons, gildsAlreadyOnTarget)
	}
	reserve = strings.TrimSpace(reserve)
	percent := strings.HasSuffix(reserve, "%")
	rawReserve := strings.TrimSpace(strings.TrimSuffix(reserve, "%"))
	protected, err := gildDecimal(rawReserve, "soul reserve")
	if err != nil {
		return p, err
	}
	places := gildDecimalPlaces(rawReserve)
	if percent {
		if protected.Cmp(big.NewRat(100, 1)) > 0 {
			return p, errors.New("reserve percentage must be from 0 to 100")
		}
		protected.Mul(protected, wallet).Quo(protected, big.NewRat(100, 1))
		places += gildDecimalPlaces(string(save.HeroSouls)) + 2
	}
	places = max(places, gildDecimalPlaces(string(save.HeroSouls)))
	cost := new(big.Int).Mul(big.NewInt(p.MoveGilds), big.NewInt(80))
	remaining := new(big.Rat).Sub(wallet, new(big.Rat).SetInt(cost))
	p.Cost = cost.String()
	p.Allowance = new(big.Int).Mul(big.NewInt(p.TotalGilds), big.NewInt(80)).String()
	p.Souls = string(save.HeroSouls)
	p.Reserve, p.Remaining = gildDecimalString(protected, places), gildDecimalString(remaining, places)
	if remaining.Cmp(protected) < 0 && (targetID == 0 || p.MoveGilds > 0) {
		p.Reasons = append(p.Reasons, "transfer would exceed the wallet or protected reserve")
	}
	p.SaveHash = d.SaveHash()
	p.Eligible = len(p.Reasons) == 0
	return p, ctx.Err()
}

// A stage can depend on another hero. Inspect the catalog thresholds even
// when the reference rounded the stage's first level down by one.
func (p *GildPlan) checkUpgrades(defs []setupHero, bought map[string]*bool, forecast TimelapseGildForecast) error {
	p.RequiredLevel = forecast.Level
	target := defs[p.Target.ID-1]
	if forecast.HeroID == 0 {
		for _, up := range target.Upgrades {
			if b := bought[strconv.Itoa(up.ID)]; up.Level <= p.Target.Level && (b == nil || !*b) {
				p.MissingUpgrades = append(p.MissingUpgrades, up.ID)
			}
		}
		if len(p.MissingUpgrades) > 0 {
			p.Reasons = append(p.Reasons, "available target upgrades are not purchased")
		}
		return nil
	}

	owners := make(map[int]int)
	upgrades := make(map[int]setupUpgrade)
	for _, def := range defs {
		for _, up := range def.Upgrades {
			owners[up.ID], upgrades[up.ID] = def.ID, up
		}
	}
	levels := make(map[int]int64)
	seen := make(map[int]bool)
	var require func(int) error
	require = func(id int) error {
		if seen[id] {
			return nil
		}
		seen[id] = true
		up, ok := upgrades[id]
		if !ok || up.Kind == "reset" || id == 132 {
			return errors.New("invalid Timelapse upgrade requirement")
		}
		if id == forecast.StageUpgrade && owners[id] == p.Target.ID {
			p.RequiredLevel = max(p.RequiredLevel, up.Level)
		}
		for _, prereq := range up.Prerequisites {
			if err := require(prereq); err != nil {
				return err
			}
		}
		if b := bought[strconv.Itoa(id)]; b != nil && *b && p.Heroes[owners[id]-1].Level >= up.Level {
			return nil
		}
		p.MissingUpgrades = append(p.MissingUpgrades, id)
		levels[owners[id]] = max(levels[owners[id]], up.Level)
		return nil
	}
	if forecast.StageUpgrade != 0 {
		// The catalog's cumulative cross-hero stages are not necessarily
		// linked by unlock prerequisites. Each earlier bonus is required.
		owner, known := owners[forecast.StageUpgrade]
		if !known || upgrades[forecast.StageUpgrade].beneficiary(owner) != p.Target.ID {
			return errors.New("invalid Timelapse upgrade requirement")
		}
		for _, up := range defs[owner-1].Upgrades {
			if up.ID < forecast.StageUpgrade && up.DPSTarget == p.Target.ID {
				if err := require(up.ID); err != nil {
					return err
				}
			}
		}
		if err := require(forecast.StageUpgrade); err != nil {
			return err
		}
	}
	for _, up := range target.Upgrades {
		if up.Level <= max(p.RequiredLevel, p.Target.Level) {
			if err := require(up.ID); err != nil {
				return err
			}
		}
	}
	for _, hero := range p.Heroes {
		if minimum, ok := levels[hero.ID]; ok {
			p.UpgradeNeeds = append(p.UpgradeNeeds, HeroSetupHero{ID: hero.ID, Level: hero.Level, RequiredLevel: minimum, NeedsLevels: hero.Level < minimum})
		}
	}
	if len(p.MissingUpgrades) > 0 {
		p.Reasons = append(p.Reasons, "required preparation upgrades are not purchased")
	}
	return nil
}
