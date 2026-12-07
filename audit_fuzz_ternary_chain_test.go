package nyancc

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// A returned chain a ? b : c ? d : ... converted every leaf through every
// enclosing arm (a closure per level plus a convertValue each), so N arms took
// time quadratic in N. Compare the best of three compiles at N and 4N: a
// linear compiler is about 4x, the old one about 16x.
func TestAuditFuzzReturnedTernaryChainIsLinear(t *testing.T) {
	requireJITHost(t)
	build := func(n int) string {
		var b strings.Builder
		fmt.Fprintf(&b, "int f(void) { int x = %d; return ", n-1)
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "x == %d ? %d : ", i, i*2)
		}
		b.WriteString("-1; }\n")
		return b.String()
	}
	best := func(n int) time.Duration {
		d := time.Hour
		for i := 0; i < 3; i++ {
			if got := stressCompile(t, build(n), int32(2*(n-1))); got < d {
				d = got
			}
		}
		return d
	}
	small, large := best(1500), best(6000)
	t.Logf("1500 arms %v, 6000 arms %v", small, large)
	if large > 50*time.Millisecond && large > 10*small {
		t.Fatalf("6000 arms took %v against %v for 1500: not linear", large, small)
	}
}
