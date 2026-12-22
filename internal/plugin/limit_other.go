//go:build !linux

package plugin

// limitMemory does nothing here: only the watchdog limits memory.
func limitMemory(uint64) {}
