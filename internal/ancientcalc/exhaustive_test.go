package ancientcalc

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The allocation model fixes every minimum target at a given integer base.
// Maximize that base first (including the virtual bank when Morgulis is absent).
// Only Morgulis can then be increased. Maximize 11*levels - 10*guarded cost
// among strictly profitable extensions, retaining the original row on ties.
// This is an oracle for those rules, not a model of global game damage.
type smallBuild struct {
	levels map[int]int
	chor   int
	ratio  int // Fragsworth/Siyalatas in tenths, zero selects Active
	beyond bool
}

type smallRow struct{ target, cost int }

// Independent small-integer price model. Outside the exact client ranges,
// positive endpoint allowances push even an integral discounted charge to
// the next integer. The second ceiling adds one more. With Chor 0..2 the
// smallest nonzero fractional gap is 1/400, much larger than the allowances.
func (s smallBuild) price(id, old, target, loss int) int {
	if target <= old {
		return 0
	}
	raw := 0
	for level := old + 1; level <= target; level++ {
		switch id {
		case 16:
			raw++
		case 13:
			raw += 1 << level
		default:
			raw += level
		}
	}
	if s.chor == 0 && (id == 16 && target <= 10 || id != 16 && id != 13 && target <= 4) {
		return raw + loss
	}
	num, den := 1, 1
	for i := 0; i < s.chor; i++ {
		num *= 19
		den *= 20
	}
	return raw*num/den + 2 + loss
}

func (s smallBuild) target(id, base int) int {
	active, shared := 10*base, 10*base
	if s.ratio > 0 {
		active = base * s.ratio
		shared = max(active, shared)
	}
	switch id {
	case 5:
		return base
	case 19, 15:
		return (active + 9) / 10
	case 16:
		return (shared*shared + 99) / 100
	case 4, 8:
		if id == 4 {
			shared = 10 * base
		}
		factor := 926
		if s.beyond {
			factor = 905
		}
		return (shared*factor + 9999) / 10000
	case 13: // No Transcension. Smallest n with 2^n >= shared/10.
		n := 0
		for 10<<n < shared {
			n++
		}
		return n
	default:
		panic("unsupported small oracle Ancient")
	}
}

func (s smallBuild) exhaustive(budget, loss int) map[int]smallRow {
	var best map[int]smallRow
	old := s.levels[16]
	// For the tested domain (wallet <= 120, initial levels <= 9,
	// discount >= 0.9025), base 32 and 160 added levels are unaffordable.
	// Include zero and bases below the saved level for uneven rosters.
	for base := 0; base <= 32; base++ {
		rows := make(map[int]smallRow)
		left := budget
		for id, current := range s.levels {
			target := s.target(id, base)
			if target > current {
				cost := s.price(id, current, target, loss)
				rows[id] = smallRow{target, cost}
				left -= cost
			}
		}
		if old == 0 {
			left -= s.target(16, base)
		}
		if left < 0 {
			continue
		}
		best = rows
		if old == 0 {
			continue
		}
		initial := rows[16]
		start := max(initial.target, old)
		bestGain := 11*(start-old) - 10*initial.cost
		for target := start + 1; target <= old+160; target++ {
			cost := s.price(16, old, target, loss)
			gain := 11*(target-old) - 10*cost
			if cost <= left+initial.cost && gain > 0 && gain > bestGain &&
				11*(target-start) > 10*s.price(16, start, target, loss) {
				bestGain = gain
				best[16] = smallRow{target, cost}
			}
		}
	}
	return best
}

