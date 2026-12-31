package ancientcalc

import (
	"errors"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

type Level struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Level string `json:"level"`
}
type Purchase struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Current  string `json:"current"`
	Target   string `json:"target"`
	Quantity string `json:"quantity"`
	Cost     string `json:"cost"`
}
type Plan struct {
	Souls      string     `json:"souls"`
	Invested   string     `json:"invested,omitempty"`
	Reserve    string     `json:"reserve"`
	Spent      string     `json:"spent"`
	Remaining  string     `json:"remaining"`
	Ascensions int        `json:"ascensions"`
	Owned      []Level    `json:"owned"`
	Rows       []Purchase `json:"rows"`
	quickRun   bool
}

// RequiresQuickVerification is only relevant for a live purchase batch.
func (p Plan) RequiresQuickVerification() bool {
	return p.quickRun && len(p.Rows) > 0
}

var ancientDecimal = regexp.MustCompile(`^(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]{1,5})?$`)

// Value parses a finite, nonnegative decimal amount without using OCR log10 values.
func Value(s string) (*big.Float, error) {
	if len(s) > 10000 || !ancientDecimal.MatchString(s) {
		return nil, errors.New("invalid Ancient quantity")
	}
	n, _, err := big.ParseFloat(s, 10, 256, big.ToNearestEven)
	if err != nil || n.IsInf() || n.Sign() < 0 {
		return nil, errors.New("invalid Ancient quantity")
	}
	return n, nil
}

// Prices and the virtual bank are integral. Subtract the decimal floor
// exactly before converting whole spendable souls to search precision.
func spendableSouls(wallet, reserve *big.Rat) *big.Float {
	available := new(big.Rat).Sub(wallet, reserve)
	return aNew().SetMode(big.ToNegativeInf).SetInt(new(big.Int).Quo(available.Num(), available.Denom()))
}

// ExactDecimal formats a finite decimal, using scientific notation when it preserves the exact value.
func ExactDecimal(amount *big.Rat) string {
	short := aString(aNew().SetRat(amount))
	if parsed, ok := new(big.Rat).SetString(short); ok && parsed.Cmp(amount) == 0 {
		return short
	}
	places, _ := amount.FloatPrec()
	return amount.FloatString(places)
}

// Sum the prices actually published for the retained rows, including a
// possible replacement Morgulis batch. The purchase worker uses these strings.
func (p Plan) withTotals() (Plan, error) {
	wallet, _ := new(big.Rat).SetString(p.Souls)
	spent := new(big.Rat)
	for _, row := range p.Rows {
		cost, ok := new(big.Rat).SetString(row.Cost)
		if !ok {
			return Plan{}, errors.New("invalid Ancient purchase cost")
		}
		spent.Add(spent, cost)
	}
	if spent.Cmp(wallet) > 0 {
		return Plan{}, errors.New("calculated spend exceeds wallet")
	}
	p.Spent, p.Remaining = ExactDecimal(spent), ExactDecimal(new(big.Rat).Sub(wallet, spent))
	return p, p.Validate()
}

// Validate checks plan identities, amounts and reserve limits.
func (p Plan) Validate() error {
	if p.Ascensions < 0 || len(p.Owned) == 0 || len(p.Owned) > 100 || len(p.Rows) > len(p.Owned) {
		return errors.New("invalid Ancient plan roster")
	}
	totals := make([]*big.Rat, 4)
	for i, s := range []string{p.Souls, p.Reserve, p.Spent, p.Remaining} {
		if _, err := Value(s); err != nil {
			return err
		}
		totals[i], _ = new(big.Rat).SetString(s)
	}
	if p.Invested != "" {
		if _, err := Value(p.Invested); err != nil {
			return err
		}
	}
	if new(big.Rat).Add(totals[2], totals[3]).Cmp(totals[0]) != 0 || totals[3].Cmp(totals[1]) < 0 {
		return errors.New("Ancient plan exceeds soul budget or reserve")
	}
	owned := map[int]Level{}
	for _, a := range p.Owned {
		if a.ID <= 0 || a.Name == "" || len(a.Name) > 60 || strings.ContainsAny(a.Name, "\r\n") {
			return errors.New("invalid Ancient identity")
		}
		level, err := Value(a.Level)
		if err != nil || level.Sign() <= 0 {
			return errors.New("invalid owned Ancient level")
		}
		if _, exists := owned[a.ID]; exists {
			return errors.New("duplicate Ancient identity")
		}
		owned[a.ID] = a
	}
	seen := map[int]bool{}
	sum := new(big.Rat)
	for _, a := range p.Rows {
		old, ok := owned[a.ID]
		if !ok || old.Name != a.Name || old.Level != a.Current || seen[a.ID] {
			return errors.New("Ancient plan targets an unknown or duplicate Ancient")
		}
		seen[a.ID] = true
		current, err := Value(a.Current)
		if err != nil {
			return err
		}
		target, err := Value(a.Target)
		if err != nil {
			return err
		}
		quantity, err := Value(a.Quantity)
		if err != nil {
			return err
		}
		if _, err := Value(a.Cost); err != nil {
			return err
		}
		cost, _ := new(big.Rat).SetString(a.Cost)
		sum.Add(sum, cost)
		if quantity.Sign() <= 0 || target.Cmp(current) <= 0 {
			return errors.New("Ancient purchase must increase an owned level")
		}
	}
	if sum.Cmp(totals[2]) != 0 {
		return errors.New("Ancient purchase costs do not match spent souls")
	}
	return nil
}

// InputQuantity truncates to six significant digits so the visible text field
// never requests more levels than the calculator planned.
func InputQuantity(quantity string) (string, error) {
	if _, err := Value(quantity); err != nil {
		return "", err
	}
	rat, ok := new(big.Rat).SetString(quantity)
	if !ok {
		return "", errors.New("invalid Ancient purchase quantity")
	}
	integer := new(big.Int).Quo(rat.Num(), rat.Denom())
	if integer.Sign() <= 0 {
		return "", errors.New("Ancient quantity is below one level")
	}
	digits := integer.String()
	if len(digits) <= 6 {
		return digits, nil
	}
	significant := strings.TrimRight(digits[:6], "0")
	if len(significant) == 1 {
		return significant + "e" + strconv.Itoa(len(digits)-1), nil
	}
	return significant[:1] + "." + significant[1:] + "e" + strconv.Itoa(len(digits)-1), nil
}
