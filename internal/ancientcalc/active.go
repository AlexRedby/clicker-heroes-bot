package ancientcalc

import (
	"context"
	"math"
	"math/big"
	"slices"
	"strconv"
)

// Active multipliers from scoreActiveRelics, with constant denominators
// omitted so equal products compare equally. This assumes sustained clicks,
// critical hits, gilds, chest income and Golden Clicks.
var activeEffects = [...]struct {
	id, base, perLevel int
	gold               bool
}{
	{8, 20, 1, true}, {9, 2, 1, true}, {10, 10, 3, true},
	{15, 20, 3, false}, {19, 5, 1, false}, {28, 50, 1, false},
}

type activeBatch struct {
	row            Purchase
	cost, quantity int
}

// Enumerate single-row purchases only. Prices are monotone, and the caller
// bounds even the discounted level count below the six-digit input limit.
func activeBatches(ctx context.Context, a Level, formula string, limit int, discount *big.Float, price ancientPricing) ([]activeBatch, error) {
	batches := []activeBatch{{}} // Keeping the existing level is always allowed.
	if a.ID == 0 {
		return batches, nil
	}
	old := aConst(a.Level)
	for q := 1; ; q++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		target := aAdd(old, aNew().SetInt64(int64(q)))
		c, err := price(formula, old, target, discount)
		if err != nil {
			return nil, err
		}
		n, _ := c.Int64()
		if n > int64(limit) {
			return batches, nil
		}
		row := Purchase{a.ID, a.Name, a.Level, aString(target), strconv.Itoa(q), strconv.FormatInt(n, 10)}
		batches = append(batches, activeBatch{row, int(n), q})
	}
}

type activeChoice struct {
	damage, gold float64
	rows         [len(activeEffects)]*Purchase
}

// Keep the model's other purchases (skills, combo, farming and capped effects)
// fixed. For each exact spend, only the best product of independent bonuses
// can win. Evaluate Morgulis last because its bonus is additive with the wallet.
func optimizeActive(ctx context.Context, p Plan, beyond bool, discount *big.Float, price ancientPricing) (Plan, error) {
	owned := make(map[int]Level)
	for _, a := range p.Owned {
		owned[a.ID] = a
	}
	wallet, _ := new(big.Rat).SetString(p.Souls)
	reserve, _ := new(big.Rat).SetString(p.Reserve)
	variable := map[int]bool{16: true}
	for _, effect := range activeEffects {
		variable[effect.id] = true
	}
	fixed := make([]Purchase, 0, len(p.Rows))
	for _, row := range p.Rows {
		if !variable[row.ID] {
			fixed = append(fixed, row)
			cost, _ := new(big.Rat).SetString(row.Cost)
			wallet.Sub(wallet, cost)
		}
	}
	// For linear level prices, maximizing damage * gold^w gives gold/damage
	// target levels sqrt(w) at high levels. Preserve the Active model's ratios.
	ratio := .926
	if beyond {
		ratio = .905
	}
	score := func(c activeChoice, souls float64) float64 {
		return c.damage * souls * math.Pow(c.gold, ratio*ratio)
	}
	limit, _ := spendableSouls(wallet, reserve).Int64()
	dp := make([]activeChoice, limit+1)
	dp[0] = activeChoice{damage: 1, gold: 1}
	for i, effect := range activeEffects {
		a := owned[effect.id]
		batches, err := activeBatches(ctx, a, "linear", int(limit), discount, price)
		if err != nil {
			return Plan{}, err
		}
		if len(batches) == 1 {
			continue // Constant factor across all choices.
		}
		old, _ := strconv.Atoi(a.Level)
		next := make([]activeChoice, len(dp))
		for _, batch := range batches {
			factor := float64(effect.base + effect.perLevel*(old+batch.quantity))
			for used, prev := range dp[:len(dp)-batch.cost] {
				if prev.damage == 0 {
					continue
				}
				if effect.gold {
					prev.gold *= factor
				} else {
					prev.damage *= factor
				}
				spend := used + batch.cost
				if score(prev, 1) > score(next[spend], 1) {
					if batch.quantity > 0 {
						prev.rows[i] = &batch.row
					}
					next[spend] = prev
				}
			}
		}
		dp = next
	}

	morg := owned[16]
	batches, err := activeBatches(ctx, morg, "one", int(limit), discount, price)
	if err != nil {
		return Plan{}, err
	}
	old, _ := strconv.Atoi(morg.Level)
	balance, _ := wallet.Float64()
	var best activeChoice
	var bestMorg activeBatch
	var bestScore float64
	var bestSpend int
	for _, batch := range batches {
		for used, c := range dp[:len(dp)-batch.cost] {
			spend := used + batch.cost
			souls := 100 + 10*(balance-float64(spend)) + 11*float64(old+batch.quantity)
			value := score(c, souls)
			if value > bestScore || value == bestScore && spend < bestSpend {
				best, bestMorg, bestScore, bestSpend = c, batch, value, spend
			}
		}
	}
	p.Rows = fixed
	for _, row := range best.rows {
		if row != nil {
			p.Rows = append(p.Rows, *row)
		}
	}
	if bestMorg.quantity != 0 {
		p.Rows = append(p.Rows, bestMorg.row)
	}
	slices.SortFunc(p.Rows, func(a, b Purchase) int { return a.ID - b.ID })
	return p.withTotals()
}
