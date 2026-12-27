//go:build !mac && !purego

package bot

// RobotGo's default macOS backend emits pixels. On Steam, 20 units
// move the list by about one expanded Ancient card.
const ancientWheelUnits = 20