func TestAncientExhaustiveSmallPlans(t *testing.T) {
	for _, s := range []smallBuild{
		{levels: map[int]int{19: 1, 16: 1}},
		{levels: map[int]int{19: 5, 16: 9}},
		{levels: map[int]int{19: 4, 15: 1, 13: 1, 8: 2}},
		{levels: map[int]int{19: 1, 16: 3, 15: 2, 13: 1}, chor: 1},
		{levels: map[int]int{5: 2, 4: 1, 19: 1, 16: 1, 8: 1}, ratio: 5},
		{levels: map[int]int{5: 1, 4: 1, 19: 2, 13: 1}, ratio: 15, chor: 2, beyond: true},
	} {
		t.Run(fmt.Sprint(s), func(t *testing.T) {
			for wallet := 0; wallet <= 120; wallet++ {
				for _, reserve := range []string{"0", "25%", "100%", "0.1"} {
					if wallet == 0 && reserve == "0.1" {
						continue
					}
					checkSmallPlan(t, s, strconv.Itoa(wallet), reserve)
				}
			}
			for _, wallet := range []string{"0.1", "4.1", "7.1", "9.9", "10.1", "17.1", "91.1"} {
				for _, reserve := range []string{"0.1", "100%"} {
					checkSmallPlan(t, s, wallet, reserve)
				}
			}
		})
	}
}

func TestAncientBudgetBoundaries(t *testing.T) {
	s := smallBuild{levels: map[int]int{19: 1, 16: 1}}
	for _, tc := range []struct{ wallet, reserve string }{
		{"8.4", "1.4"}, // 3 + 4 guarded souls fit exactly.
		{"0.023", "100%"},
		{"6", "1." + strings.Repeat("0", 120) + "1"},
		{"5." + strings.Repeat("0", 120) + "1", "0"},
	} {
		t.Run(tc.wallet+"/"+tc.reserve, func(t *testing.T) { checkSmallPlan(t, s, tc.wallet, tc.reserve) })
	}
}

func smallFunds(t *testing.T, wallet, reserve string) (*big.Rat, *big.Rat, int, int) {
	t.Helper()
	souls := exactPlanAmount(t, wallet)
	floor := exactPlanAmount(t, strings.TrimSuffix(reserve, "%"))
	if strings.HasSuffix(reserve, "%") {
		floor.Mul(floor, souls).Quo(floor, big.NewRat(100, 1))
	}
	available := new(big.Rat).Sub(souls, floor)
	budget := int(new(big.Int).Quo(available.Num(), available.Denom()).Int64())
	loss := 1
	if souls.IsInt() && souls.Cmp(big.NewRat(10, 1)) < 0 {
		loss = 0
	}
	return souls, floor, budget, loss
}

func (s smallBuild) save(wallet string) ancientSave {
	save := smallAllocationSave(0, s.chor, false)
	save.HeroSouls = json.Number(wallet)
	for id, current := range s.levels {
		save.Ancients.Ancients[strconv.Itoa(id)] = ancientSaveEntry{Level: json.Number(strconv.Itoa(current))}
	}
	return save
}

func checkSmallPlan(t *testing.T, s smallBuild, wallet, reserve string) {
	t.Helper()
	souls, floor, budget, loss := smallFunds(t, wallet, reserve)
	want := s.exhaustive(budget, loss)
	save := s.save(wallet)
	mode := ActiveBuild
	var ratio *big.Float
	if s.ratio > 0 {
		mode = HybridBuild
		ratio = aConst(fmt.Sprintf("%d.%d", s.ratio/10, s.ratio%10))
	}
	got, err := guardedModel(save, reserve, s.beyond, mode, ratio)
	if err != nil {
		t.Fatalf("wallet %s reserve %s: %v", wallet, reserve, err)
	}
	spent := 0
	for _, row := range got.Rows {
		expected, ok := want[row.ID]
		if !ok || row.Current != strconv.Itoa(s.levels[row.ID]) || row.Target != strconv.Itoa(expected.target) ||
			row.Quantity != strconv.Itoa(expected.target-s.levels[row.ID]) || row.Cost != strconv.Itoa(expected.cost) {
			t.Fatalf("wallet %s reserve %s: got %+v, want remaining targets/costs %v", wallet, reserve, got.Rows, want)
		}
		spent += expected.cost
		delete(want, row.ID)
	}
	if len(want) != 0 || spent > budget || got.Spent != strconv.Itoa(spent) || exactPlanAmount(t, got.Souls).Cmp(souls) != 0 ||
		exactPlanAmount(t, got.Reserve).Cmp(floor) != 0 || exactPlanAmount(t, got.Remaining).Cmp(new(big.Rat).Sub(souls, big.NewRat(int64(spent), 1))) != 0 {
		t.Fatalf("wallet %s reserve %s: missing %v or incorrect ledger: %+v", wallet, reserve, want, got)
	}
}

