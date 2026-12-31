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

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/planfile"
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

	baseline, prepared, err := parse("-mode", "run", "-progression", "-export-dir", dir, "-save", path).prepareRun(t.Context(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if prepared != nil || baseline.ancientPlan != nil || baseline.outsiderBase == nil || math.IsInf(baseline.ascensionCapital, -1) {
		t.Fatal("read-only -save must supply a baseline without installing a batch")
	}
	if !baseline.heroes || baseline.export == nil || baseline.export.planOutput != out || baseline.export.reserve != "10%" {
		t.Fatal("lost progression or export settings")
	}
	startup, batch, err := parse("-mode", "run", "-ancients-save", path).prepareRun(t.Context(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if startup.ancientPlan != nil || batch == nil || batch.SaveHash != baseline.outsiderBase.SaveHash || startup.ascensionCapital != baseline.ascensionCapital || startup.outsiderBase != batch.Transcension {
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
	var plan planfile.Ancients
	if err := json.Unmarshal(data, &plan); err != nil {
		t.Fatal(err)
	}
	if plan.SaveHash != batch.SaveHash || !strings.Contains(stdout.String(), "Ancient plan:") {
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

func TestCommandAncientBatchUsesExplicitSource(t *testing.T) {
	dir := t.TempDir()
	path, out := filepath.Join(dir, "batch.txt"), filepath.Join(dir, "plan.json")
	save := testIntegratedGildSave(t, true)
	if err := os.WriteFile(path, save, 0600); err != nil {
		t.Fatal(err)
	}
	const baselinePath = "../ancientcalc/testdata/prestige-save.txt"
	baseline, err := readTranscensionPreview(t.Context(), baselinePath)
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := parseTestCommand("-mode", "run", "-save", baselinePath, "-ancients-save", path, "-ancient-plan-out", out)
	if err != nil {
		t.Fatal(err)
	}
	opts, report, err := cmd.prepareRun(t.Context(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if opts.ancientPlan != nil || report == nil || report.SaveHash != ancientcalc.DecodeSave(t.Context(), save).SaveHash() {
		t.Fatal("startup installed a batch early or used the wrong save")
	}
	if opts.outsiderBase == nil || opts.outsiderBase.SaveHash != baseline.SaveHash || report.SaveHash == baseline.SaveHash {
		t.Fatal("purchase data replaced advice from the read-only save")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if plan, err := cmd.export.writeAncientPlan(ctx, report, io.Discard); !errors.Is(err, context.Canceled) || plan != nil {
		t.Fatalf("interrupted startup released a purchase batch: %v", err)
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("interrupted startup wrote output: %v", err)
	}
}

func TestCommandRejectsPlanOverRunInputs(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "baseline.txt")
	other := filepath.Join(dir, "batch.txt")
	save := testIntegratedGildSave(t, true)
	for _, path := range []string{src, other} {
		if err := os.WriteFile(path, save, 0600); err != nil {
			t.Fatal(err)
		}
	}
	goals, _ := newAchievementSessionFixture(t)
	for _, tc := range []struct {
		name, input string
		args        []string
	}{
		{"batch source", other, []string{"-ancients-save", other}},
		{"read-only save", src, []string{"-ancients-save", other, "-save", src}},
		{"progression baseline", src, []string{"-progression", "-export-dir", dir, "-save", src}},
		{"achievement state", goals.path, []string{"-mercenaries", "-export-dir", dir, "-achievement-goals", goals.path}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(output string) {
				t.Helper()
				cmd, err := parseTestCommand(append([]string{"-mode", "run", "-ancient-plan-out", output}, tc.args...)...)
				if err != nil {
					t.Fatal(err)
				}
				if _, _, err := cmd.prepareRun(t.Context(), io.Discard); err == nil || !strings.Contains(err.Error(), "plan output") {
					t.Fatalf("plan output may overwrite %s: %v", tc.name, err)
				}
			}
			check(tc.input)
			alias := filepath.Join(t.TempDir(), "alias.json")
			if err := os.Link(tc.input, alias); err != nil {
				t.Skipf("hard links unavailable: %v", err)
			}
			check(alias)
		})
	}
}

func TestCommandQuestGoalsNeedNoAncientReport(t *testing.T) {
	goals, _ := newAchievementSessionFixture(t)
	dir := t.TempDir()
	for _, path := range []string{"", dir} {
		cmd, err := parseTestCommand("-mode", "run", "-mercenaries", "-achievement-goals", goals.path,
			"-export-dir", dir, "-ancient-plan-out", path)
		if err != nil {
			t.Fatal(err)
		}
		opts, report, err := cmd.prepareRun(t.Context(), io.Discard)
		if err != nil || report != nil || opts.achievements == nil || opts.ancientPlan != nil {
			t.Fatalf("quest-only run depended on Ancient output %q: %v", path, err)
		}
	}
}

func TestCommandProtectsRubyLedgerWithoutAllowance(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("artifacts", 0700); err != nil {
		t.Fatal(err)
	}
	check := func(path string) {
		t.Helper()
		if err := planfile.WritePreview(t.Context(), true, path, nil); err == nil || !strings.Contains(err.Error(), "ruby budget") {
			t.Fatalf("preview at %q: %v", path, err)
		}
		if err := (planfile.Ancients{}).Write(t.Context(), path, nil); err == nil || !strings.Contains(err.Error(), "ruby budget") {
			t.Fatalf("plan at %q: %v", path, err)
		}
		if err := writeScreenshot(path, []byte("screenshot")); err == nil || !strings.Contains(err.Error(), "ruby budget") {
			t.Fatalf("shot at %q: %v", path, err)
		}
	}
	if err := os.Symlink("new-report.json", "completed.link"); err == nil {
		if err := planfile.WritePreview(t.Context(), true, "completed.link", nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"ruby-budget.json", "ruby-budget.json.lock"} {
		target := filepath.Join("artifacts", name)
		check(target)
		check(filepath.Join(target, "report.json"))
		if err := os.Symlink("artifacts", name+".dir"); err == nil {
			check(filepath.Join(name+".dir", name, "report.json"))
		}
		if err := os.Symlink(target, name+".link"); err == nil {
			check(name + ".link")
		}
		if _, err := os.Stat(target); !os.IsNotExist(err) {
			t.Fatal("created a budget file", err)
		}
		if err := os.WriteFile(target, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
		check(target)
		alias := name + ".alias"
		if err := os.Link(target, alias); err == nil {
			check(alias)
		}
		if _, err := os.Lstat(name + ".link"); err == nil {
			check(name + ".link")
		}
		dir, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		t.Chdir("artifacts")
		check(name)
		check(filepath.Join(dir, target))
		t.Chdir(dir)
		if data, err := os.ReadFile(target); err != nil || string(data) != "original" {
			t.Fatal("changed the budget", err)
		}
		if err := planfile.WritePreview(t.Context(), true, filepath.Join("reports", name), nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCommandRechecksPlanOutputBeforeWrite(t *testing.T) {
	dir := t.TempDir()
	path, out := filepath.Join(dir, "baseline.txt"), filepath.Join(dir, "plan.json")
	save := testIntegratedGildSave(t, true)
	if err := os.WriteFile(path, save, 0600); err != nil {
		t.Fatal(err)
	}
	cmd, err := parseTestCommand("-mode", "run", "-export-dir", dir, "-save", path, "-ancient-plan-out", out)
	if err != nil {
		t.Fatal(err)
	}
	opts, _, err := cmd.prepareRun(t.Context(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	// A later export has a different source. Its destination has since
	// become an alias of the original read-only baseline.
	if err := os.Symlink(path, out); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	plan, err := opts.export.allocation().Calculate(t.Context(), ancientcalc.DecodeSave(t.Context(), save), filepath.Join(dir, "later.txt"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if batch, err := opts.export.writeAncientPlan(t.Context(), &plan, io.Discard); err == nil || batch != nil {
		t.Fatal("accepted a link to the original save after startup")
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, save) {
		t.Fatalf("plan output changed the baseline: %v", err)
	}
}
