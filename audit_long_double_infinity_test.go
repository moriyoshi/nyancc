package nyancc

import (
	"runtime"
	"testing"
)

// Overflowing long double constants are infinities in the target's own
// encoding: x87 extended on amd64 (explicit integer bit set, zero fraction,
// exponent 0x7fff) and binary128 on AArch64.
func TestAuditLongDoubleOverflowConstantEncoding(t *testing.T) {
	skipOnILP32Host(t)
	x87 := "0"
	if runtime.GOARCH == "amd64" {
		x87 = "1"
	}
	auditRun(t, "#define X87 "+x87+"\n"+`static long double pinf = 1e5000L;
static long double ninf = -1e5000L;
int f(void) {
  long double a = 1e5000L, b = -1e5000L;
  if (!(a > 0) || !(b < 0) || a - a == a - a || a != pinf || b != ninf) return 1;
  if (a * 0 == a * 0 && 0) return 2;
  if (a != a + 1 || b != b - 1 || a + b == a + b) return 2;
  union { long double x; unsigned char c[sizeof(long double)]; } u = { .x = b };
  if (X87) {
    for (int i = 0; i < 7; i++) if (u.c[i] != 0) return 3;
    if (u.c[7] != 0x80 || u.c[8] != 0xff || u.c[9] != 0xff) return 4;
  } else {
    for (int i = 0; i < 14; i++) if (u.c[i] != 0) return 3;
    if (u.c[14] != 0xff || u.c[15] != 0xff) return 4;
  }
  return 0;
}
`, 0)
}
