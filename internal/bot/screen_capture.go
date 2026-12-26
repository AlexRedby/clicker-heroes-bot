package bot

import (
	"context"
	"errors"
	"image"
	"time"

	"clicker-heroes-bot/internal/windowcapture"
)

const captureTimeout = 3 * time.Second

// Only the pipeline submits requests or closes this session. The reader owns
// native handles and cached geometry. A cancelled call can finish in C, but it
// cannot publish a result to another request or race a replacement reader.
type screenCapture struct {
	windowed, afterInput bool
	window               func() string
	epoch                uint64
	requests             chan captureRequest
	stopped, retiring    <-chan struct{}
}

type captureRequest struct {
	ctx        context.Context
	afterInput bool
	reply      chan captureResult
}

type captureResult struct {
	image image.Image
	err   error
}

// A cancelled OS call can still be inside a driver. Allow one independent
// replacement to recover from it, but never stack up abandoned readers.
func (s *screenCapture) waitForSlot(ctx context.Context) error {
	if s.stopped == nil {
		return nil
	}
	select {
	case <-s.stopped:
		return nil
	default:
	}
	if s.retiring != nil {
		select {
		case <-s.stopped:
			return nil
		case <-s.retiring:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.retiring = s.stopped
	return nil
}

type captureReader func(context.Context, bool) (image.Image, error)

func (s *screenCapture) start(ctx context.Context, read captureReader, release func()) error {
	if err := s.waitForSlot(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	requests, stopped := make(chan captureRequest), make(chan struct{})
	s.requests, s.stopped = requests, stopped
	if s.window != nil {
		read = withCaptureFocus(read, s.window, s.windowed)
	}
	go func() {
		defer close(stopped)
		defer release()
		for req := range requests {
			img, err := read(req.ctx, req.afterInput)
			req.reply <- captureResult{img, err}
		}
	}()
	return nil
}

func (s *screenCapture) close() {
	if s.requests != nil {
		close(s.requests)
		s.requests = nil
	}
}

func (s *screenCapture) capture(ctx context.Context) (image.Image, error) {
	ctx, cancel := context.WithTimeout(ctx, captureTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.requests == nil {
		s.epoch++
		session := &captureSession{windowed: s.windowed, epoch: s.epoch}
		if err := s.start(ctx, session.read, session.display.close); err != nil {
			return nil, err
		}
	}
	req := captureRequest{ctx: ctx, afterInput: s.afterInput, reply: make(chan captureResult, 1)}
	select {
	case s.requests <- req:
		s.afterInput = false
	case <-ctx.Done():
		s.close()
		return nil, ctx.Err()
	}
	var result captureResult
	select {
	case result = <-req.reply:
	case <-ctx.Done():
	}
	if err := ctx.Err(); err != nil {
		s.close()
		return nil, err
	}
	if result.err != nil {
		if !errors.Is(result.err, windowcapture.ErrNoFreshFrame) {
			s.close()
		}
		return nil, result.err
	}
	return result.image, nil
}
