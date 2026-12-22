package plugin

import (
	"fmt"
	"os"
	"syscall"
)

// limitMemory makes the system refuse this process more than n bytes on top of what it has,
// which ends it. If the computer runs out of memory anyway, plugins go first and not the user's
// other programs.
//
// It limits addresses (RLIMIT_AS) and not data (RLIMIT_DATA): Go first reserves addresses and
// then turns them into data, and Linux doesn't count that second step, so one huge allocation
// would get through.
func limitMemory(n uint64) {
	if b, err := os.ReadFile("/proc/self/statm"); err == nil {
		var pages uint64
		if _, err := fmt.Sscan(string(b), &pages); err == nil {
			n += pages * uint64(os.Getpagesize())
			_ = syscall.Setrlimit(syscall.RLIMIT_AS, &syscall.Rlimit{Cur: n, Max: n})
		}
	}
	_ = os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0)
}
