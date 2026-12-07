package frontend

import (
	"os"
	"strconv"
	"time"
)

// slowFactor scales wall-clock bounds in tests. Running under qemu-user (the
// convention here is QEMU_LD_PREFIX being set, see scripts/amd64-sysroot.sh)
// costs about a 3-6x slowdown, so absolute bounds get a multiplier.
// NYANCC_TEST_SLOW overrides it with an explicit integer factor.
func slowFactor() time.Duration {
	if s := os.Getenv("NYANCC_TEST_SLOW"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			return time.Duration(n)
		}
	}
	if os.Getenv("QEMU_LD_PREFIX") != "" {
		return 6
	}
	return 1
}
