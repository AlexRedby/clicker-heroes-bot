package ancientcalc

import (
	"math/big"
	"strings"
	"testing"
)

func TestAncientPowerGoalIntegerBoundary(t *testing.T) {
	for _, tc := range []struct{ name, base, alpha, ceiling string }{
		{"Juggernaut", "243", "1", "81"},
		{"Juggernaut", "1024", "1", "256"},
		{"Juggernaut", "3125", "1", "625"},
		{"Solomon", "243", "1", "81"},
		{"Solomon", "7776", "32", "324"},
		{"Solomon", "243", "243", "9"},
		{"Juggernaut", "242.99999999999999999999999999999999999999999999999999", "1", "81"},
		{"Juggernaut", "243.00000000000000000000000000000000000000000000000001", "1", "82"},
	} {
		t.Run(tc.name+"/"+tc.base+"/"+tc.alpha, func(t *testing.T) {
			goal := ancientGoal(tc.name, aConst(tc.base), aConst("1"), aConst(tc.alpha), aConst("1"), false)
			if got := aString(aRound(goal, true)); got != tc.ceiling {
				t.Fatalf("ceil(goal) = %s, want %s", got, tc.ceiling)
			}
		})
	}
}

func TestAncientLog2GoalIntegerBoundary(t *testing.T) {
	boundary := new(big.Int).Lsh(big.NewInt(1), 55)
	for _, name := range []string{"Atman", "Kumawakamaru"} {
		for _, delta := range []int64{-1, 0, 1} {
			base := aNew().SetInt(new(big.Int).Add(boundary, big.NewInt(delta)))
			goal := ancientGoal(name, base, aConst("1"), aConst("0"), aConst("1"), false)
			want := "55"
			if delta > 0 {
				want = "56"
			}
			if got := aString(aRound(goal, true)); got != want {
				t.Fatalf("%s base=%s: ceil(goal) = %s, want %s", name, aString(base), got, want)
			}
		}
	}
}

func TestHybridRatioGoalIntegerBoundary(t *testing.T) {
	for _, tc := range []struct{ name, ratio, ceiling string }{
		{"Fragsworth", "0.3", "30"},
		{"Bhaal", "0.6", "60"},
		{"Juggernaut", "2.43", "81"},
		{"Fragsworth", "0.2999999999999999999999999999999999999999", "30"},
		{"Fragsworth", "0.3000000000000000000000000000000000000001", "31"},
		// The supplied ratio must retain significant digits beyond aString's
		// display precision, even when those digits cross an integer goal.
		{"Fragsworth", "0.3" + strings.Repeat("0", 104) + "1", "31"},
	} {
		t.Run(tc.name+"/"+tc.ratio, func(t *testing.T) {
			goal := hybridAncientGoal(tc.name, aConst("100"), aConst("1"), aConst("1"), aConst("1"), aConst(tc.ratio), false)
			if got := aString(aRound(goal, true)); got != tc.ceiling {
				t.Fatalf("ceil(goal) = %s, want %s", got, tc.ceiling)
			}
		})
	}
}

func TestHybridNogardnitGoalIntegerBoundary(t *testing.T) {
	for _, tc := range []struct {
		factor, denominator int64
		beyond8k            bool
	}{
		{463, 500, false}, // 0.926 * (500 * 463^4) = 463^5.
		{181, 200, true},  // 0.905 * (200 * 181^4) = 181^5.
	} {
		want := new(big.Int).Exp(big.NewInt(tc.factor), big.NewInt(4), nil)
		base := aNew().SetInt(new(big.Int).Mul(want, big.NewInt(tc.denominator)))
		goal := hybridAncientGoal("Nogardnit", base, aConst("1"), aConst("1"), aConst("1"), aConst("0.5"), tc.beyond8k)
		if aRound(goal, true).Cmp(aNew().SetInt(want)) != 0 {
			t.Fatalf("beyond8k=%t: ceil(goal) = %s, want %s", tc.beyond8k, aString(aRound(goal, true)), want)
		}
	}
}
