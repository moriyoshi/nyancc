//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"runtime"
	"testing"
)

var goCalloutLog []int64

//go:noinline
func goCalloutAdd(a, b int32) int32 { return a + b }

//go:noinline
func goCalloutScale(x float64, k int32) float64 { return x * float64(k) }

//go:noinline
func goCalloutNarrow(x int8, y uint16) int8 { return x + int8(y) }

//go:noinline
func goCalloutNote(n int64) { goCalloutLog = append(goCalloutLog, n) }

// goCalloutGrow grows the goroutine stack and collects, called from C.
//
//go:noinline
func goCalloutGrow(depth int32) int32 { return int32(goGrow(int(depth))) + depth }

//go:noinline
func goCalloutSum(a, b, c, d, e, f, g uintptr) uintptr { return a + b + c + d + e + f + g }

//go:noinline
func goCalloutGoodPointer(p uintptr) uintptr { return p + 1 }

func goCalloutProgram(t testing.TB) *Program {
	t.Helper()
	program, err := CompileProgramWithSymbols([]TranslationUnit{{Source: `
extern "Go" int goAdd(int, int);
extern "Go" double goScale(double, int);
extern "Go" signed char goNarrow(signed char, unsigned short);
extern "Go" void goNote(long);
extern "Go" int goGrow(int);
extern "Go" unsigned long goSum(unsigned long, unsigned long, unsigned long, unsigned long, unsigned long, unsigned long, unsigned long);
int abs(int);
[[nyancc::go_abi]] int add(int a, int b) { return goAdd(a, b) + abs(-1); }
[[nyancc::go_abi]] double scale(double x, int k) { return goScale(x, k) + 0.5; }
[[nyancc::go_abi]] signed char narrow(signed char x, unsigned short y) { return goNarrow(x, y); }
[[nyancc::go_abi]] long note(long n) { for (long i = 0; i < n; i++) goNote(i); return n; }
[[nyancc::go_abi]] int grow(int depth) { int keep = depth * 2; int r = goGrow(depth); return r + keep; }
[[nyancc::go_abi]] unsigned long sum7(unsigned long x) { return goSum(x, 1, 2, 3, 4, 5, 6); }
`, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, defaultSpec(), abiC(), NativeSymbols{
		Functions: libcSymbols(t, "abs"),
		GoFunctions: map[string]any{
			"goAdd": goCalloutAdd, "goScale": goCalloutScale, "goNarrow": goCalloutNarrow,
			"goNote": goCalloutNote, "goGrow": goCalloutGrow, "goSum": goCalloutSum,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := program.Close(); err != nil {
			t.Error(err)
		}
	})
	return program
}

// A go_abi function calls Go functions supplied by the embedder: scalar and
// floating point arguments, narrow integers, a void result, seven arguments,
// and a callee that grows the stack and collects.
func TestGoABICallouts(t *testing.T) {
	skipOnILP32Host(t)
	program := goCalloutProgram(t)
	if got := int32(goABICall(t, program, "add", word(40), word(1))); got != 42 {
		t.Errorf("add = %d", got)
	}
	var scale func(float64, int32) float64
	if err := program.GoFunc("scale", &scale); err != nil {
		t.Fatal(err)
	}
	if got := scale(1.5, 4); got != 6.5 {
		t.Errorf("scale = %v", got)
	}
	var narrow func(int8, uint16) int8
	if err := program.GoFunc("narrow", &narrow); err != nil {
		t.Fatal(err)
	}
	if got := narrow(100, 0x1ff); got != 99 {
		t.Errorf("narrow = %d", got)
	}
	goCalloutLog = nil
	if got := goABICall(t, program, "note", 5); got != 5 || len(goCalloutLog) != 5 || goCalloutLog[4] != 4 {
		t.Errorf("note = %d, log %v", got, goCalloutLog)
	}
	if got := goABICall(t, program, "sum7", 100); got != 121 {
		t.Errorf("sum7 = %d", got)
	}
	inFreshGoroutine(func() {
		for _, depth := range []int32{0, 100, 20000} {
			if got := int32(goABICall(t, program, "grow", word(depth))); got != depth*2+depth {
				t.Errorf("grow(%d) = %d", depth, got)
			}
		}
	})
	runtime.GC()
}

// The prototype and the Go function must agree, and only go_abi bodies can
// make the call.
func TestGoABICalloutDiagnostics(t *testing.T) {
	skipOnILP32Host(t)
	good := map[string]any{"f": goCalloutAdd}
	for _, tc := range []struct {
		name   string
		source string
		funcs  map[string]any
		want   []string
	}{
		{"missing", `extern "Go" int f(int, int); [[nyancc::go_abi]] int g(void) { return f(1, 2); }`, nil, []string{`"f"`, "GoFunctions has no Go function"}},
		{"not a function", `extern "Go" int f(int, int); [[nyancc::go_abi]] int g(void) { return f(1, 2); }`, map[string]any{"f": 3}, []string{`"f"`, "not a Go function"}},
		{"closure", `extern "Go" int f(int, int); [[nyancc::go_abi]] int g(void) { return f(1, 2); }`, map[string]any{"f": func(a, b int32) int32 { return a }}, []string{`"f"`, "closure"}},
		{"arity", `extern "Go" int f(int); [[nyancc::go_abi]] int g(void) { return f(1); }`, good, []string{`"f"`, "takes 1 parameters", "takes 2"}},
		{"width", `extern "Go" long f(int, int); [[nyancc::go_abi]] long g(void) { return f(1, 2); }`, good, []string{`"f"`, "returns long"}},
		{"signedness", `extern "Go" int f(unsigned, int); [[nyancc::go_abi]] int g(void) { return f(1, 2); }`, good, []string{`"f"`, "parameter 1", "unsigned"}},
		{"void result", `extern "Go" void f(int, int); [[nyancc::go_abi]] void g(void) { f(1, 2); }`, good, []string{`"f"`, "returns void"}},
		{"go pointer", `extern "Go" int f(int, int); [[nyancc::go_abi]] int g(void) { return f(1, 2); }`, map[string]any{"f": func(a, b *int32) int32 { return 0 }}, []string{`"f"`}},
		{"variadic", `extern "Go" int f(int, ...); [[nyancc::go_abi]] int g(void) { return f(1, 2); }`, good, []string{`"f"`, "variadic"}},
		{"record", `struct s { int a; }; extern "Go" int f(struct s, int); [[nyancc::go_abi]] int g(struct s *p) { return f(*p, 2); }`, good, []string{`"f"`}},
		{"called from C", `extern "Go" int f(int, int); int g(void) { return f(1, 2); }`, good, []string{`"f"`, `"g"`, "not a go_abi function"}},
		{"address", `extern "Go" int f(int, int); int (*p)(int, int) = f;`, good, []string{`"f"`, "not a go_abi function"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgramWithSymbols(goABIUnits(tc.source), defaultSpec(), abiC(), NativeSymbols{GoFunctions: tc.funcs})
			if err == nil {
				program.Close()
			}
			wantGoABIError(t, err, tc.want...)
		})
	}
	// An unused prototype needs no function.
	program, err := CompileProgramWithSymbols(goABIUnits(`extern "Go" int f(int); int g(void) { return 1; }`), defaultSpec(), abiC(), NativeSymbols{})
	if err != nil {
		t.Fatal(err)
	}
	program.Close()
}

//go:noinline
func goCalloutTakeAddress(p uintptr) int32 { return int32(p) }
