//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"runtime"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// Automatic objects in a go_abi body: arrays, records, address-taken scalars,
// volatile and atomic objects, VLAs, with calls in the same expressions. The
// frame lives on the goroutine stack; nyanjit forbids a frame address that is
// live across a call, so the lowering evaluates the calling operands first.
const objectsSource = `
int abs(int);
void *memset(void *, int, unsigned long);
void *memcpy(void *, const void *, unsigned long);
unsigned long strlen(const char *);
long write(int, const void *, unsigned long);
struct pair { int a, b; };
struct small { int a, b; };

int mul(int a, int b) { return a * b; }
void setv(int *p, int v) { *p = v; }
void setpair(struct pair *p, int a, int b) { p->a = a; p->b = b; }
int sumpair(struct pair *p) { return p->a * 100 + p->b; }
long take_small(struct small v) { return v.a * 3 + v.b; }
long many(long a, long b, long c, long d, long e, long f, long g, long h, long i, long j) {
  return a + 2*b + 3*c + 4*d + 5*e + 6*f + 7*g + 8*h + 9*i + 10*j;
}
double take_d(double a, double b, double c, double d, double e, double f, double g, double h, double i, double j) {
  return a + 2*b + 3*c + 4*d + 5*e + 6*f + 7*g + 8*h + 9*i + 10*j;
}

[[nyancc::go_abi]] int array_loop(int x) {
  int a[16], s = 0;
  for (int i = 0; i < 16; i++) a[i] = abs(i - x);
  for (int i = 0; i < 16; i++) s += a[i];
  return s;
}
[[nyancc::go_abi]] int index_with_call(int x) {
  int a[4] = {10, 20, 30, 40};
  a[abs(x) & 3] = 7;
  return a[abs(x - 1) & 3] * 100 + a[abs(x) & 3];
}
[[nyancc::go_abi]] int compound_with_call(int x) {
  int a[3] = {1, 2, 3};
  struct pair p = {5, 6};
  a[1] += mul(x, x);
  p.b -= mul(x, 2);
  a[2] *= abs(-x);
  return a[1] * 10000 + a[2] * 100 + p.b;
}
[[nyancc::go_abi]] int initializers_with_calls(int x) {
  int a[3] = {mul(x, 1), mul(x, 2), 3};
  struct pair p = {mul(x, 3), mul(x, 4)};
  struct pair q[2] = {{mul(x, 5), 1}, {2, mul(x, 6)}};
  return a[0] + a[1] + a[2] + p.a + p.b + q[0].a + q[1].b;
}
[[nyancc::go_abi]] long string_to_C(int n) {
  char buf[16] = "hello, world";
  buf[n] = 0;
  return strlen(buf) * 1000 + write(-1, buf, strlen(buf)) + 1;
}
[[nyancc::go_abi]] int out_parameters(int x) {
  int v = 0;
  struct pair p;
  setv(&v, x);
  setpair(&p, x, x + 1);
  setv(&v, v + mul(x, 2));
  return v * 1000 + sumpair(&p);
}
[[nyancc::go_abi]] int copies(int x) {
  int a[4] = {1, 2, 3, 4}, b[4];
  memcpy(b, a, sizeof a);
  struct pair p = {x, 2}, q;
  q = p;
  return b[x & 3] * 100 + q.a + q.b;
}
[[nyancc::go_abi]] long vla(int n) {
  char v[n];
  memset(v, 3, n);
  long s = 0;
  for (int i = 0; i < n; i++) s += v[i] + abs(0);
  return s;
}
[[nyancc::go_abi]] int volatile_and_atomic(int x) {
  volatile int a = x;
  _Atomic int b = 2;
  a += abs(-2);
  b += mul(x, 3);
  return a * 100 + b;
}
[[nyancc::go_abi]] long small_record_by_value(int x) { struct small v = {x, 2}; return take_small(v); }
[[nyancc::go_abi]] long ten_arguments(long x) { return many(x, 1, 2, 3, 4, 5, 6, 7, 8, 9); }
[[nyancc::go_abi]] double ten_doubles(double x) { return take_d(x, 1, 2, 3, 4, 5, 6, 7, 8, 9); }
`

