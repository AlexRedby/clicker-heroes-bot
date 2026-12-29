package bot

import (
	"fmt"
	"image"
)

// Only the coordinator submits diagnostics. Work owns the original immutable
// frame and all metadata it needs. It must never consult live pipeline state.
// Mandatory writes (receipts, journals and CLI output) do not use this queue.
type diagnosticQueue chan func()

func (q diagnosticQueue) submit(write func()) bool {
	if q == nil {
		return false
	}
	select {
	case q <- write:
		return true
	default:
		fmt.Println("diagnostic worker busy, skipped screenshot")
		return false
	}
}

func (q diagnosticQueue) screenshot(path string, img image.Image) bool {
	if img == nil {
		return false
	}
	return q.submit(func() {
		if err := saveImage(path, img); err != nil {
			fmt.Printf("failed to save %s: %v\n", path, err)
		} else {
			fmt.Println("saved screenshot:", path)
		}
	})
}

func (q diagnosticQueue) run() {
	for write := range q {
		write()
	}
}
