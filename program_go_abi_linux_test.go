//go:build linux && (amd64 || arm64 || 386)

package nyancc

// Tests of [[nyancc::go_abi]] in the JIT (docs/STUDY-go-abi.md). A go_abi
// function is a managed Go function on the goroutine stack: it calls C
// functions through cross-calls, may be re-entered by callbacks that grow and
// move the stack, and calls other go_abi functions directly. Run the file with
// GOGC=1 GODEBUG=gccheckmark=1 and with CGO_ENABLED=0 and 1.

import (
	"os"
	"runtime"
	"sync"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// libcSymbols resolves C library functions for NativeSymbols. Math functions
// come from libm, which the process may not have loaded.
func libcSymbols(t testing.TB, names ...string) map[string]uintptr {
	t.Helper()
	symbols := make(map[string]uintptr, len(names))
	for _, name := range names {
		address, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			lib, openErr := purego.Dlopen("libm.so.6", purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if openErr == nil {
				address, err = purego.Dlsym(lib, name)
			}
		}
		if err != nil {
			t.Skipf("host does not expose %s: %v", name, err)
		}
		symbols[name] = address
	}
	return symbols
}

func goABICompile(t testing.TB, source string, functions map[string]uintptr) (*Program, error) {
	t.Helper()
	return goABICompileFlavor(t, abi.C, source, functions)
}

func goABICompileFlavor(t testing.TB, flavor abi.Flavor, source string, functions map[string]uintptr) (*Program, error) {
	t.Helper()
	program, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor, NativeSymbols{Functions: functions})
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() {
		if err := program.Close(); err != nil {
			t.Error(err)
		}
	})
	return program, nil
}

func goABIMustCompile(t testing.TB, source string, functions map[string]uintptr) *Program {
	t.Helper()
	program, err := goABICompile(t, source, functions)
	if err != nil {
		t.Fatal(err)
	}
	return program
}

func goABICall(t testing.TB, program *Program, name string, args ...uintptr) uintptr {
	t.Helper()
	got, err := program.Call(name, args...)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return got
}

// goABIDepth is how deep the recursive tests go; QEMU is slow.
func goABIDepth(native, emulated int) int {
	if runtime.GOARCH != runtime.GOOS && os.Getenv("NYANCC_QEMU") != "" {
		return emulated
	}
	return native
}

// inFreshGoroutine runs f on a goroutine whose stack starts small.
func inFreshGoroutine(f func()) {
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		f()
	}()
	wg.Wait()
}

// word is a signed 32-bit argument as a call word.
func word(v int32) uintptr { return uintptr(uint32(v)) }

// The first experiment: a go_abi function calls an ordinary C declaration.
func TestGoABICallsCDeclaration(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	program := goABIMustCompile(t, `
long write(int, const void *, unsigned long);
int abs(int);
[[nyancc::go_abi]] int f(int fd, int x) { write(fd, "hi\n", 3); return abs(x) + 1; }
`, libcSymbols(t, "write", "abs"))
	if got := int32(goABICall(t, program, "f", w.Fd(), word(-5))); got != 6 {
		t.Fatalf("f(-5) = %d, want 6", got)
	}
	buf := make([]byte, 3)
	if _, err := r.Read(buf); err != nil || string(buf) != "hi\n" {
		t.Fatalf("pipe: %q, %v", buf, err)
	}
}

// A loop of cross-calls, 8 integer arguments, and an indirect call through a
// function pointer object.
func TestGoABILoopsAndIndirectCalls(t *testing.T) {
	program := goABIMustCompile(t, `
int abs(int);
long labs(long);
typedef int (*unary)(int);
unary chosen = abs;
long sum8(long, long, long, long, long, long, long, long);
[[nyancc::go_abi]] long loop(int n) {
  long s = 0;
  for (int i = 0; i < n; i++) s += abs(-i);
  return s;
}
[[nyancc::go_abi]] int indirect(int x) {
  unary f = chosen;
  int (*g)(int) = f;
  return g(x) + (*chosen)(x);
}
[[nyancc::go_abi]] long eight(long x) { return sum8(x, 1, 2, 3, 4, 5, 6, 7); }
`, func() map[string]uintptr {
		m := libcSymbols(t, "abs", "labs")
		m["sum8"] = purego.NewCallback(func(a, b, c, d, e, f, g, h uintptr) uintptr { return a + b + c + d + e + f + g + h })
		return m
	}())
	const n = 100000
	sum := uint64(n)
	want := uintptr(sum * (sum - 1) / 2) // wraps with the word on a 32-bit host, as the C long does
	if got := goABICall(t, program, "loop", n); got != want {
		t.Fatalf("loop = %d", got)
	}
	if got := int32(goABICall(t, program, "indirect", word(-7))); got != 14 {
		t.Fatalf("indirect = %d", got)
	}
	if got := goABICall(t, program, "eight", 10); got != 38 {
		t.Fatalf("eight = %d", got)
	}
}

