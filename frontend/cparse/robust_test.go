package cparse

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nyanjit/nyancc/frontend/ctypes"
	"github.com/nyanjit/nyancc/headers"
)

func TestInvalidConfig(t *testing.T) {
	for _, cfg := range []Config{
		{Standard: 7},
		{Limits: Limits{MaxTokens: -1}},
		{Include: []fs.FS{nil}},
	} {
		if _, err := Parse(context.Background(), "x.c", nil, cfg); err == nil {
			t.Errorf("%+v: no error", cfg)
		}
		if _, err := Preprocess(context.Background(), "x.c", nil, cfg); err == nil {
			t.Errorf("%+v: Preprocess: no error", cfg)
		}
	}
}

func TestLimits(t *testing.T) {
	cases := []struct {
		name   string
		src    string
		limits Limits
		want   string
	}{
		{"source bytes", "int a;\nint b;\n", Limits{MaxSourceBytes: 5}, "source is larger than 5 bytes"},
		{"tokens", strings.Repeat("int a;\n", 10), Limits{MaxTokens: 20}, "too many preprocessing tokens"},
		{"include depth", "#include \"loop.h\"\n", Limits{MaxIncludeDepth: 3}, "maximum #include depth"},
		{"macro growth", "#define A(x) x x x x\n#define B(x) A(A(A(A(x))))\n#define C(x) B(B(B(x)))\nint v = C(C(C(1)));\n", Limits{MaxMacroExpansion: 1000}, "macro expansion is too large"},
	}
	loop := fstest.MapFS{"loop.h": {Data: []byte("#include \"loop.h\"\n")}}
	for _, tc := range cases {
		u := parse(t, tc.src, Config{NoStandardHeaders: true, SourceDir: loop, Limits: tc.limits})
		if !u.HasErrors() || !strings.Contains(u.Diagnostics[len(u.Diagnostics)-1].Message, tc.want) {
			t.Errorf("%s: %v", tc.name, u.Diagnostics)
		}
	}
	// An included file over the source limit is refused as well.
	big := fstest.MapFS{"big.h": {Data: []byte(strings.Repeat("/* pad */\n", 100))}}
	u := parse(t, "#include \"big.h\"\n", Config{NoStandardHeaders: true, SourceDir: big, Limits: Limits{MaxSourceBytes: 200}})
	if !u.HasErrors() || !strings.Contains(u.Diagnostics[0].Message, "larger than 200 bytes") {
		t.Errorf("include size: %v", u.Diagnostics)
	}
	// Diagnostics are capped.
	var warnings strings.Builder
	for i := 0; i < 50; i++ {
		fmt.Fprintf(&warnings, "#warning w%d\n", i)
	}
	u = parse(t, warnings.String(), Config{NoStandardHeaders: true, Limits: Limits{MaxDiagnostics: 10}})
	if len(u.Diagnostics) != 10 || u.DroppedDiagnostics != 40 {
		t.Errorf("kept %d dropped %d", len(u.Diagnostics), u.DroppedDiagnostics)
	}
	// Deep nesting is a diagnostic, not a crash.
	u = parse(t, "int x = "+strings.Repeat("(", 50000)+"1"+strings.Repeat(")", 50000)+";", Config{NoStandardHeaders: true})
	if !u.HasErrors() || !strings.Contains(u.Diagnostics[len(u.Diagnostics)-1].Message, "nesting is too deep") {
		t.Errorf("nesting: %v", u.Diagnostics)
	}
}

