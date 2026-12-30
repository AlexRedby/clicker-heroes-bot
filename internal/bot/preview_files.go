package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"io"
	"os"
	"path/filepath"

	"clicker-heroes-bot/internal/ancientcalc"
)

// Check the path before open so a named pipe cannot block command setup.
// Validate the actual file again. A zero limit is for a streaming reader.
func openRegularInput(path string, limit int64, invalid error) (*os.File, error) {
	if info, err := os.Stat(path); err == nil && !info.Mode().IsRegular() {
		return nil, invalid
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil && (!info.Mode().IsRegular() || limit > 0 && (info.Size() == 0 || info.Size() > limit)) {
		err = invalid
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func readBoundedInput(path string, limit int64, invalid error) ([]byte, error) {
	file, err := openRegularInput(path, limit, invalid)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || int64(len(data)) > limit {
		return nil, invalid
	}
	return data, nil
}

func readPreviewSave(savePath string) ([]byte, error) {
	if savePath == "" {
		return nil, errors.New("-save is required")
	}
	return readBoundedInput(savePath, ancientcalc.MaxSaveInput, errors.New("save must be a nonempty regular file no larger than 4 MiB"))
}

func readPreviewScreenshot(path string) (image.Image, error) {
	data, err := readBoundedInput(path, 32<<20, errors.New("screenshot must be a nonempty regular file no larger than 32 MiB"))
	if err != nil {
		return nil, err
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if config.Width < 640 || config.Height < 360 || config.Width > 8192 || config.Height > 8192 || config.Width*config.Height > 16<<20 {
		return nil, errors.New("unsupported screenshot dimensions")
	}
	screen, _, err := image.Decode(bytes.NewReader(data))
	return screen, err
}

// Resolve both names and compare file identity for relative paths, symlinks
// and hard links. A new output is valid even when it does not exist yet.
func outputAliases(output, input string) (bool, error) {
	target, err := filepath.Abs(output)
	if err != nil {
		return false, err
	}
	source, err := filepath.Abs(input)
	if err != nil {
		return false, err
	}
	if target == source {
		return true, nil
	}
	// Stat the names used for I/O. Cleaning ".." across a symlink can
	// otherwise point at a different file.
	info, err := os.Stat(input)
	if err != nil {
		return false, err
	}
	out, err := os.Stat(output)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(info, out), nil
}

func writeReadOnlyPreview(ctx context.Context, preview any, output string, stdout io.Writer, inputs []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(preview, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if output == "" {
		if stdout == nil {
			return errors.New("preview output writer is required")
		}
		_, err = stdout.Write(data)
		return err
	}
	target, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	for _, input := range inputs {
		same, err := outputAliases(target, input)
		if err != nil {
			return err
		}
		if same {
			return errors.New("preview output must not overwrite an input file")
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return err
	}
	return os.WriteFile(target, data, 0644)
}