// Floating point arguments and results of C calls use the FP registers.
func TestGoABIFloatCalls(t *testing.T) {
	skipOnILP32Host(t)
	program := goABIMustCompile(t, `
double pow(double, double);
float fmaf(float, float, float);
[[nyancc::go_abi]] double power(double x, double y) { return pow(x, y) + 0.5; }
[[nyancc::go_abi]] float mixed(float a, float b, float c) { return fmaf(a, b, c) * 2.0f; }
`, libcSymbols(t, "pow", "fmaf"))
	var power func(float64, float64) float64
	var mixed func(float32, float32, float32) float32
	if err := program.GoFunc("power", &power); err != nil {
		t.Fatal(err)
	}
	if err := program.GoFunc("mixed", &mixed); err != nil {
		t.Fatal(err)
	}
	if got := power(2, 10); got != 1024.5 {
		t.Fatalf("power = %v", got)
	}
	if got := mixed(3, 4, 1); got != 26 {
		t.Fatalf("mixed = %v", got)
	}
}

// goGrow recurses in Go with a large frame, so the goroutine stack grows (and
// moves) while the go_abi caller's frame is live below it, then collects.
//
//go:noinline
func goGrow(depth int) uintptr {
	var pad [256]byte
	pad[depth%len(pad)] = byte(depth)
	if depth == 0 {
		runtime.GC()
		return uintptr(pad[0])
	}
	return goGrow(depth-1) + uintptr(pad[depth%len(pad)]&0)
}

// A callback called from a go_abi function grows the goroutine stack and runs
// the garbage collector; the go_abi frame, with its locals, must survive.
func TestGoABICallbackGrowsStackAndGC(t *testing.T) {
	cb := purego.NewCallback(func(depth uintptr) uintptr {
		goGrow(int(depth))
		return depth + 1
	})
	program := goABIMustCompile(t, `
typedef long (*callback)(long);
[[nyancc::go_abi]] long f(callback cb, long depth) {
  long a = depth * 3, b = depth + 7;
  long r = cb(depth);
  long s = cb(depth / 2);
  return a + b + r + s;
}
`, nil)
	for _, depth := range []uintptr{0, 10, 1000, 50000} {
		inFreshGoroutine(func() {
			want := depth*3 + depth + 7 + depth + 1 + depth/2 + 1
			if got := goABICall(t, program, "f", cb, depth); got != want {
				t.Errorf("f(%d) = %d, want %d", depth, got, want)
			}
		})
	}
}

// Mutual recursion go_abi -> Go callback -> Program.Call -> go_abi, with the
// collector at each level.
func TestGoABIMutualRecursionThroughCallback(t *testing.T) {
	var program *Program
	var cb uintptr
	cb = purego.NewCallback(func(n uintptr) uintptr {
		runtime.GC()
		got, err := program.Call("ping", cb, n)
		if err != nil {
			panic(err)
		}
		return got
	})
	program = goABIMustCompile(t, `
typedef long (*callback)(long);
[[nyancc::go_abi]] long ping(callback cb, long n) {
  long keep = n * 2 + 1;
  if (n == 0) return 0;
  long r = cb(n - 1);
  return r + keep - n * 2;
}
`, nil)
	depth := uintptr(goABIDepth(1000, 150))
	inFreshGoroutine(func() {
		if got := goABICall(t, program, "ping", cb, depth); got != uintptr(depth) {
			t.Errorf("ping(%d) = %d", depth, got)
		}
	})
}

