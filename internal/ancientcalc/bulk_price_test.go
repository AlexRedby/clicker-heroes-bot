package ancientcalc

import (
	"context"
	"fmt"
	"io"
	"math"
	"math/big"
	"os"
	"strconv"
	"strings"
	"testing"
)

const steamBulkPricingBuild = "1.0e12-5684"

// Compare two local exports around ONE bulk purchase. The exports
// alone cannot distinguish multiple clicks on the same Ancient from one batch.
// Restrict the rounding probe to whole, unit-resolvable values (15-digit saves).
func checkBulkPrice(t *testing.T, before, after []byte) (string, error) {
	t.Helper()
	ctx := context.Background()
	b, err := ReadTranscensionState(ctx, before)
	if err != nil {
		return "", err
	}
	a, err := ReadTranscensionState(ctx, after)
	if err != nil {
		return "", err
	}
	if err := validateReceiptPair(ctx, b, a); err != nil {
		return "", err
	}
	if b.Build != "1.0e12-6144" && b.Build != steamBulkPricingBuild {
		return "", fmt.Errorf("unsupported bulk pricing build")
	}
	if b.Transcensions != a.Transcensions || b.Ascensions != a.Ascensions ||
		b.AscensionsThisTranscension != a.AscensionsThisTranscension || b.Transcendent != a.Transcendent ||
		b.AncientSouls != a.AncientSouls || b.AncientSoulsTotal != a.AncientSoulsTotal ||
		!equalStateLevels(b.Outsiders, a.Outsiders) || len(b.Ancients) != len(a.Ancients) {
		return "", fmt.Errorf("unrelated progression or roster change")
	}
	// The state reader already validated both exports and sorted owned rows
	// by definition. Read the per-Ancient investment entries from the same bytes.
	old, _ := decodeAncientSave(ctx, before)
	next, _ := decodeAncientSave(ctx, after)
	var from, to Level
	for i, row := range b.Ancients {
		id := strconv.Itoa(row.ID)
		if a.Ancients[i].ID != row.ID {
			return "", fmt.Errorf("Ancient ownership changed")
		}
		if equalStateNumber(row.Level, a.Ancients[i].Level) {
			if !equalStateNumber(string(old.Ancients.Ancients[id].SpentHeroSouls), string(next.Ancients.Ancients[id].SpentHeroSouls)) {
				return "", fmt.Errorf("unrelated or unknown Ancient investment")
			}
			continue
		}
		if from.ID != 0 || (row.ID != 3 && row.ID != 29) {
			return "", fmt.Errorf("expected only Solomon or Juggernaut to change")
		}
		from, to = row, a.Ancients[i]
	}
	if from.ID == 0 {
		return "", fmt.Errorf("no purchase observed")
	}
	key := strconv.Itoa(from.ID)
	amount := func(raw string) int64 {
		x, ok := new(big.Rat).SetString(raw)
		if !ok || !x.IsInt() || !x.Num().IsInt64() || x.Num().Int64() >= 1e15 {
			return -1
		}
		return x.Num().Int64()
	}
	start, end := amount(from.Level), amount(to.Level)
	wallet, remaining := amount(b.HeroSouls), amount(a.HeroSouls)
	invested := amount(string(old.Ancients.Ancients[key].SpentHeroSouls))
	total := amount(string(next.Ancients.Ancients[key].SpentHeroSouls))
	if min(start, end, wallet, remaining, invested, total) < 0 {
		return "", fmt.Errorf("missing or insufficiently precise integer evidence")
	}
	debit := wallet - remaining
	if end-start < 2 || debit <= 0 || debit != total-invested {
		return "", fmt.Errorf("expected a bulk increase and equal wallet and investment deltas")
	}
	price, err := guardedPrice(big.NewRat(wallet, 1))("polynomial1_5", aConst(from.Level), aConst(to.Level), ancientDiscount(old))
	if err != nil {
		return "", err
	}
	report := fmt.Sprintf("%s %s %s -> %s Chor=%s debit=%d guarded=%s", b.Build, from.Name, from.Level, to.Level, b.Outsiders[1].Level, debit, aString(price))
	if price.Cmp(aNew().SetInt64(debit)) < 0 {
		return report, fmt.Errorf("observed debit exceeds the purchase budget")
	}
	if b.Build == steamBulkPricingBuild {
		// Only this Juggernaut batch has a measured Steam wallet debit.
		if from.ID == 29 && start == 157 && end == 167 && equalStateNumber(b.Outsiders[1].Level, "7") {
			const measured = 14468
			report += fmt.Sprintf(" reference=%d", measured)
			if debit != measured {
				return report, fmt.Errorf("debit differs from the observed Steam bulk price")
			}
			return report, nil
		}
		return report + " (budget only, no Steam reference)", nil
	}
	// Only compare a unit-resolvable, matching 6144 vector. The guard
	// includes a wallet allowance and is not the expected amount billed.
	for _, v := range clientPriceVectors(t, "polynomial", 80) {
		if v.Collapsed || v.Exponent >= 15 || v.Chor != b.Outsiders[1].Level || !equalStateNumber(v.Current, from.Level) || !equalStateNumber(v.Target, to.Level) {
			continue
		}
		want := int64(math.Round(v.Mantissa * math.Pow10(v.Exponent)))
		report += fmt.Sprintf(" reference=%d", want)
		if debit != want {
			return report, fmt.Errorf("debit differs from the 6144 bulk price")
		}
		return report, nil
	}
	return report + " (budget only, no matching reference)", nil
}