// Isolate the allocation and residual-purchase rules that also serve larger
// budgets. The small Active refinement has its own distribution oracle below.
func guardedModel(save ancientSave, reserve string, beyond bool, mode BuildMode, ratio *big.Float) (Plan, error) {
	ctx := context.Background()
	wallet, _ := new(big.Rat).SetString(string(save.HeroSouls))
	price := guardedPrice(wallet)
	p, err := planAncientsBuildWithPrice(ctx, save, reserve, 0, beyond, mode, ratio, price)
	if err != nil {
		return p, err
	}
	return addProfitableMorgulis(ctx, save, p, price)
}

// Enumerate the Cartesian product of final levels, including no purchases.
// This uses absolute multipliers, independent integer range prices and no
// DP, production effect table, goal, price, budget or score helper.
func (s smallBuild) growth(levels map[int]int, remaining float64) float64 {
	damage := float64((5 + levels[19]) * (20 + 3*levels[15]) * (50 + levels[28]))
	damage *= 100 + 10*remaining + 11*float64(levels[16])
	gold := (20 + levels[8]) * (2 + levels[9]) * (10 + 3*levels[10])
	exponent := 857476.0 / 1e6
	if s.beyond {
		exponent = 819025.0 / 1e6
	}
	return damage * math.Exp(exponent*math.Log(float64(gold)))
}

func (s smallBuild) bestGrowth(wallet float64, budget, loss int) (float64, int) {
	levels := make(map[int]int)
	var ids []int
	for _, id := range []int{8, 9, 10, 15, 19, 28, 16} {
		if s.levels[id] != 0 {
			ids = append(ids, id)
		}
	}
	var best float64
	var bestSpend int
	var visit func(int, int)
	visit = func(i, spent int) {
		if i == len(ids) {
			score := s.growth(levels, wallet-float64(spent))
			if score > best || score == best && spent < bestSpend {
				best, bestSpend = score, spent
			}
			return
		}
		id := ids[i]
		old := s.levels[id]
		for target := old; ; target++ {
			cost := s.price(id, old, target, loss)
			if spent+cost > budget {
				break
			}
			levels[id] = target
			visit(i+1, spent+cost)
		}
	}
	visit(0, 0)
	return best, bestSpend
}

func TestActiveGrowthAgainstAllDistributions(t *testing.T) {
	for _, s := range []smallBuild{
		{levels: map[int]int{19: 1, 16: 1}},
		{levels: map[int]int{19: 5, 16: 9}},
		{levels: map[int]int{19: 2, 8: 1, 15: 1}},
		{levels: map[int]int{19: 1, 16: 1, 9: 1, 10: 1}, chor: 1},
		{levels: map[int]int{19: 1, 8: 2, 9: 1, 10: 1, 15: 1, 28: 1, 16: 3}, chor: 2, beyond: true},
	} {
		t.Run(fmt.Sprint(s), func(t *testing.T) {
			for wallet := 0; wallet <= 40; wallet++ {
				for _, reserve := range []string{"0", "25%"} {
					checkActiveGrowth(t, s, strconv.Itoa(wallet), reserve)
				}
			}
			for _, tc := range []struct{ wallet, reserve string }{
				{"0.023", "100%"}, {"8.4", "1.4"}, {"50", "100%"}, {"61", "0"}, {"72", "5.5"}, {"6", "1." + strings.Repeat("0", 120) + "1"},
			} {
				checkActiveGrowth(t, s, tc.wallet, tc.reserve)
			}
		})
	}
}

