//go:build linux && (amd64 || arm64 || 386)

package nyancc

// Stage (b): raise, try and catch between go_abi functions, in the status form
// (go_abi_unwind.go). The programs mirror unwind_test.go.

import (
	"runtime"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/nyanjit/nyancc/internal/frontend"
)

const goRaisePrelude = `
#include <stdunwind.h>
unwind_tag(int) E;
unwind_tag(long) L;
struct P { int line; char msg[12]; };
unwind_tag(struct P) PE;
unwind_tag(void) V;
static long trace;
static void note(int *p) { trace = trace * 10 + *p; }
static void noteL(long *p) { trace = trace * 10 + *p; }
long get(void) { long t = trace; trace = 0; return t; }
`

func goRaiseProgram(t testing.TB, body string, functions map[string]uintptr) *Program {
	t.Helper()
	if !frontend.GoABISplit {
		t.Skip("raise in go_abi functions needs Go's split prologue (go1.27)")
	}
	return goABIMustCompile(t, goRaisePrelude+body, functions)
}

type goRaiseCase struct {
	fn   string
	args []uintptr
	want uintptr
	log  uintptr // value of get() afterwards
}

func runGoRaiseCases(t *testing.T, program *Program, cases []goRaiseCase) {
	t.Helper()
	for _, tc := range cases {
		got := goABICall(t, program, tc.fn, tc.args...)
		if got != tc.want {
			t.Errorf("%s%v = %d, want %d", tc.fn, tc.args, int32(got), int32(tc.want))
		}
		if log := goABICall(t, program, "get"); log != tc.log {
			t.Errorf("%s%v: clean-ups ran as %d, want %d", tc.fn, tc.args, log, tc.log)
		}
	}
}

func TestGoABIRaiseAndCatch(t *testing.T) {
	skipOnILP32Host(t)
	program := goRaiseProgram(t, `
[[nyancc::go_abi]] int same_function(int x) {
  try { if (x) raise(&E, x * 2); return 1; } catch (&E, int e) { return e + 100; }
  return -1;
}
[[nyancc::go_abi]] void thrower(int d, int at) {
  [[nyancc::cleanup(note)]] int a = d;
  if (d == at) raise(&E, d * 10);
  thrower(d + 1, at);
}
[[nyancc::go_abi]] int depth(int at) {
  [[nyancc::cleanup(note)]] int top = 9;
  try { thrower(1, at); return 0; } catch (&E, int e) { return e; }
  return -1;
}
[[nyancc::go_abi]] int tags(int k) {
  try {
    if (k == 0) raise(&E, 5);
    if (k == 1) raise(&L, 123456789012L);
    if (k == 2) raise(&PE, (struct P){ .line = 9, .msg = "oops" });
    if (k == 3) raise(&V);
    return 0;
  }
  catch (&E, int e) { return 100 + e; }
  catch (&L, long l) { return l == 123456789012L ? 200 : 201; }
  catch (&PE, struct P p) { return p.line * 10 + (p.msg[0] == 'o'); }
  catch (&V, unwind_none) { return 300; }
}
[[nyancc::go_abi]] int catch_all(int k) {
  try { if (k) raise(&L, 3); raise(&E, 4); } catch (&L, long l) { return 10; } catch (...) { return 20; }
  return -1;
}
`, nil)
	runGoRaiseCases(t, program, []goRaiseCase{
		{"same_function", []uintptr{0}, 1, 0},
		{"same_function", []uintptr{3}, 106, 0},
		{"depth", []uintptr{3}, 30, 3219},
		{"depth", []uintptr{1}, 10, 19},
		{"depth", []uintptr{6}, 60, 6543219},
		{"tags", []uintptr{0}, 105, 0},
		{"tags", []uintptr{1}, 200, 0},
		{"tags", []uintptr{2}, 91, 0},
		{"tags", []uintptr{3}, 300, 0},
		{"tags", []uintptr{4}, 0, 0},
		{"catch_all", []uintptr{1}, 10, 0},
		{"catch_all", []uintptr{0}, 20, 0},
	})
}

