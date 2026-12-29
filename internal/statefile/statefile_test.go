package statefile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLockIsExclusiveAndPersistsAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.lock")
	for _, first := range []bool{true, false} {
		f, created, err := OpenLock(path)
		if err != nil {
			t.Fatal(err)
		}
		if created != first {
			t.Errorf("created = %v, want %v", created, first)
		}
		if other, _, err := OpenLock(path); !errors.Is(err, ErrLocked) {
			if other != nil {
				CloseLock(other)
			}
			t.Errorf("second lock returned %v", err)
		}
		if err := CloseLock(f); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCreatePreservesExistingState(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	f, err := Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("pending"); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if other, err := Create(path); !os.IsExist(err) {
		if other != nil {
			other.Close()
		}
		t.Fatalf("exclusive creation returned %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "pending" {
		t.Fatalf("existing state changed: %q, %v", got, err)
	}
}