func checkActiveGrowth(t *testing.T, s smallBuild, wallet, reserve string) {
	t.Helper()
	souls, floor, budget, loss := smallFunds(t, wallet, reserve)
	w, _ := souls.Float64()
	want, wantSpend := s.bestGrowth(w, budget, loss)
	save := s.save(wallet)
	p, err := planAncients(context.Background(), save, reserve, 0, s.beyond)
	if err != nil {
		t.Fatalf("wallet %s reserve %s: %v", wallet, reserve, err)
	}
	levels := maps.Clone(s.levels)
	spent := 0
	for _, row := range p.Rows {
		q, e := strconv.Atoi(row.Quantity)
		old := s.levels[row.ID]
		if e != nil || q <= 0 || q > 512 || old == 0 {
			t.Fatalf("invalid quantity or Ancient: %+v", row)
		}
		cost := s.price(row.ID, old, old+q, loss)
		if levels[row.ID] != old || row.Current != strconv.Itoa(old) || row.Target != strconv.Itoa(old+q) || row.Cost != strconv.Itoa(cost) {
			t.Fatalf("invalid batch: %+v", row)
		}
		levels[row.ID] += q
		spent += cost
	}
	got := s.growth(levels, w-float64(spent))
	if math.Abs(got/want-1) > 1e-13 || spent != wantSpend || spent > budget || p.Spent != strconv.Itoa(spent) ||
		exactPlanAmount(t, p.Souls).Cmp(souls) != 0 || exactPlanAmount(t, p.Reserve).Cmp(floor) != 0 ||
		exactPlanAmount(t, p.Remaining).Cmp(new(big.Rat).Sub(souls, big.NewRat(int64(spent), 1))) != 0 {
		t.Fatalf("wallet %s reserve %s: score %.16g spend %d, want %.16g spend %d, plan %+v", wallet, reserve, got, spent, want, wantSpend, p)
	}
}

func TestActiveGrowthKeepsOtherPurchases(t *testing.T) {
	// At 91 souls the guarded model can afford the next Juggernaut
	// target. Its cost must come out of the optimizer's budget first.
	for _, tc := range []struct{ wallet, target, cost int }{{90, 4, 19}, {91, 5, 30}} {
		s := smallBuild{levels: map[int]int{19: 1, 16: 1}}
		save := s.save(strconv.Itoa(tc.wallet))
		save.Ancients.Ancients["29"] = ancientSaveEntry{Level: "1"}
		save.Ancients.Ancients["5"] = ancientSaveEntry{Level: "1"}
		p, err := planAncients(context.Background(), save, "0", 0, false)
		if err != nil {
			t.Fatal(err)
		}
		levels := maps.Clone(s.levels)
		found := false
		for _, row := range p.Rows {
			switch row.ID {
			case 29:
				found = row.Target == strconv.Itoa(tc.target) && row.Cost == strconv.Itoa(tc.cost)
			case 16, 19:
				levels[row.ID], _ = strconv.Atoi(row.Target)
			default:
				t.Fatal("unexpected purchase", row)
			}
		}
		left := tc.wallet - tc.cost
		want, spend := s.bestGrowth(float64(left), left, 1)
		if !found || p.Spent != strconv.Itoa(tc.cost+spend) || s.growth(levels, float64(left-spend)) != want {
			t.Fatal("incorrect allocation around Juggernaut threshold", p)
		}
	}
}

func TestActiveGrowthSearchLimits(t *testing.T) {
	s := smallBuild{levels: map[int]int{19: 1, 16: 1, 8: 1}}
	checkActiveGrowth(t, s, "256", "0")
	for _, tc := range []struct{ wallet, chor int }{{257, 0}, {256, 14}} {
		save := smallAllocationSave(tc.wallet, tc.chor, true)
		got, err := planAncients(context.Background(), save, "0", 0, false)
		want, modelErr := guardedModel(save, "0", false, ActiveBuild, nil)
		if err != nil || modelErr != nil || !slices.Equal(got.Rows, want.Rows) {
			t.Fatal("expected model outside small domain", tc, got, err, modelErr)
		}
	}
}