func TestGoABIRaiseNestingAndFlow(t *testing.T) {
	skipOnILP32Host(t)
	program := goRaiseProgram(t, `
[[nyancc::go_abi]] void raiser(int tag, int v) { if (tag == 0) raise(&E, v); else raise(&L, v); }
[[nyancc::go_abi]] int unmatched_inner(int tag) {
  int r = 0;
  try {
    try { raiser(tag, 5); r = 1; } catch (&L, long l) { r = 2; }
    r += 10;
  } catch (&E, int e) { r = 100 + e; }
  return r;
}
[[nyancc::go_abi]] int rethrow(int x) {
  try {
    try { raiser(0, x); } catch (&E, int e) { [[nyancc::cleanup(note)]] int h = e; reraise; }
  } catch (&E, int e) { return 1000 + e; }
  return -1;
}
[[nyancc::go_abi]] int raise_in_handler(int x) {
  try {
    try { raiser(0, x); } catch (&E, int e) { raiser(1, e + 1); }
  } catch (&L, long l) { return 500 + l; }
  return -1;
}
[[nyancc::go_abi]] int flow(int n) {
  int s = 0;
  for (int i = 0; i < n; i++) {
    [[nyancc::cleanup(note)]] int k = i;
    try {
      if (i == 1) continue;
      if (i == 4) break;
      if (i % 2) raiser(0, i);
      s += 1;
    } catch (&E, int e) { s += 100 * e; }
  }
  return s;
}
[[nyancc::go_abi]] int return_in_try(int x) {
  [[nyancc::cleanup(note)]] int a = 7;
  try { if (x) return 5; raiser(0, 1); } catch (&E, int e) { return 6; }
  return 0;
}
[[nyancc::go_abi]] int defers(int x) {
  int v = x;
  try {
    [[nyancc::defer]] { trace = trace * 10 + 8; }
    raiser(0, v);
  } catch (&E, int e) { return e; }
  return -1;
}
[[nyancc::go_abi]] int vla_release(int n) {
  try {
    char buf[n];
    buf[0] = 1;
    raiser(0, n);
  } catch (&E, int e) { return e + 1; }
  return -1;
}
[[nyancc::go_abi]] int try_after_catch(int x) {
  int r = 0;
  for (int i = 0; i < 3; i++) {
    try { raiser(0, i); } catch (&E, int e) { r = r * 10 + e + 1; }
  }
  return r;
}
`, nil)
	runGoRaiseCases(t, program, []goRaiseCase{
		{"unmatched_inner", []uintptr{0}, 105, 0},
		{"unmatched_inner", []uintptr{1}, 2 + 10, 0},
		{"rethrow", []uintptr{4}, 1004, 4},
		{"raise_in_handler", []uintptr{2}, 503, 0},
		{"flow", []uintptr{6}, 302, 1234}, // i=0 s=1; i=1 continue; i=2 s=2; i=3 e=3 s+=300; i=4 break
		{"return_in_try", []uintptr{1}, 5, 7},
		{"return_in_try", []uintptr{0}, 6, 7},
		{"defers", []uintptr{3}, 3, 8},
		{"vla_release", []uintptr{20}, 21, 0},
		{"try_after_catch", []uintptr{0}, 123, 0},
	})
}

// Exceptions with the garbage collector and stack growth in the middle: the
// clean-ups on the ladder call into Go (which grows the stack), and the raise
// comes from a deep recursion on a fresh goroutine.
func TestGoABIRaiseWithGCAndStackGrowth(t *testing.T) {
	skipOnILP32Host(t)
	cb := purego.NewCallback(func(n uintptr) uintptr {
		goGrow(int(n))
		runtime.GC()
		return n
	})
	program := goRaiseProgram(t, `
typedef long (*callback)(long);
static callback hook;
static void settle(int *p) { hook(*p); trace += 1; }
void set_hook(callback c) { hook = c; }
[[nyancc::go_abi]] int down(int d, int at) {
  [[nyancc::cleanup(settle)]] int a = d * 100;
  if (d == at) raise(&E, d);
  return down(d + 1, at) + 1;
}
[[nyancc::go_abi]] int top(int at) {
  try { return down(0, at); } catch (&E, int e) { return -e; }
  return 0;
}
`, nil)
	goABICall(t, program, "set_hook", cb)
	for _, at := range []uintptr{3, 60} {
		inFreshGoroutine(func() {
			if got := int32(goABICall(t, program, "top", at)); got != -int32(at) {
				t.Errorf("top(%d) = %d", at, got)
			}
		})
		if log := goABICall(t, program, "get"); log != at+1 {
			t.Errorf("top(%d) ran %d clean-ups", at, log)
		}
	}
	depth := uintptr(goABIDepth(300, 60))
	inFreshGoroutine(func() {
		if got := int32(goABICall(t, program, "top", depth)); got != -int32(depth) {
			t.Errorf("top(%d) = %d", depth, got)
		}
	})
	goABICall(t, program, "get")
}

