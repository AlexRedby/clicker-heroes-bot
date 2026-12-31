package bot

import (
	"flag"
	"image"
	"io"
	"testing"
	"time"

	"clicker-heroes-bot/internal/ocr"
)

func parseTestCommand(args ...string) (command, error) {
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	return parseCommand(flags, args)
}

func TestParseCommandCoordinates(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		monster bool
		point   image.Point
		wantErr bool
	}{
		{"run without coordinates", []string{"-mode", "run"}, false, image.Point{}, false},
		{"run at origin", []string{"-mode", "run", "-x", "0", "-y", "0"}, true, image.Point{}, false},
		{"run at point", []string{"-mode", "run", "-x", "12", "-y", "-3"}, true, image.Pt(12, -3), false},
		{"run with x only", []string{"-mode", "run", "-x", "0"}, false, image.Point{}, true},
		{"run with y only", []string{"-mode", "run", "-y", "0"}, false, image.Point{}, true},
		{"click without coordinates", []string{"-mode", "click"}, false, image.Point{}, true},
		{"click with x only", []string{"-mode", "click", "-x", "0"}, false, image.Point{}, true},
		{"click at origin", []string{"-mode", "click", "-x", "0", "-y", "0"}, false, image.Point{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd, err := parseTestCommand(tc.args...)
			if (err != nil) != tc.wantErr {
				t.Fatalf("parseCommand() error = %v, want error %v", err, tc.wantErr)
			}
			if err == nil && (cmd.run.monster != tc.monster || cmd.run.monsterPoint != tc.point) {
				t.Errorf("monster = %v, point = %v, want %v, %v", cmd.run.monster, cmd.run.monsterPoint, tc.monster, tc.point)
			}
		})
	}
}

func TestParseCommandOutput(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"shot default", []string{"-mode", "shot"}, "artifacts/screenshot.png"},
		{"shot explicit", []string{"-mode", "shot", "-out", "shot.png"}, "shot.png"},
		{"achievements default", []string{"-mode", "achievements-plan"}, ""},
		{"achievements explicit", []string{"-mode", "achievements-plan", "-out", "plan.json"}, "plan.json"},
		{"timelapse default", []string{"-mode", "timelapse-plan"}, ""},
		{"timelapse explicit", []string{"-mode", "timelapse-plan", "-out", "plan.json"}, "plan.json"},
		{"transcension default", []string{"-mode", "transcension-plan"}, ""},
		{"transcension explicit", []string{"-mode", "transcension-plan", "-out", "plan.json"}, "plan.json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd, err := parseTestCommand(tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			if cmd.output != tc.want {
				t.Errorf("output = %q, want %q", cmd.output, tc.want)
			}
		})
	}
}

func TestParseCommandRejectsInvalidCombinations(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"unknown mode", []string{"-mode", "unknown"}},
		{"negative duration", []string{"-mode", "run", "-duration", "-1s"}},
		{"no OCR budget", []string{"-mode", "run", "-ocr-timeout", "0s"}},
		{"no Outsider OCR budget", []string{"-mode", "transcension-plan", "-screenshot", "outsiders.png", "-ocr-timeout", "0s"}},
		{"negative shop OCR budget", []string{"-mode", "timelapse-plan", "-screenshot", "shop.png", "-ocr-timeout", "-1s"}},
		{"conflicting inputs", []string{"-mode", "run", "-ancients-save", "save.txt", "-export-dir", "export"}},
		{"unknown flag", []string{"-unknown"}},
		{"windowed preview", []string{"-mode", "timelapse-plan", "-windowed"}},
		{"negative shot delay", []string{"-mode", "shot", "-delay", "-1s"}},
		{"negative click delay", []string{"-mode", "click", "-x", "0", "-y", "0", "-delay", "-1s"}},
		{"after save outside preview", []string{"-mode", "run", "-after-save", "later.txt"}},
		{"confirmation outside preview", []string{"-mode", "run", "-purchase-confirmation", "prompt.png"}},
		{"purchase result outside preview", []string{"-mode", "run", "-purchase-result", "result.png"}},
		{"log outside preview", []string{"-mode", "run", "-timelapse-log", "player.log"}},
		{"hours outside preview", []string{"-mode", "run", "-timelapse-hours", "8"}},
		{"active rate outside preview", []string{"-mode", "run", "-active-zones-per-hour", "1"}},
		{"negative active rate", []string{"-mode", "timelapse-plan", "-active-zones-per-hour", "-1"}},
		{"nonfinite active rate", []string{"-mode", "timelapse-plan", "-active-zones-per-hour", "NaN"}},
		{"goals outside supported modes", []string{"-mode", "shot", "-achievement-goals", "goals.json"}},
		{"screenshot outside supported modes", []string{"-mode", "run", "-screenshot", "shot.png"}},
		{"timelapse outside run", []string{"-mode", "shot", "-timelapse"}},
		{"ruby budget without timelapse", []string{"-mode", "run", "-ruby-budget", "1"}},
		{"ruby reserve without budget", []string{"-mode", "run", "-timelapse", "-ruby-reserve", "1"}},
		{"ruby cap exceeds budget", []string{"-mode", "run", "-timelapse", "-ruby-budget", "1", "-ruby-per-ascension", "2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseTestCommand(tc.args...); err == nil {
				t.Fatal("parseCommand() succeeded, want error")
			}
		})
	}
}

func TestParseCommandIsIndependent(t *testing.T) {
	originalFlags := flag.CommandLine
	first, err := parseTestCommand("-mode", "run", "-windowed", "-x", "0", "-y", "0", "-interval", "2s", "-ocr-timeout", "7s")
	if err != nil {
		t.Fatal(err)
	}
	if !first.run.windowed || !first.run.monster || first.run.clickInterval != 2*time.Second || first.ocrTimeout != 7*time.Second {
		t.Fatalf("first command has unexpected run options or OCR timeout: %+v", first)
	}
	if flag.CommandLine != originalFlags || ocrFor(t.Context()).Timeout != 0 {
		t.Fatal("parsing changed process defaults")
	}
	second, err := parseTestCommand("-mode", "run")
	if err != nil {
		t.Fatal(err)
	}
	if second.run.windowed || second.run.monster || second.run.clickInterval != 100*time.Millisecond || second.ocrTimeout != ocr.DefaultTimeout {
		t.Fatalf("second command inherited previous flags: %+v", second)
	}
}
