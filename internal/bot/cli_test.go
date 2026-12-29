package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandPlanSources(t *testing.T) {
	dir := t.TempDir()
	path, out := filepath.Join(dir, "save.txt"), filepath.Join(dir, "plan.json")
	save := testIntegratedGildSave(t, true)
	if err := os.WriteFile(path, save, 0600); err != nil {
		t.Fatal(err)
	}
	parse := func(args ...string) command {
		t.Helper()
		cmd, err := parseTestCommand(append(args, "-ancient-reserve", "10%", "-ancient-plan-out", out)...)
		if err != nil {
			t.Fatal(err)
		}
		return cmd
	}

	baseline, err := parse("-mode", "run", "-progression", "-export-dir", dir, "-save", path).runOptions(t.Context(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if baseline.ancientPlan != nil || baseline.outsiderBase == nil || math.IsInf(baseline.ascensionCapital, -1) {
		t.Fatal("read-only -save must supply a baseline without installing a batch")
	}
	if !baseline.heroes || baseline.export == nil || baseline.export.planOutput != out || baseline.export.reserve != "10%" {
		t.Fatal("lost progression or export settings")
	}
	batch, err := parse("-mode", "run", "-ancients-save", path).runOptions(t.Context(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if batch.ancientPlan == nil || batch.ancientPlan.SaveHash != baseline.outsiderBase.SaveHash || batch.ascensionCapital != baseline.ascensionCapital {
		t.Fatal("startup plan and baseline disagree about the same save")
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("run preparation wrote a plan: %v", err)
	}

	preview := parse("-mode", "ancients-plan", "-save", path)
	var stdout bytes.Buffer
	if err := preview.execute(t.Context(), &stdout); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var plan ancientPlan
	if err := json.Unmarshal(data, &plan); err != nil {
		t.Fatal(err)
	}
	if plan.SaveHash != batch.ancientPlan.SaveHash || !strings.Contains(stdout.String(), "Ancient plan:") {
		t.Fatal("preview did not write the requested plan and summary")
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, save) {
		t.Fatalf("command changed the source: %v", err)
	}
}

func TestCommandCanceledBeforePreview(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preview.json")
	cmd, err := parseTestCommand("-mode", "transcension-plan", "-save", "unused", "-out", path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := cmd.execute(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled preview tried to read a save: %v", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled preview created output: %v", err)
	}
}
