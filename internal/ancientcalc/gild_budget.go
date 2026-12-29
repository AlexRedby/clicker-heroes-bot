package ancientcalc

import (
	"context"
	"errors"
	"math/big"
)

// CalculateBuildAfterGildTransfer debits the exact saved transfer cost before
// allocation. Percentage reserves remain based on the original wallet, so the
// transfer cannot silently consume part of the user's protected capital.
// SaveHash identifies the original export; this is a hypothetical preview.
func CalculateBuildAfterGildTransfer(ctx context.Context, exported []byte, options BuildOptions, forecast TimelapseGildForecast) (BuildPlan, error) {
	return DecodeSave(ctx, exported).CalculateBuildAfterGildTransfer(ctx, options, forecast)
}

func (d *DecodedSave) CalculateBuildAfterGildTransfer(ctx context.Context, options BuildOptions, forecast TimelapseGildForecast) (BuildPlan, error) {
	if options.Reserve == "" {
		options.Reserve = "0"
	}
	p, err := d.CalculateTimelapseGilds(ctx, options.Reserve, forecast)
	if err != nil {
		return BuildPlan{}, err
	}
	remaining, ok := new(big.Rat).SetString(p.Remaining)
	reserve, reserveOK := new(big.Rat).SetString(p.Reserve)
	if !ok || !reserveOK || remaining.Sign() < 0 || remaining.Cmp(reserve) < 0 {
		return BuildPlan{}, errors.New("transfer would exceed the wallet or protected reserve")
	}
	options.Reserve = p.Reserve
	return d.calculateBuild(ctx, options, p.Remaining)
}