// go_abi functions call each other directly (generated Go-to-Go calls, bound
// as one group), recursion and mutual recursion included. The stack grows on
// a fresh goroutine through the callee's split prologue.
func TestGoABIDirectCalls(t *testing.T) {
	skipOnILP32Host(t)
	if !frontend.GoABISplit {
		t.Skip("direct calls between go_abi functions need Go's split prologue (go1.27)")
	}
	program := goABIMustCompile(t, `
int abs(int);
[[nyancc::go_abi]] int is_odd(int n);
[[nyancc::go_abi]] int is_even(int n) { return n == 0 ? 1 : is_odd(n - 1); }
[[nyancc::go_abi]] int is_odd(int n) { return n == 0 ? 0 : is_even(n - 1); }
[[nyancc::go_abi]] long fib(long n) { return n < 2 ? n : fib(n - 1) + fib(n - 2); }
[[nyancc::go_abi]] long depth(long n, long acc) { return n == 0 ? acc : depth(n - 1, acc + abs(1)); }
[[nyancc::go_abi]] double scale(double x, int k) { return k == 0 ? x : scale(x * 2.0, k - 1); }
[[nyancc::go_abi]] signed char narrow(signed char c, unsigned short u) { return c + (signed char)u; }
`, libcSymbols(t, "abs"))
	n := goABIDepth(200000, 20000)
	inFreshGoroutine(func() {
		if got := goABICall(t, program, "is_even", word(int32(n))); got != 1 {
			t.Errorf("is_even(%d) = %d", n, got)
		}
		if got := goABICall(t, program, "is_odd", word(int32(n+1))); got != 1 {
			t.Errorf("is_odd(%d) = %d", n+1, got)
		}
		if got := goABICall(t, program, "fib", 20); got != 6765 {
			t.Errorf("fib(20) = %d", got)
		}
		if got := goABICall(t, program, "depth", uintptr(n), 0); got != uintptr(n) {
			t.Errorf("depth = %d", got)
		}
		runtime.GC()
	})
	var scale func(float64, int32) float64
	if err := program.GoFunc("scale", &scale); err != nil {
		t.Fatal(err)
	}
	if got := scale(1.5, 10); got != 1536 {
		t.Errorf("scale = %v", got)
	}
	var narrow func(int8, uint16) int8
	if err := program.GoFunc("narrow", &narrow); err != nil {
		t.Fatal(err)
	}
	if got := narrow(-3, 0x1ff); got != -4 { // -3 + (signed char)0xff = -3 + -1
		t.Errorf("narrow = %d", got)
	}
}

// Many goroutines call the same functions while the collector runs.
func TestGoABIConcurrentStress(t *testing.T) {
	var program *Program
	cb := purego.NewCallback(func(n uintptr) uintptr {
		goGrow(int(n % 64))
		return n + 1
	})
	program = goABIMustCompile(t, `
typedef long (*callback)(long);
int abs(int);
[[nyancc::go_abi]] long work(callback cb, long n) {
  long s = 0;
  for (long i = 0; i < n; i++) s += cb(i) - i + abs(-1);
  return s;
}
`, libcSymbols(t, "abs"))
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				if got := goABICall(t, program, "work", cb, 50); got != 100 {
					t.Errorf("work = %d", got)
					return
				}
			}
		}()
	}
	wg.Wait()
}

// A program built with the Go entry convention mixes ordinary C-ABI functions,
// which get Go entries too, with go_abi functions.
func TestGoABIWithGoEntryConvention(t *testing.T) {
	program, err := goABICompileFlavor(t, abi.Go, `
int abs(int);
int plain(int x) { return abs(x) + 1; }
[[nyancc::go_abi]] int managed(int x) { return abs(x) + 2; }
`, libcSymbols(t, "abs"))
	if err != nil {
		t.Fatal(err)
	}
	var plain, managed func(int32) int32
	if err := program.GoFunc("plain", &plain); err != nil {
		t.Fatal(err)
	}
	if err := program.GoFunc("managed", &managed); err != nil {
		t.Fatal(err)
	}
	if plain(-4) != 5 || managed(-4) != 6 {
		t.Fatalf("plain %d, managed %d", plain(-4), managed(-4))
	}
}

// A static go_abi function is reachable only from other go_abi functions.
func TestGoABIStaticFunction(t *testing.T) {
	if !frontend.GoABISplit {
		t.Skip("direct calls between go_abi functions need Go's split prologue (go1.27)")
	}
	program := goABIMustCompile(t, `
static int helper(int x) { return x * 3; }
[[nyancc::go_abi]] static int hidden(int x) { return x + 1; }
[[nyancc::go_abi]] int visible(int x) { return hidden(helper(x)); }
`, nil)
	if got := goABICall(t, program, "visible", 4); got != 13 && frontend.GoABISplit {
		t.Errorf("visible = %d", got)
	}
	if _, err := program.Call("hidden", 1); err == nil {
		t.Error("a static go_abi function was callable by name")
	}
}