// Set ANCIENT_BEFORE and ANCIENT_AFTER to absolute local paths and run
// go test ./internal/ancientcalc -run '^TestLocalAncientBulkPrice$' -v -count=1
func TestLocalAncientBulkPrice(t *testing.T) {
	before, after := os.Getenv("ANCIENT_BEFORE"), os.Getenv("ANCIENT_AFTER")
	if before == "" && after == "" {
		t.Skip("no local before/after exports supplied")
	}
	read := func(path string) []byte {
		t.Helper()
		f, err := os.Open(path)
		if err != nil {
			t.Fatal("cannot open local price evidence")
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, MaxSaveInput+1))
		if err != nil {
			t.Fatal("cannot read local price evidence")
		}
		return data
	}
	report, err := checkBulkPrice(t, read(before), read(after))
	t.Log(report)
	if err != nil {
		t.Fatal(err)
	}
}

func TestAncientBulkPriceEvidence(t *testing.T) {
	// Synthetic export pairs use the official 6144 polynomial vectors. At
	// Chor 6, 1 -> 5 costs ceil(27 * .95^6) = 20. Rounding each endpoint
	// difference separately would charge 22. These are not installed receipts.
	defs, err := transcensionDefinitions()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range defs {
		if (d.ID == 3 || d.ID == 29) && d.Formula != "polynomial1_5" {
			t.Fatal("unexpected bulk pricing formula", d)
		}
	}
	for _, id := range []string{"3", "29"} {
		debit := 20
		if id == "3" {
			debit = 27 // Solomon before Transcension, without Chor'gorloth.
		}
		export := func(level int, wallet any, spent int, change func(map[string]any)) []byte {
			return receiptFixture(t, false, func(s map[string]any) {
				if id == "3" {
					s["transcendent"], s["numberOfTranscensions"] = false, 0
					s["ancientSoulsTotal"], s["ancientSouls"] = 0, 0
					s["outsiders"] = map[string]any{"outsiders": map[string]any{}}
					s["stats"] = map[string]any{
						"currentAscension":    map[string]any{"id": s["numAscensionsThisTranscension"], "transcensionId": 0},
						"currentTranscension": map[string]any{"id": 0},
					}
				}
				s["heroSouls"] = wallet
				s["ancients"] = map[string]any{"ancients": map[string]any{
					id: map[string]any{"level": level, "spentHeroSouls": spent},
				}}
				if change != nil {
					change(s)
				}
			})
		}
		before := export(1, 100, 1, nil)
		after := func(change func(map[string]any)) []byte { return export(5, 100-debit, 1+debit, change) }
		if report, err := checkBulkPrice(t, before, after(nil)); err != nil {
			t.Fatal(report, err)
		}
		steamBuild := func(s map[string]any) { s["readPatchNumber"] = steamBulkPricingBuild }
		steamBefore := export(1, 100, 1, steamBuild)
		// A synthetic debit distinct from the 6144 reference but within the guard.
		steamAfter := export(5, 101-debit, debit, steamBuild)
		if report, err := checkBulkPrice(t, steamBefore, steamAfter); err != nil || !strings.HasSuffix(report, "(budget only, no Steam reference)") {
			t.Errorf("Ancient %s: %s (%v)", id, report, err)
		}
		if _, err := checkBulkPrice(t, steamBefore, export(6, 40, 61, steamBuild)); err == nil || err.Error() != "observed debit exceeds the purchase budget" {
			t.Errorf("Ancient %s: expected over-budget Steam debit rejection, got %v", id, err)
		}
		if _, err := checkBulkPrice(t, before, after(steamBuild)); err == nil {
			t.Errorf("Ancient %s accepted a mixed-build pair", id)
		}
		otherBuild := func(s map[string]any) { s["readPatchNumber"] = "1.0e12-9999" }
		if _, err := checkBulkPrice(t, export(1, 100, 1, otherBuild), after(otherBuild)); err == nil {
			t.Error("accepted a pair from an unsupported build")
		}
		if _, err := checkBulkPrice(t, export(1, "1e15", 1, nil), export(5, 1e15-int64(debit), 1+debit, nil)); err == nil {
			t.Error("accepted a balance without unit precision")
		}
		for name, candidate := range map[string][]byte{
			"wrong bulk price": export(5, 78, 23, nil),
			"mismatched debit": export(5, 99-debit, 1+debit, nil),
			"over budget":      export(6, 40, 61, nil),
			"single level":     export(2, 98, 3, nil),
			"unrelated purchase": after(func(s map[string]any) {
				s["ancients"].(map[string]any)["ancients"].(map[string]any)["19"] = map[string]any{"level": 1, "spentHeroSouls": 1}
			}),
			"changed profile": after(func(s map[string]any) { s["uniqueId"] = "other" }),
		} {
			if _, err := checkBulkPrice(t, before, candidate); err == nil {
				t.Errorf("Ancient %s accepted %s", id, name)
			}
		}
	}
}

