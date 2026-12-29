//go:build windows

package rubybudget

// Native file protection and write-through replacement improve preview writes,
// but do not establish crash durability for directory metadata on every Windows
// filesystem. Positive budgets remain unsupported until that contract is verified.
func durabilityAvailable() bool { return false }
