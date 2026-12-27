//go:build !darwin || mac || purego

package bot

// Windows uses wheel notches. RobotGo's pure-Go macOS backend uses lines.
const ancientWheelUnits = 1
