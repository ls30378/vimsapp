package plugin

import (
	"os"
	"syscall"
)

// limitMemory makes the system refuse this process more than n bytes, which ends it. If the
// computer runs out of memory anyway, plugins go first and not the user's other programs.
func limitMemory(n uint64) {
	_ = syscall.Setrlimit(syscall.RLIMIT_DATA, &syscall.Rlimit{Cur: n, Max: n})
	_ = os.WriteFile("/proc/self/oom_score_adj", []byte("1000"), 0)
}