func TestCancellation(t *testing.T) {
	// A canceled context stops before any work.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if u, err := Parse(ctx, "x.c", []byte("int x;"), Config{}); !errors.Is(err, context.Canceled) || u != nil {
		t.Errorf("canceled: %v, %v", u, err)
	}
	// A deadline interrupts a long run, in the preprocessor and in the parser.
	long := strings.Repeat("#define M 1\nint x = M + M + M + M + M + M;\n#undef M\n", 400000)
	for _, long := range []string{long, "int x = " + strings.Repeat("1 + ", 3000000) + "1;"} {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		start := time.Now()
		_, err := Parse(ctx, "x.c", []byte(long), Config{NoStandardHeaders: true, Limits: Limits{MaxTokens: 1 << 28, MaxSourceBytes: 1 << 30}})
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("deadline: %v after %v", err, time.Since(start))
		} else if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Errorf("returned %v after the deadline", elapsed)
		}
	}
	ctx, cancel = context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond)
	if _, err := Preprocess(ctx, "x.c", []byte("int x;"), Config{}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Preprocess: %v", err)
	}
}

func TestPanicBecomesDiagnostic(t *testing.T) {
	testHook = func() { panic("synthetic failure") }
	defer func() { testHook = nil }()
	u, err := Parse(context.Background(), "x.c", []byte("int x;"), Config{})
	if err != nil || u == nil {
		t.Fatalf("%v, %v", u, err)
	}
	if len(u.Diagnostics) != 1 || u.Diagnostics[0].Code != CodeInternalError || !strings.Contains(u.Diagnostics[0].Message, "synthetic failure") {
		t.Fatalf("%v", u.Diagnostics)
	}
	if u.Complete || len(u.Symbols()) != 0 || len(u.Tokens()) != 0 {
		t.Error("a unit from a panic must be empty and incomplete")
	}
}

func TestDeterminism(t *testing.T) {
	src := "#include <stdint.h>\n#include <stddef.h>\ntypedef struct { int a; long b; } T;\nenum E { X, Y };\nint f(T *t, size_t n);\nstatic int g;\n"
	dump := func() string {
		u := parse(t, src, Config{Time: time.Unix(0, 0)})
		var b strings.Builder
		for _, d := range u.Diagnostics {
			fmt.Fprintln(&b, d)
		}
		for _, s := range u.Symbols() {
			fmt.Fprintf(&b, "%v %s %s %s %v\n", s.Kind, s.Name, s.Type, s.Pos, s.Const)
		}
		for _, m := range u.Macros() {
			fmt.Fprintf(&b, "%s=%s %v\n", m.Name, m.Body, m.Pos)
		}
		return b.String()
	}
	first := dump()
	for i := 0; i < 10; i++ {
		if got := dump(); got != first {
			t.Fatal("output differs between runs")
		}
	}
}

// Many goroutines, different targets, one process: run with -race.
func TestConcurrentTargets(t *testing.T) {
	src := `
#include <stdint.h>
struct S { char c; long long x; double d; void *p; int b : 3; };
typedef struct S S;
union U { long l; char c[9]; };
int f(struct S *s, uintptr_t v);
`
	want := map[string]string{}
	describe := func(arch string) string {
		target, err := ctypes.TargetFor(arch)
		if err != nil {
			t.Error(err)
			return ""
		}
		u, err := Parse(context.Background(), "t.c", []byte(src), Config{Target: target, Time: time.Unix(1, 0)})
		if err != nil {
			t.Error(err)
			return ""
		}
		var b strings.Builder
		for _, d := range u.Diagnostics {
			fmt.Fprintln(&b, d)
		}
		for _, s := range u.Symbols() {
			if s.Kind == TagSymbol {
				fmt.Fprintf(&b, "%s %d/%d\n", s.Type, s.Type.Size(), s.Type.Align())
			}
		}
		return b.String()
	}
	archs := ctypes.Targets()
	for _, a := range archs {
		want[a] = describe(a)
	}
	if want["386"] == want["amd64"] || want["386"] == "" {
		t.Fatalf("386 and amd64 must differ:\n%s\n%s", want["386"], want["amd64"])
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		for _, a := range archs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if got := describe(a); got != want[a] {
					t.Errorf("%s differs under concurrency:\n%s\nwant\n%s", a, got, want[a])
				}
			}()
		}
	}
	// One Unit read by many goroutines.
	u := parse(t, src, Config{})
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = u.Tokens()
			_ = u.Macros()
			_ = u.Symbols()
			for range u.Functions() {
			}
		}()
	}
	wg.Wait()
}