func TestSteamJuggernautObservedBulkDebit(t *testing.T) {
	// This receipt observation applies only to this Steam build and state.
	// The synthetic exports contain the observed debit, not the original save.
	const debit = 14468
	export := func(level, wallet, spent int) []byte {
		return receiptFixture(t, false, func(s map[string]any) {
			s["readPatchNumber"] = steamBulkPricingBuild
			s["heroSouls"] = wallet
			s["ancients"] = map[string]any{"ancients": map[string]any{
				"29": map[string]any{"level": level, "spentHeroSouls": spent},
			}}
			chor := s["outsiders"].(map[string]any)["outsiders"].(map[string]any)["2"].(map[string]any)
			chor["level"], chor["spentAncientSouls"] = 7, 28
			s["ancientSoulsTotal"] = 317
		})
	}
	before, after := export(157, 100000, 100000), export(167, 100000-debit, 100000+debit)
	report, err := checkBulkPrice(t, before, after)
	if err != nil || !strings.Contains(report, "debit=14468") || !strings.Contains(report, "reference=14468") {
		t.Fatalf("observed receipt: %s (%v)", report, err)
	}
	// A smaller charge can pass the conservative budget check but still
	// disagree with the native receipt.
	if _, err := checkBulkPrice(t, before, export(167, 100000-debit+1, 100000+debit-1)); err == nil || !strings.Contains(err.Error(), "observed Steam bulk price") {
		t.Fatalf("missed divergent Steam receipt: %v", err)
	}
	discount := ancientDiscount(smallAllocationSave(0, 7, false))
	bulk, err := legacyAncientPrice("polynomial1_5", aConst("157"), aConst("167"), discount)
	if err != nil || bulk.Cmp(aNew().SetInt64(debit)) != 0 {
		t.Fatalf("bulk price %v, want %d (error %v)", bulk, debit, err)
	}
	var singles int64
	for level := 157; level < 167; level++ {
		price, err := legacyAncientPrice("polynomial1_5", aConst(strconv.Itoa(level)), aConst(strconv.Itoa(level+1)), discount)
		if err != nil {
			t.Fatal(err)
		}
		value, accuracy := price.Int64()
		if accuracy != big.Exact {
			t.Fatal("single price is not an integer")
		}
		singles += value
	}
	if singles != 14472 || singles == debit {
		t.Fatalf("sum of single-level prices = %d, want 14472, distinct from bulk debit %d", singles, debit)
	}
}

func TestSteamAncientPriceQuoteBounds(t *testing.T) {
	// Steam 5684 showed these Juggernaut quotes at level 157 with
	// Chor'gorloth at level 7. A preview is not a purchase receipt.
	const wallet = 4_000_000_000
	discount := ancientDiscount(smallAllocationSave(0, 7, false))
	price := guardedPrice(big.NewRat(wallet, 1))
	for _, quote := range []struct {
		target      string
		shown, unit int64
	}{
		{"158", 1387, 1},                    // LVL UP
		{"167", 14468, 1},                   // Shift x10
		{"257", 210_200, 100},               // Ctrl x100: 2.102e5
		{"1157", 12_640_000, 10_000},        // Z x1000: 1.264e7
		{"10157", 2_904_000_000, 1_000_000}, // Q x10000: 2.904e9
	} {
		from, to := aConst("157"), aConst(quote.target)
		nominal, err := legacyAncientPrice("polynomial1_5", from, to, discount)
		if err != nil {
			t.Fatal(err)
		}
		// Check only displayed digits for abbreviated prices.
		souls, accuracy := nominal.Int64()
		if accuracy != big.Exact || souls/quote.unit*quote.unit != quote.shown {
			t.Errorf("Steam quote to level %s: calculated %s, displayed %d at precision %d", quote.target, aString(nominal), quote.shown, quote.unit)
		}
		bound, err := price("polynomial1_5", from, to, discount)
		if err != nil {
			t.Fatal(err)
		}
		if bound.Cmp(nominal) < 0 {
			t.Errorf("Steam quote to level %s: budget %s is below nominal price %s", quote.target, aString(bound), aString(nominal))
		}
	}
}
