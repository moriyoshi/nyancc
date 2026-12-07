//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

// Stage (a): clean-up attributes, defer and nyancc::scope in go_abi functions run
// at every normal exit, in order, with calls and frame objects around them.
func TestGoABICleanupsOnNormalPaths(t *testing.T) {
	program := goABIMustCompile(t, `
static long trace;
static void note(int *p) { trace = trace * 10 + *p; }
static void bump(long n) { trace = trace * 10 + n; }
long get(void) { long t = trace; trace = 0; return t; }
[[nyancc::go_abi]] int plain(int x) {
  [[nyancc::cleanup(note)]] int a = 1;
  [[nyancc::cleanup(note)]] int b = x;
  return x + a;
}
[[nyancc::go_abi]] int early(int x) {
  [[nyancc::cleanup(note)]] int a = 1;
  if (x > 5) { [[nyancc::cleanup(note)]] int b = 2; return 7; }
  [[nyancc::cleanup(note)]] int c = 3;
  return 8;
}
[[nyancc::go_abi]] int deferred(int x) {
  int n = x;
  [[nyancc::defer]] bump(n);
  n = x + 1;
  [[nyancc::defer]] bump(9);
  return n;
}
[[nyancc::go_abi]] int loops(int x) {
  int s = 0;
  for (int i = 0; i < x; i++) {
    [[nyancc::cleanup(note)]] int k = i + 1;
    if (i == 1) continue;
    if (i == 3) break;
    s += k;
  }
  return s;
}
[[nyancc::go_abi]] int scoped(int x) {
  for (int outer = 0; outer < 1; outer++) {
    [[nyancc::scope]] for (int once = 1; once; once = 0) {
      [[nyancc::defer]] bump(4);
      if (x) break;
      bump(5);
    }
  }
  return x;
}
[[nyancc::go_abi]] int vla_and_cleanup(int n) {
  char v[n];
  [[nyancc::cleanup(note)]] int a = 6;
  v[0] = 1;
  return v[0] + n;
}
[[nyancc::go_abi]] int param_cleanup([[nyancc::cleanup(note)]] int p) { return p * 2; }
`+goABICallerSource, nil)
	for _, tc := range []struct {
		fn   string
		arg  uintptr
		want uintptr
		log  uintptr
	}{
		{"plain", 4, 5, 41},
		{"early", 9, 7, 21},
		{"early", 1, 8, 31},
		{"deferred", 3, 4, 94},
		{"loops", 10, 1 + 3, 1234 % 10000},
		{"scoped", 1, 1, 4},
		{"scoped", 0, 0, 54},
		{"vla_and_cleanup", 5, 6, 6},
		{"param_cleanup", 4, 8, 4},
		{"caller", 2, 103, 211},
	} {
		if tc.fn == "caller" && !frontend.GoABISplit {
			continue
		}
		got := goABICall(t, program, tc.fn, tc.arg)
		if got != tc.want {
			t.Errorf("%s(%d) = %d, want %d", tc.fn, tc.arg, got, tc.want)
		}
		if log := goABICall(t, program, "get"); log != tc.log {
			t.Errorf("%s(%d) ran clean-ups giving %d, want %d", tc.fn, tc.arg, log, tc.log)
		}
	}
}

// Direct calls between go_abi functions need Go's split prologue.
var goABICallerSource = func() string {
	if !frontend.GoABISplit {
		return ""
	}
	return "[[nyancc::go_abi]] int caller(int x) { [[nyancc::cleanup(note)]] int a = 1; return plain(x) + 100; }\n"
}()