// mutate returns a damaged copy of src: a truncation, deleted or duplicated
// spans, or random bytes.
func mutate(r *rand.Rand, src []byte) []byte {
	out := append([]byte(nil), src...)
	switch r.Intn(5) {
	case 0:
		return out[:r.Intn(len(out)+1)]
	case 1:
		if len(out) > 2 {
			i := r.Intn(len(out) - 1)
			j := i + r.Intn(min(64, len(out)-i))
			out = append(out[:i], out[j:]...)
		}
	case 2:
		if len(out) > 2 {
			i := r.Intn(len(out) - 1)
			j := i + r.Intn(min(64, len(out)-i))
			out = append(out[:j], append(append([]byte(nil), out[i:j]...), out[j:]...)...)
		}
	case 3:
		for n := 1 + r.Intn(8); n > 0 && len(out) > 0; n-- {
			out[r.Intn(len(out))] = byte(r.Intn(256))
		}
	default:
		junk := make([]byte, r.Intn(200))
		r.Read(junk)
		return junk
	}
	return out
}

// Truncated and damaged real sources, and random bytes, never panic or hang.
func TestDamagedInput(t *testing.T) {
	var seeds [][]byte
	for _, name := range []string{"stdint.h", "stddef.h", "stdarg.h", "limits.h", "float.h", "stdatomic.h", "complex.h"} {
		data, err := headers.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		seeds = append(seeds, data)
	}
	seeds = append(seeds, []byte(`
#define MAX(a, b) ((a) > (b) ? (a) : (b))
struct S { char c; long long x : 7; int a[3]; };
enum E { A, B = 4, C };
typedef int (*fn)(const char *, ...);
static inline int f(int x) { int a[x]; for (int i = 0; i < x; i++) a[i] = MAX(i, 3); switch (x) { case 1: return 2; default: break; } return a[0]; }
_Static_assert(sizeof(struct S) > 0, "size");
int g = (int)sizeof(enum E) + _Generic(1, int: 2, default: 3);
`))
	r := rand.New(rand.NewSource(1))
	deadline := time.Now().Add(20 * time.Second)
	runs := 0
	for time.Now().Before(deadline) && runs < 3000 {
		seed := seeds[r.Intn(len(seeds))]
		input := mutate(r, seed)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		start := time.Now()
		u, err := Parse(ctx, "fuzz.c", input, Config{NoStandardHeaders: runs%2 == 0, Standard: Standard(runs % 2), Limits: Limits{MaxTokens: 1 << 20}})
		cancel()
		if err != nil {
			t.Fatalf("run %d: %v (input %q)", runs, err, input)
		}
		for _, d := range u.Diagnostics {
			if d.Code == CodeInternalError {
				t.Fatalf("run %d: internal error %v\ninput: %q", runs, d, input)
			}
		}
		if elapsed := time.Since(start); elapsed > 4*time.Second {
			t.Fatalf("run %d took %v on %d bytes", runs, elapsed, len(input))
		}
		_ = u.Tokens()
		_ = u.Symbols()
		runs++
	}
	t.Logf("%d inputs", runs)
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"int x;", "struct S { int a : 3; } s;", "#define A(x) x\nint y = A(2);", "enum { A = 1 << 3, B };", "int f(int a, ...) { return a; }", "typedef long long ll; ll x[3];", "#include <stdint.h>\nuint8_t b;"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, input []byte) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		u, err := Parse(ctx, "fuzz.c", input, Config{Limits: Limits{MaxTokens: 1 << 18, MaxSourceBytes: 1 << 20}})
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("hang: %q", input)
			}
			t.Fatal(err)
		}
		for _, d := range u.Diagnostics {
			if d.Code == CodeInternalError {
				t.Fatalf("internal error %v on %q", d, input)
			}
		}
		_ = Preprocess
	})
}
