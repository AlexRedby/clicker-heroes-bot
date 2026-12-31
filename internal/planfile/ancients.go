// Package planfile reads bounded inputs and writes the bot's offline and runtime reports.
// It has no dependency on screen capture, OCR or input controllers.
package planfile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
)

// Ancients combines the purchase calculation with advisory previews for the same save.
// Only Plan is needed by the purchase controller. The input path is never serialized.
type Ancients struct {
	ancientcalc.Plan
	SaveHash          string                           `json:"saveHash"`
	CreatedAt         time.Time                        `json:"createdAt"`
	Gilds             *ancientcalc.GildPlan            `json:"gilds,omitempty"`
	GildError         string                           `json:"gildError,omitempty"`
	Transcension      *ancientcalc.TranscensionPreview `json:"transcension,omitempty"`
	TranscensionError string                           `json:"transcensionError,omitempty"`

	source string
}

type AncientOptions struct {
	Reserve   string
	SkillRate float64
	Beyond8k  bool
}

func (o AncientOptions) Validate() error {
	if _, err := ancientcalc.Value(strings.TrimSuffix(o.Reserve, "%")); err != nil {
		return fmt.Errorf("soul reserve: %w", err)
	}
	if !(o.SkillRate >= 0 && o.SkillRate <= 1) {
		return errors.New("-ancient-skill-rate must be between 0 and 1")
	}
	return nil
}

// Read handles an explicit save. The live export worker has already read and
// decoded the file, so it calls Calculate with its own deadline instead.
func (o AncientOptions) Read(ctx context.Context, path string) (Ancients, error) {
	if err := ctx.Err(); err != nil {
		return Ancients{}, err
	}
	if err := o.Validate(); err != nil {
		return Ancients{}, err
	}
	invalid := errors.New("exported save must be a nonempty regular file no larger than 4 MiB")
	data, err := readBoundedInput(path, ancientcalc.MaxSaveInput, invalid)
	if err != nil {
		if err != invalid {
			err = fmt.Errorf("read exported save: %w", err)
		}
		return Ancients{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return o.Calculate(ctx, ancientcalc.DecodeSave(ctx, data), path, nil)
}

// Calculate reuses a Transcension preview only for the same decoded save.
func (o AncientOptions) Calculate(ctx context.Context, save *ancientcalc.DecodedSave, path string, preview *ancientcalc.TranscensionPreview) (Ancients, error) {
	var plan Ancients
	var err error
	plan.Plan, err = save.Calculate(ctx, o.Reserve, o.SkillRate, o.Beyond8k)
	if err != nil {
		return plan, fmt.Errorf("Ancient calculator: %w", err)
	}
	// A gild transfer needs a refreshed wallet after Ancient spending.
	// Its preview here uses the original save and has no effect on the allocation.
	gilds, err := save.CalculateGilds(ctx, o.Reserve)
	if ctx.Err() != nil {
		return plan, ctx.Err()
	}
	if err != nil {
		// Missing optional metadata leaves the purchase plan usable.
		plan.GildError = err.Error()
	} else {
		plan.Gilds = &gilds
	}
	if preview != nil && preview.SaveHash == save.SaveHash() {
		plan.Transcension = preview
	} else {
		prestige, err := save.PreviewTranscension(ctx)
		if ctx.Err() != nil {
			return plan, ctx.Err()
		}
		if err != nil {
			plan.TranscensionError = err.Error()
		} else {
			plan.Transcension = &prestige
		}
	}

	plan.SaveHash = save.SaveHash()
	plan.CreatedAt = time.Now().UTC()
	plan.source = path
	return plan, nil
}

// Write protects the save behind this plan as well as the run's original inputs.
func (plan Ancients) Write(ctx context.Context, path string, stdout io.Writer, protected ...string) error {
	data, err := encodeJSON(ctx, plan)
	if err != nil {
		return err
	}
	output := outputFile{path: path, inputs: append([]string{plan.source}, protected...), allowMissing: true}
	if err := output.write(ctx, data); err != nil {
		return err
	}
	if stdout == nil {
		return nil
	}
	fmt.Fprintf(stdout, "Ancient plan: %d purchases, %s Hero Souls spent, %s remaining\n", len(plan.Rows), plan.Spent, plan.Remaining)
	for _, a := range plan.Rows {
		fmt.Fprintf(stdout, "%s: %s -> %s (+%s), cost %s Hero Souls\n", a.Name, a.Current, a.Target, a.Quantity, a.Cost)
	}
	if plan.Gilds != nil {
		g := plan.Gilds
		fmt.Fprintf(stdout, "Gild redistribution preview: %d gilds to %s, cost %s Hero Souls\n", g.MoveGilds, g.Target.Name, g.Cost)
		if len(g.Reasons) > 0 {
			fmt.Fprintln(stdout, "Gild redistribution blocked:", strings.Join(g.Reasons, "; "))
		}
	} else if plan.GildError != "" {
		fmt.Fprintln(stdout, "Gild redistribution preview unavailable:", plan.GildError)
	}
	if plan.Transcension != nil {
		p := plan.Transcension
		fmt.Fprintf(stdout, "Transcension preview: recommendation=%s, Ancient Souls=%d; informational only\n", p.Recommendation, p.AncientSouls)
	} else if plan.TranscensionError != "" {
		fmt.Fprintln(stdout, "Transcension preview unavailable:", plan.TranscensionError)
	}
	fmt.Fprintln(stdout, "saved", path)
	return nil
}