func TestGoABIAutomaticObjects(t *testing.T) {
	skipOnILP32Host(t)
	program := goABIMustCompile(t, objectsSource, libcSymbols(t, "abs", "memset", "memcpy", "strlen", "write"))
	for _, tc := range []struct {
		name string
		arg  uintptr
		want uintptr
	}{
		{"array_loop", word(5), 5 + 4 + 3 + 2 + 1 + 0 + 1 + 2 + 3 + 4 + 5 + 6 + 7 + 8 + 9 + 10},
		{"index_with_call", word(2), 20*100 + 7},
		{"compound_with_call", word(3), (2+9)*10000 + 9*100 + (6 - 6)},
		{"initializers_with_calls", word(2), 2 + 4 + 3 + 6 + 8 + 10 + 12},
		{"string_to_C", word(5), 5*1000 + 0},
		{"out_parameters", word(4), (4+8)*1000 + 4*100 + 5},
		{"copies", word(2), 3*100 + 2 + 2},
		{"vla", word(100), 300},
		{"volatile_and_atomic", word(5), 7*100 + 17},
		{"small_record_by_value", word(5), 17},
		{"ten_arguments", 1, 1 + 2 + 6 + 12 + 20 + 30 + 42 + 56 + 72 + 90},
	} {
		got := goABICall(t, program, tc.name, tc.arg)
		if tc.name == "string_to_C" {
			got = got / 1000 * 1000 // write to a bad descriptor adds an unspecified count
		}
		if got != tc.want {
			t.Errorf("%s(%d) = %d, want %d", tc.name, int32(tc.arg), got, tc.want)
		}
	}
	var tend func(float64) float64
	if err := program.GoFunc("ten_doubles", &tend); err != nil {
		t.Fatal(err)
	}
	if got := tend(1); got != 1+2+6+12+20+30+42+56+72+90 {
		t.Errorf("ten_doubles = %v", got)
	}
}

// A C function that receives the address of a frame object, calls back into Go
// (the callback grows the stack and collects, so the goroutine stack moves) and
// then writes through the pointer: the C callee works on a copy of the frame's
// areas for that call, and the result reaches the object when the call returns.
func TestGoABIFrameObjectsAcrossCallbackStackMove(t *testing.T) {
	cb := purego.NewCallback(func(n uintptr) uintptr {
		goGrow(int(n))
		runtime.GC()
		return n
	})
	program := goABIMustCompile(t, `
typedef long (*callback)(long);
void fill(long *out, long n, callback cb, long depth) { out[0] = n; cb(depth); out[1] = n * 2; cb(depth); out[2] = n * 3; }
[[nyancc::go_abi]] long run(callback cb, long depth) {
  long a[3], keep[2] = {depth, depth + 1};
  fill(a, 5, cb, depth);
  return a[0] + a[1] + a[2] + keep[0] + keep[1];
}
`, nil)
	for _, depth := range []uintptr{1, 500, 30000} {
		inFreshGoroutine(func() {
			if got, want := goABICall(t, program, "run", cb, depth), 30+2*depth+1; got != want {
				t.Errorf("run(%d) = %d, want %d", depth, got, want)
			}
		})
	}
}

// The nyancc-side escape rule: a frame address may not be held, stored, returned
// or handed to Go code; the message names the object.
func TestGoABIStackAddressEscapes(t *testing.T) {
	const prelude = `extern "Go" int goTake(unsigned long); void setv(int *, int);
`
	for _, tc := range []struct{ name, source, want string }{
		{"variable", `[[nyancc::go_abi]] int f(int x) { int a[4]; int *p = a; return p[0] + x; }`, `address of local object "a" is stored`},
		{"assignment", `int *g; [[nyancc::go_abi]] int f(int x) { int v = x; g = &v; return 0; }`, `address of local object "v" is stored`},
		{"member store", `struct h { int *p; }; [[nyancc::go_abi]] int f(int x) { int v = x; struct h s; s.p = &v; return 0; }`, `address of local object "v" is stored`},
		{"return", `[[nyancc::go_abi]] long f(int x) { int v = x; return (long)&v; }`, `address of local object "v" is returned`},
		{"go call", prelude + `[[nyancc::go_abi]] int f(int x) { int v = x; return goTake((unsigned long)&v); }`, `address of local object "v" is passed to a Go function`},
		{"go_abi callee", `[[nyancc::go_abi]] int g(int *p) { return *p; } [[nyancc::go_abi]] int f(int x) { int v = x; return g(&v); }`, `address of local object "v" is passed to a Go function`},
		{"compound literal", `[[nyancc::go_abi]] int f(int x) { int *p = (int[]){x, 2}; return p[1]; }`, `address of a compound literal is stored`},
		{"parameter", `[[nyancc::go_abi]] int f(int x) { int *p = &x; return *p; }`, `address of parameter "x" is stored`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgramWithSymbols(goABIUnits(tc.source), defaultSpec(), abiC(), NativeSymbols{GoFunctions: map[string]any{"goTake": goCalloutTakeAddress}})
			if err == nil {
				program.Close()
			}
			wantGoABIError(t, err, `go_abi function "f"`, tc.want)
		})
	}
	// Taking the address is fine where it is only used.
	if err := compileGoABISources(t, libcSymbols(t, "abs"), `int abs(int); void setv(int *p, int v) { *p = v; }
[[nyancc::go_abi]] int f(int x) { int a[4] = {1}; int v = 0; setv(&v, x); return a[x & 3] + *(&v) + (&a[3] - &a[0]) + (&v == &v); }`); err != nil {
		t.Fatal(err)
	}
}

