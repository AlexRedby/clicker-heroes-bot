package planfile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"clicker-heroes-bot/internal/rubybudget"
)

type outputFile struct {
	path         string
	inputs       []string
	allowMissing bool
}

// Inspect the names exactly as opened. Cleaning ".." across a symlink can
// select a different save or even change where the report will be written.
func (f outputFile) check() error {
	if err := rubybudget.CheckOutput(f.path); err != nil {
		return err
	}
	out, err := os.Stat(f.path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, input := range f.inputs {
		if input == "" {
			continue
		}
		source, err := os.Stat(input)
		if err != nil && (!f.allowMissing || !os.IsNotExist(err)) {
			return err
		}
		if source != nil {
			// A new output can have the same cleaned spelling as an
			// existing input in a different directory reached via a link.
			if out == nil || !os.SameFile(source, out) {
				continue
			}
		} else {
			// Keep the name of a removed export reserved.
			target, err := filepath.Abs(f.path)
			if err != nil {
				return err
			}
			original, err := filepath.Abs(input)
			if err != nil {
				return err
			}
			if target != original {
				continue
			}
		}
		return errors.New("plan output must not overwrite an input file")
	}
	return nil
}

// CheckAncientOutput checks only input collisions before native startup.
// Quest-only runs also read exports, but never need to write an Ancient plan.
func CheckAncientOutput(path string, inputs ...string) error {
	return (outputFile{path: path, inputs: inputs, allowMissing: true}).check()
}

func encodeJSON(ctx context.Context, value any) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), ctx.Err()
}

// WritePreview writes one indented JSON value, either to stdout or to a
// separate file. Unlike generated exports, all preview inputs must still exist.
func WritePreview(ctx context.Context, value any, path string, stdout io.Writer, inputs ...string) error {
	data, err := encodeJSON(ctx, value)
	if err != nil {
		return err
	}
	if path != "" {
		return (outputFile{path: path, inputs: inputs}).write(ctx, data)
	}
	if stdout == nil {
		return errors.New("preview output writer is required")
	}
	n, err := stdout.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

func (f outputFile) write(ctx context.Context, data []byte) error {
	if f.path == "" {
		return errors.New("plan output path is required")
	}
	if err := rubybudget.CheckOutput(f.path); err != nil {
		return err
	}
	// Creating the parent can make an alias such as new/../save resolvable.
	// Use Split to preserve symlinks, then check the final file identity.
	if dir, _ := filepath.Split(f.path); dir != "" {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("create report directory: %w", err)
		}
	}
	if err := f.check(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.WriteFile(f.path, data, 0644)
}