// Stage (c): the gate. C-ABI functions called from a go_abi function raise into
// its try statements, through C frames with clean-ups.
func TestGoABICatchesFromCFunctions(t *testing.T) {
	skipOnILP32Host(t)
	program := goRaiseProgram(t, `
int abs(int);
static void c_cleanup(int *p) { trace = trace * 10 + *p; }
void c_raiser(int v) { [[nyancc::cleanup(c_cleanup)]] int a = v; if (v > 0) raise(&E, v * 3); }
static void c_middle(int v) { [[nyancc::cleanup(c_cleanup)]] int a = 8; c_raiser(v); }
long c_value(long v) { if (v == 99) raise(&L, 77L); return v + 1; }
double c_double(double x, int k) { if (k) raise(&E, 5); return x * 2.0; }
void c_via_pointer(void (*f)(int), int v) { f(v); }
[[nyancc::go_abi]] int plain_call(int v) { return abs(v) + 1; }
[[nyancc::go_abi]] int catches(int v) {
  try { c_middle(v); return 0; } catch (&E, int e) { return e; }
  return -1;
}
[[nyancc::go_abi]] long values(long v) {
  try { return c_value(v) * 2; } catch (&L, long l) { return l; }
  return -1;
}
[[nyancc::go_abi]] double floats(double x, int k) {
  try { return c_double(x, k) + 1.0; } catch (&E, int e) { return e; }
  return -1;
}
[[nyancc::go_abi]] int through_pointer(int v) {
  try { c_via_pointer(c_raiser, v); return 0; } catch (&E, int e) { return e + 1000; }
  return -1;
}
[[nyancc::go_abi]] int mixed_depth(int d) {
  [[nyancc::cleanup(note)]] int a = d;
  if (d == 0) { try { c_middle(4); return 0; } catch (&E, int e) { return e; } }
  return mixed_depth(d - 1) + 1;
}
[[nyancc::go_abi]] int mixed(int v) { c_raiser(v); return 7; }
[[nyancc::go_abi]] int outer_catch(int v) {
  try { return mixed(v); } catch (&E, int e) { return -e; }
  return 0;
}
`, libcSymbols(t, "abs"))
	runGoRaiseCases(t, program, []goRaiseCase{
		{"plain_call", []uintptr{4}, 5, 0},
		{"catches", []uintptr{0}, 0, 8},
		{"catches", []uintptr{2}, 6, 28},
		{"values", []uintptr{5}, 12, 0},
		{"values", []uintptr{99}, 77, 0},
		{"through_pointer", []uintptr{3}, 1009, 3},
		{"mixed_depth", []uintptr{2}, 12 + 2, 48012},
		{"outer_catch", []uintptr{2}, ^uintptr(5), 2},
	})
	var floats func(float64, int32) float64
	if err := program.GoFunc("floats", &floats); err != nil {
		t.Fatal(err)
	}
	if got := floats(1.5, 0); got != 4 {
		t.Errorf("floats = %v", got)
	}
	if got := floats(1.5, 1); got != 5 {
		t.Errorf("floats (raise) = %v", got)
	}
	goABICall(t, program, "get")
}

// A raise from C code, through C frames whose clean-ups call into Go (the
// callback grows the stack and collects while the exception is in flight), is
// caught by a go_abi function several go_abi frames up.
func TestGoABIGateWithGCAndStackGrowth(t *testing.T) {
	skipOnILP32Host(t)
	cb := purego.NewCallback(func(n uintptr) uintptr {
		goGrow(int(n))
		runtime.GC()
		return n
	})
	program := goRaiseProgram(t, `
typedef long (*callback)(long);
static callback hook;
void set_hook(callback c) { hook = c; }
static void settle(int *p) { hook(*p); trace += 1; }
void c_deep(int d) { [[nyancc::cleanup(settle)]] int a = d; if (d == 0) raise(&E, 41); else c_deep(d - 1); }
[[nyancc::go_abi]] int level(int d, int c) {
  [[nyancc::cleanup(note)]] int a = d;
  if (d == 0) { try { c_deep(c); return 0; } catch (&E, int e) { return e; } }
  return level(d - 1, c) + 1;
}
`, nil)
	goABICall(t, program, "set_hook", cb)
	inFreshGoroutine(func() {
		if got := goABICall(t, program, "level", 40, 20); got != 41+40 {
			t.Errorf("level = %d", got)
		}
	})
	goABICall(t, program, "get")
}

// Tags and functions shared between translation units.
func TestGoABIRaiseAcrossUnits(t *testing.T) {
	skipOnILP32Host(t)
	if !frontend.GoABISplit {
		t.Skip("needs Go's split prologue (go1.27)")
	}
	program, err := CompileProgramWithSymbols([]TranslationUnit{
		{Source: `#include <stdunwind.h>
unwind_tag_declare(shared, int);
[[nyancc::go_abi]] int far_raiser(int v);
[[nyancc::go_abi]] int near_catcher(int v) { try { return far_raiser(v); } catch (&shared, int e) { return e + 1; } return -1; }
`, Options: SourceOptions{IncludeFS: StandardHeaders()}},
		{Source: `#include <stdunwind.h>
unwind_tag_declare(shared, int);
unwind_tag_define(shared);
[[nyancc::go_abi]] int far_raiser(int v) { if (v > 2) raise(&shared, v * 2); return v; }
`, Options: SourceOptions{IncludeFS: StandardHeaders()}},
	}, defaultSpec(), abiC(), NativeSymbols{})
	if err != nil {
		t.Fatal(err)
	}
	defer program.Close()
	if got := goABICall(t, program, "near_catcher", 2); got != 2 {
		t.Errorf("no raise: %d", got)
	}
	if got := goABICall(t, program, "near_catcher", 5); got != 11 {
		t.Errorf("raise: %d", got)
	}
}