// Calls that need the outbound block with absolute addresses of frame objects
// are refused with the reason.
func TestGoABIOutboundBlockDiagnostics(t *testing.T) {
	skipOnILP32Host(t)
	for _, tc := range []struct{ name, source, want string }{
		{"record result", `struct big { long a, b, c; }; struct big make(long); [[nyancc::go_abi]] long f(long x) { struct big v = make(x); return v.a; }`, "returns a record"},
		{"small record result", `struct small { int a, b; }; struct small make(long); [[nyancc::go_abi]] long f(long x) { struct small v = make(x); return v.a; }`, "returns a record"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := compileGoABISources(t, map[string]uintptr{"make": 1}, tc.source)
			wantGoABIError(t, err, `go_abi function "f"`, "not yet supported in Go-ABI functions", tc.want)
		})
	}
}

// Large and over-aligned frame objects.
func TestGoABILargeAndAlignedObjects(t *testing.T) {
	skipOnILP32Host(t)
	if !frontend.GoABISplit {
		t.Skip("frames over 640 bytes need Go's split prologue (go1.27)")
	}
	program := goABIMustCompile(t, `
void *memset(void *, int, unsigned long);
[[nyancc::go_abi]] long large(int x) {
  char buf[20000];
  memset(buf, x, sizeof buf);
  return buf[19999] + buf[0] + sizeof buf;
}
[[nyancc::go_abi]] int aligned(int x) {
  alignas(64) char buf[64];
  for (int i = 0; i < 64; i++) buf[i] = x + i;
  return buf[63] + buf[x & 63];
}
`, libcSymbols(t, "memset"))
	inFreshGoroutine(func() {
		if got := goABICall(t, program, "large", 7); got != 7+7+20000 {
			t.Errorf("large = %d", got)
		}
		if got := goABICall(t, program, "aligned", 9); got != 9+63+9+(9&63) {
			t.Errorf("aligned = %d", got)
		}
	})
}

func TestGoABIFrameTooLarge(t *testing.T) {
	if !frontend.GoABISplit {
		t.Skip("this build limits managed frames to 640 bytes")
	}
	err := compileGoABISources(t, libcSymbols(t, "memset"), `void *memset(void *, int, unsigned long);
[[nyancc::go_abi]] long huge(int x) { char buf[3000000]; memset(buf, x, sizeof buf); return buf[0]; }`)
	wantGoABIError(t, err, `go_abi function "huge"`, "larger than 65,536 bytes")
}

func TestGoABIOverAlignedObjectToC(t *testing.T) {
	err := compileGoABISources(t, libcSymbols(t, "memset"), `void *memset(void *, int, unsigned long);
[[nyancc::go_abi]] long f(int x) { alignas(64) char buf[64]; memset(buf, x, 64); return buf[0]; }`)
	wantGoABIError(t, err, `go_abi function "f"`, `local object "buf"`, "aligned to more than 16 bytes")
}

// A record that the C ABI passes in memory: on arm64 it is passed by reference
// to a copy (an absolute frame address in the argument block, refused); on
// amd64 it is copied into the argument block's stack words, and works.
func TestGoABILargeRecordArgument(t *testing.T) {
	skipOnILP32Host(t)
	const source = `struct big { long a, b, c; };
long take(struct big v) { return v.a + v.b * 10 + v.c * 100; }
[[nyancc::go_abi]] long f(long x) { struct big v = {x, 2, 3}; return take(v); }
`
	if runtime.GOARCH == "arm64" {
		wantGoABIError(t, compileGoABISources(t, nil, source), `go_abi function "f"`, "not yet supported in Go-ABI functions", "passes a record by reference")
		return
	}
	program, err := goABICompile(t, source, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := goABICall(t, program, "f", 1); got != 1+20+300 {
		t.Errorf("f = %d", got)
	}
}
