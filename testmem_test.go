package nyancc

// Opt-in memory reporting for the root package's test binary.
//
// NYANCC_TEST_MEM=<file> makes the test binary append one line every 500 ms:
// elapsed seconds, process RSS, runtime Sys, HeapInuse, HeapIdle,
// HeapReleased, StackInuse, NumGC (all MiB except NumGC). Rss minus Sys is
// memory outside the Go runtime's view of itself (cgo/C memory); Sys minus
// the heap numbers is runtime overhead, and mmap'd JIT code is in neither.
// scripts/testmem.py samples from outside and reports per top-level test.
// Unset, nothing runs.

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if path := os.Getenv("NYANCC_TEST_MEM"); path != "" {
		if f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
			start := time.Now()
			go func() {
				for range time.Tick(500 * time.Millisecond) {
					var s runtime.MemStats
					runtime.ReadMemStats(&s)
					fmt.Fprintf(f, "%.1f rss=%d sys=%d inuse=%d idle=%d released=%d stack=%d gc=%d\n",
						time.Since(start).Seconds(), procRSSMiB(), s.Sys>>20, s.HeapInuse>>20, s.HeapIdle>>20, s.HeapReleased>>20, s.StackInuse>>20, s.NumGC)
				}
			}()
		}
	}
	os.Exit(m.Run())
}

func procRSSMiB() int {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(data), "\n") {
		var kb int
		if n, _ := fmt.Sscanf(l, "VmRSS: %d kB", &kb); n == 1 {
			return kb >> 10
		}
	}
	return 0
}
