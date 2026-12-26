package bot

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/go-vgo/robotgo"
)

// RobotGo can wait forever for a ScreenCaptureKit completion handler. Keep
// that call in a disposable process of this executable, reused across frames.
// Only the pipeline owns the pipes. One request is outstanding at a time.
const (
	displayWorkerArg = "--internal-display-capture"
	displayTimeout   = 3 * time.Second
	maxDisplayBytes  = 256 << 20
)

type displayCapture struct {
	cmd      *exec.Cmd
	requests io.WriteCloser
	frames   io.ReadCloser
}

type displayRequest struct{ Display, Width, Height uint32 }
type displayFrame struct{ Width, Height, Stride uint32 }

func (f displayFrame) size() (int, error) {
	n := uint64(f.Stride) * uint64(f.Height)
	if f.Width == 0 || f.Height == 0 || uint64(f.Width)*4 > uint64(f.Stride) || n > maxDisplayBytes {
		return 0, fmt.Errorf("invalid captured display dimensions %dx%d (stride %d)", f.Width, f.Height, f.Stride)
	}
	return int(n), nil
}

func runDisplayWorker() bool {
	if len(os.Args) != 2 || os.Args[1] != displayWorkerArg {
		return false
	}
	err := serveDisplay(os.Stdin, os.Stdout, robotgo.CaptureImg)
	if err != nil {
		fmt.Fprintln(os.Stderr, "display capture:", err)
		os.Exit(1)
	}
	return true
}

// Frames never go to disk. Preserve the backing pixel dimensions and any
// row padding returned by RobotGo for scaled Retina displays.
func serveDisplay(in io.Reader, out io.Writer, capture func(...int) (image.Image, error)) error {
	for {
		var req displayRequest
		if err := binary.Read(in, binary.LittleEndian, &req); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		var args []int
		if req != (displayRequest{}) {
			if req.Width == 0 || req.Height == 0 || req.Width > 32768 || req.Height > 32768 {
				return errors.New("invalid display request")
			}
			args = []int{0, 0, int(req.Width), int(req.Height), int(req.Display)}
		}
		// If the parent exits abruptly during the native call, its closed
		// pipe alone cannot interrupt ScreenCaptureKit.
		watchdog := time.AfterFunc(2*displayTimeout, func() { os.Exit(1) })
		img, err := capture(args...)
		watchdog.Stop()
		if err != nil {
			return err
		}
		rgba, ok := img.(*image.RGBA)
		if !ok || rgba == nil {
			return errors.New("no RGBA display image")
		}
		header := displayFrame{uint32(rgba.Rect.Dx()), uint32(rgba.Rect.Dy()), uint32(rgba.Stride)}
		if n, err := header.size(); err != nil || n != len(rgba.Pix) {
			return errors.New("invalid display pixel buffer")
		}
		if err := binary.Write(out, binary.LittleEndian, header); err != nil {
			return err
		}
		if _, err := out.Write(rgba.Pix); err != nil {
			return err
		}
	}
}

func (d *displayCapture) start(cmd *exec.Cmd) error {
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	d.cmd, d.requests, d.frames = cmd, in, out
	return nil
}

func (d *displayCapture) close() {
	if d.cmd == nil {
		return
	}
	d.cmd.Process.Kill()
	d.cmd.Wait()
	*d = displayCapture{}
}

func (d *displayCapture) read(ctx context.Context, scene nativeScene) (image.Image, error) {
	ctx, cancel := context.WithTimeout(ctx, displayTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if d.cmd == nil {
		path, err := os.Executable()
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(path, displayWorkerArg)
		cmd.Stderr = os.Stderr
		if err := d.start(cmd); err != nil {
			return nil, fmt.Errorf("start display capture: %w", err)
		}
	}
	// Capture the process, never the reusable session. Cancellation must
	// not reach a replacement worker or leave a partial frame in its pipe.
	process := d.cmd.Process
	stop := context.AfterFunc(ctx, func() { process.Kill() })
	req := displayRequest{uint32(scene.Display), uint32(scene.Desktop.Dx()), uint32(scene.Desktop.Dy())}
	img, err := d.exchange(req)
	stop()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if err != nil {
		d.close()
		return nil, fmt.Errorf("macOS display capture: %w", err)
	}
	return img, nil
}

func (d *displayCapture) exchange(req displayRequest) (*image.RGBA, error) {
	if err := binary.Write(d.requests, binary.LittleEndian, req); err != nil {
		return nil, err
	}
	var header displayFrame
	if err := binary.Read(d.frames, binary.LittleEndian, &header); err != nil {
		return nil, err
	}
	n, err := header.size()
	if err != nil {
		return nil, err
	}
	img := &image.RGBA{Pix: make([]byte, n), Stride: int(header.Stride), Rect: image.Rect(0, 0, int(header.Width), int(header.Height))}
	if _, err := io.ReadFull(d.frames, img.Pix); err != nil {
		return nil, err
	}
	return img, nil
}
