//go:build linux && (amd64 || arm64 || 386)

package nyancc

import "testing"

// alloca in a go_abi body: the blocks are C-heap storage on the same list and
// release path as VLAs (docs/IMPLEMENTATION_DEFINED.md, "alloca"), so the pointer
// stays valid across calls and the exit ladders free it.
func TestGoABIAlloca(t *testing.T) {
	program := goABIMustCompile(t, `
int abs(int);
void *memset(void *, int, unsigned long);
static long T;
static void note(long **p) { T = T * 10 + (*p)[0]; }
[[nyancc::go_abi]] long fill(int n) {
  char *a = __nyancc_alloca(n);
  memset(a, 3, n);
  long s = 0;
  for (int i = 0; i < n; i++) s += a[i] + abs(0);
  return s;
}
[[nyancc::go_abi]] long loop_and_exits(int n) {
  long s = 0;
  for (int i = 0; i < n; i++) {
    long *p = __nyancc_alloca(16);
    p[0] = i + abs(0);
    if (i == 2) continue;
    if (i == 6) return s * 100 + p[0];
    s += p[0];
  }
  return -1;
}
[[nyancc::go_abi]] long with_cleanup(int n) {
  T = 0;
  long *a = __nyancc_alloca(32);
  a[0] = 4 + abs(0);
  [[nyancc::cleanup(note)]] long *b = a;
  long *c = __nyancc_alloca(32);
  c[0] = 1;
  return a[0] + c[0];
}
[[nyancc::go_abi]] long trace(int unused) { return T; }
`, libcSymbols(t, "abs", "memset", "posix_memalign", "free", "abort"))
	for _, tc := range []struct {
		name string
		arg  uintptr
		want uintptr
	}{
		{"fill", word(100), 300},
		{"loop_and_exits", word(10), (0+1+3+4+5)*100 + 6},
		{"with_cleanup", word(0), 5},
		{"trace", word(0), 4},
	} {
		if got := goABICall(t, program, tc.name, tc.arg); got != tc.want {
			t.Errorf("%s(%d) = %d, want %d", tc.name, int32(tc.arg), got, tc.want)
		}
	}
}
