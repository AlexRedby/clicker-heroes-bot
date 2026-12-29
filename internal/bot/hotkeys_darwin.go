package bot

import "github.com/go-vgo/robotgo/darwin"

// The default cgo backend resolves a character through the current input
// source. Game hotkeys need physical keys even on a non-Latin layout.
func gameKeyTap(key string) error           { return darwin.KeyTap(key) }
func gameKeyToggle(key, state string) error { return darwin.KeyToggle(key, state) }
