package rubybudget

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	interruptionPathEnv  = "CLICKER_HEROES_TEST_LEDGER_PATH"
	interruptionPhaseEnv = "CLICKER_HEROES_TEST_LEDGER_PHASE"
	interruptionReady    = "ledger replacement checkpoint\n"
	interruptionOldRun   = "0/1"
	interruptionNewRun   = "0/2"
)

func interruptionConfig(path string) Config {
	return Config{Path: path, ProfileID: "interruption-test", PerAscensionCap: 1}
}

func interruptionWallet(cfg Config, current string) Wallet {
	return Wallet{ProfileID: cfg.ProfileID, Current: current, Balance: 100, SaveHash: strings.Repeat("a", 64)}
}

func TestLedgerSurvivesProcessInterruption(t *testing.T) {
	if path := os.Getenv(interruptionPathEnv); path != "" {
		runInterruptedLedgerWriter(t, interruptionConfig(path), os.Getenv(interruptionPhaseEnv), func(l *Ledger) error {
			return l.Observe(interruptionWallet(l.cfg, interruptionNewRun))
		})
		return
	}

	for _, phase := range []struct {
		name, current string
	}{
		{"before-replacement", interruptionOldRun},
		{"after-replacement", interruptionNewRun},
	} {
		t.Run(phase.name, func(t *testing.T) {
			cfg := interruptionConfig(filepath.Join(t.TempDir(), "ruby.json"))
			ledger, err := Open(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer ledger.Close()
			if err := ledger.Observe(interruptionWallet(cfg, interruptionOldRun)); err != nil {
				t.Fatal(err)
			}
			if err := ledger.Close(); err != nil {
				t.Fatal(err)
			}

			interruptLedgerWriter(t, cfg, phase.name)

			reopened, err := Open(cfg)
			if err != nil {
				t.Fatalf("reopen after interrupting the lock holder: %v", err)
			}
			defer reopened.Close()
			got, err := reopened.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			want := Snapshot{
				Run:             OrdinaryRun{Start: interruptionOldRun, Current: phase.current},
				ProfileID:       cfg.ProfileID,
				PerAscensionCap: cfg.PerAscensionCap,
				Observed:        true, ObservedBalance: 100,
				SpentByAscension: map[string]uint64{},
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("reopened state: got %+v, want %+v", got, want)
			}
			if _, err := reopened.Reserve(testOrder(1, phase.current, 100)); !errors.Is(err, ErrNoFunds) {
				t.Fatalf("reserve with zero allowance: got %v, want %v", err, ErrNoFunds)
			}
		})
	}
}

func TestInterruptedQuickAscensionDebit(t *testing.T) {
	if !durabilityAvailable() {
		t.Skip("positive budgets unsupported on this platform")
	}
	config := func(path string) Config {
		return Config{Path: path, ProfileID: "profile-1", InitialAllowance: 600, PerAscensionCap: 500}
	}
	receipt := func(r Reservation) Receipt {
		proof := testReceipt(r)
		proof.After.Current = interruptionNewRun
		return proof
	}
	if path := os.Getenv(interruptionPathEnv); path != "" {
		runInterruptedLedgerWriter(t, config(path), os.Getenv(interruptionPhaseEnv), func(l *Ledger) error {
			s, err := l.Snapshot()
			if err != nil || s.Pending == nil {
				t.Fatal("missing pending order", err)
			}
			return l.ConfirmSpent(s.Pending.ID, receipt(*s.Pending))
		})
		return
	}
	for _, phase := range []string{"before-replacement", "after-replacement"} {
		t.Run(phase, func(t *testing.T) {
			cfg := config(filepath.Join(t.TempDir(), "ruby.json"))
			l, err := Open(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			bindFirst(t, l, 700)
			order := testOrder(500, interruptionOldRun, 700)
			order.Kind, order.Hours = QuickAscension, 0
			r, err := l.Reserve(order)
			if err != nil {
				t.Fatal(err)
			}
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			interruptLedgerWriter(t, cfg, phase)
			reopened, err := Open(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if phase == "before-replacement" {
				s, err := reopened.Snapshot()
				if err != nil || s.Pending == nil || *s.Pending != r || s.Spent != 0 || s.Run.Current != interruptionOldRun || s.ObservedBalance != 700 {
					t.Fatal("lost the pending debit before replacement", err)
				}
				if _, err := reopened.Reserve(order); !errors.Is(err, ErrPending) {
					t.Fatal("replayed the payment", err)
				}
				if err := reopened.ConfirmSpent(r.ID, receipt(r)); err != nil {
					t.Fatal(err)
				}
			}
			if err := reopened.ConfirmSpent(r.ID, receipt(r)); !errors.Is(err, ErrUnknownReservation) {
				t.Fatal("accepted duplicate receipt", err)
			}
			s, err := reopened.Snapshot()
			if err != nil || s.Pending != nil || s.Spent != 500 || s.ObservedBalance != 200 ||
				s.Run != (OrdinaryRun{Start: interruptionOldRun, Current: interruptionNewRun}) ||
				s.SpentByAscension[interruptionOldRun] != 500 || !errors.Is(s.Check(1, interruptionNewRun, 200), ErrCap) {
				t.Fatalf("partial settlement after reopening: %+v, %v", s, err)
			}
		})
	}
}

func interruptLedgerWriter(t *testing.T, cfg Config, phase string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^"+strings.Split(t.Name(), "/")[0]+"$", "-test.timeout=30s")
	cmd.Env = append(os.Environ(), interruptionPathEnv+"="+cfg.Path, interruptionPhaseEnv+"="+phase)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdout.Close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()

	output := bufio.NewReader(stdout)
	line, err := output.ReadString('\n')
	if err != nil || line != interruptionReady {
		rest, _ := io.ReadAll(output)
		t.Fatalf("writer did not reach replacement checkpoint (read: %v, context: %v): %s%s", err, ctx.Err(), line, rest)
	}
	if second, err := Open(cfg); !errors.Is(err, ErrLocked) {
		second.Close()
		t.Fatalf("open while the writer holds the lock: got %v, want %v", err, ErrLocked)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("kill ledger writer: %v", err)
	}
	var exitErr *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exitErr) || ctx.Err() != nil {
		t.Fatalf("wait for killed ledger writer (context: %v): %v", ctx.Err(), err)
	}
}

func runInterruptedLedgerWriter(t *testing.T, cfg Config, phase string, write func(*Ledger) error) {
	t.Helper()
	if phase != "before-replacement" && phase != "after-replacement" {
		t.Fatalf("unknown replacement checkpoint %q", phase)
	}
	ledger, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	replace := renameFile
	defer func() { renameFile = replace }()
	renameFile = func(source, destination string) error {
		if phase == "after-replacement" {
			if err := replace(source, destination); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprint(os.Stdout, interruptionReady); err != nil {
			return err
		}
		// Hold the ledger lock until killed. EOF also releases the child if
		// the parent exits unexpectedly.
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			return err
		}
		return errors.New("parent closed stdin before killing writer")
	}

	err = write(ledger)
	t.Fatalf("write returned before the writer was killed: %v", err)
}
