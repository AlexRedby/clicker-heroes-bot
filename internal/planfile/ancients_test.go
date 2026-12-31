package planfile_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/planfile"
)

func copyAncientSave(t *testing.T, name string) (string, []byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "ancientcalc", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path, data
}

func TestAncientPlanExport(t *testing.T) {
	ctx := t.Context()
	path, data := copyAncientSave(t, "ancient-save.txt")
	options := planfile.AncientOptions{Reserve: "1%", SkillRate: 1}
	plan, err := options.Read(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Owned) != 26 || len(plan.Rows) != 22 || plan.Ascensions != 93 || plan.SaveHash == "" {
		t.Fatalf("unexpected Ancient allocation: owned=%d purchases=%d ascensions=%d hash=%q", len(plan.Owned), len(plan.Rows), plan.Ascensions, plan.SaveHash)
	}
	for _, row := range plan.Rows {
		if quantity, err := ancientcalc.InputQuantity(row.Quantity); err != nil || len(quantity) > 24 {
			t.Fatalf("unusable quantity %q: %v", row.Quantity, err)
		}
	}
	calculated, err := options.Calculate(ctx, ancientcalc.DecodeSave(ctx, data), path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if plan.CreatedAt.IsZero() || plan.CreatedAt.Location() != time.UTC || calculated.CreatedAt.IsZero() || calculated.CreatedAt.Location() != time.UTC {
		t.Fatalf("expected UTC creation times, got %v and %v", plan.CreatedAt, calculated.CreatedAt)
	}
	calculated.CreatedAt = plan.CreatedAt
	if !reflect.DeepEqual(plan, calculated) {
		t.Fatal("Read and Calculate produced different plans for the same save")
	}
	if err := plan.Write(ctx, path, io.Discard); err == nil {
		t.Fatal("plan could overwrite the source save")
	}
	if saved, err := os.ReadFile(path); err != nil || !bytes.Equal(saved, data) {
		t.Fatalf("source save changed: %v", err)
	}

	output := filepath.Join(t.TempDir(), "plan.json")
	if err := plan.Write(ctx, output, io.Discard); err != nil {
		t.Fatal(err)
	}
	encoded, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"souls", "rows", "saveHash", "createdAt", "gildError", "transcensionError"} {
		if _, ok := fields[key]; !ok {
			t.Errorf("missing top-level field %q", key)
		}
	}
	if bytes.Contains(encoded, []byte(filepath.Base(path))) {
		t.Fatal("plan JSON exposes the source path")
	}
}

func TestAncientPlanReusesOnlyMatchingTranscensionPreview(t *testing.T) {
	ctx := t.Context()
	path, data := copyAncientSave(t, "prestige-save.txt")
	save := ancientcalc.DecodeSave(ctx, data)
	want, err := save.PreviewTranscension(ctx)
	if err != nil {
		t.Fatal(err)
	}
	options := planfile.AncientOptions{Reserve: "1%", SkillRate: 1}
	matching := want
	plan, err := options.Calculate(ctx, save, path, &matching)
	if err != nil || plan.Transcension != &matching || plan.TranscensionError != "" {
		t.Fatalf("same-save preview was not reused: %v", err)
	}
	foreign := matching
	foreign.SaveHash = "another-save"
	plan, err = options.Calculate(ctx, save, path, &foreign)
	if err != nil || !reflect.DeepEqual(plan.Transcension, &want) || plan.TranscensionError != "" {
		t.Fatalf("foreign preview was not replaced with the current save's preview: %v", err)
	}
}

func TestAncientPlanCancellation(t *testing.T) {
	path, data := copyAncientSave(t, "ancient-save.txt")
	save := ancientcalc.DecodeSave(t.Context(), data)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	options := planfile.AncientOptions{Reserve: "1%", SkillRate: 1}
	if _, err := options.Read(ctx, path); !errors.Is(err, context.Canceled) {
		t.Errorf("Read cancellation error = %v", err)
	}
	if _, err := options.Calculate(ctx, save, path, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("Calculate cancellation error = %v", err)
	}
	output := filepath.Join(t.TempDir(), "plan.json")
	if err := (planfile.Ancients{}).Write(ctx, output, io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("Write cancellation error = %v", err)
	}
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled Write created output: %v", err)
	}
}
