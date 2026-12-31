package bot

import (
	"context"
	"errors"
	"io"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/planfile"
)

func previewTranscension(ctx context.Context, savePath, output string, stdout io.Writer) error {
	preview, err := readTranscensionPreview(ctx, savePath)
	if err != nil {
		return err
	}
	return planfile.WritePreview(ctx, preview, output, stdout, savePath)
}

func readTranscensionPreview(ctx context.Context, savePath string) (ancientcalc.TranscensionPreview, error) {
	exported, err := planfile.ReadSave(savePath)
	if err != nil {
		return ancientcalc.TranscensionPreview{}, err
	}
	return ancientcalc.PreviewTranscension(ctx, exported)
}

func previewOutsiders(ctx context.Context, savePath, screenshotPath, output string, stdout io.Writer) error {
	preview, err := readTranscensionPreview(ctx, savePath)
	if err != nil {
		return err
	}
	screen, err := planfile.ReadScreenshot(screenshotPath)
	if err != nil {
		return err
	}
	c, err := recognizedGame(screen)
	if err != nil {
		return err
	}
	if !c.outsiders {
		return errors.New("screenshot is not a supported active Outsiders tab")
	}
	ui, err := readOutsiderObservation(ctx, gameFrame{image: screen, context: c})
	if err != nil {
		return err
	}
	advice := reconcileOutsiders(ctx, ui, &preview)
	return planfile.WritePreview(ctx, advice, output, stdout, savePath, screenshotPath)
}
