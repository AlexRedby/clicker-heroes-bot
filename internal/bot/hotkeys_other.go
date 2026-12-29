//go:build !darwin

package bot

import "github.com/go-vgo/robotgo"

func gameKeyTap(key string) error           { return robotgo.KeyTap(key) }
func gameKeyToggle(key, state string) error { return robotgo.KeyToggle(key, state) }
