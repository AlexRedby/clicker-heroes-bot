package planfile

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"

	"clicker-heroes-bot/internal/achievementgoal"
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

func ReadSave(savePath string) ([]byte, error) {
	if savePath == "" {
		return nil, errors.New("-save is required")
	}
	return readBoundedInput(savePath, ancientcalc.MaxSaveInput, errors.New("save must be a nonempty regular file no larger than 4 MiB"))
}

func ReadScreenshot(path string) (image.Image, error) {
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

func ReadGoals(path string) (achievementgoal.State, error) {
	data, err := readBoundedInput(path, 32<<10, errors.New("achievement state must be a nonempty regular file no larger than 32 KiB"))
	if err != nil {
		return achievementgoal.State{}, err
	}
	return achievementgoal.ParseState(data)
}

// OpenLog streams the Steam log. Unlike bounded inputs it can be empty or
// continue growing while it is being read.
func OpenLog(path string) (*os.File, error) {
	return openRegularInput(path, 0, errors.New("-timelapse-log requires a regular file"))
}
