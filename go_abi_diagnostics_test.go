//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// goABIUnits builds translation units named a.c, b.c, ... with the headers.
func goABIUnits(sources ...string) []TranslationUnit {
	units := make([]TranslationUnit, len(sources))
	for i, source := range sources {
		units[i] = TranslationUnit{Source: source, Options: SourceOptions{
			Name: string(rune('a'+i)) + ".c", IncludeFS: StandardHeaders(), Warning: func(string) {},
		}}
	}
	return units
}

// wantGoABIError checks a diagnostic: file:line:col first, then the words.
func wantGoABIError(t *testing.T, err error, words ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted: want an error with %q", words)
	}
	text := err.Error()
	if !regexp.MustCompile(`^[a-z]\.c:\d+:\d+: `).MatchString(text) {
		t.Errorf("diagnostic does not start with file:line:col: %s", text)
	}
	for _, word := range words {
		if !strings.Contains(text, word) {
			t.Errorf("diagnostic lacks %q: %s", word, text)
		}
	}
}

func compileGoABISources(t *testing.T, symbols map[string]uintptr, sources ...string) error {
	t.Helper()
	program, err := CompileProgramWithSymbols(goABIUnits(sources...), compile.TargetSpec{}, abi.C, NativeSymbols{Functions: symbols})
	if err == nil {
		if err := program.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return err
}

// The restrictions of docs/STUDY-go-abi.md section 5: each is a compile error
// that names the function and carries a position; none falls back to the C ABI.
func TestGoABIRestrictions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		source string
		want   []string
	}{
		{"c caller", `[[nyancc::go_abi]] int g(int x) { return x; }
int h(int x) { return g(x) + 1; }`, []string{`go_abi function "g" is called from "h"`, "no C-ABI entry"}},
		{"address taken in a function", `[[nyancc::go_abi]] int g(int x) { return x; }
int (*pick(void))(int) { return g; }`, []string{`address of go_abi function "g"`, `"pick"`}},
		{"address taken in an initializer", `[[nyancc::go_abi]] int g(int x) { return x; }
int (*table[1])(int) = { g };`, []string{`address of go_abi function "g"`}},
		{"setjmp", `#include <setjmp.h>
[[nyancc::go_abi]] int f(void) { jmp_buf env; if (setjmp(env)) return 1; return 0; }`, []string{`go_abi function "f"`, "setjmp"}},
		{"longjmp", `#include <setjmp.h>
jmp_buf env;
[[nyancc::go_abi]] void f(void) { longjmp(env, 1); }`, []string{`go_abi function "f"`, `"longjmp"`, "not yet supported"}},
		{"record parameter", `struct s { int a, b; };
[[nyancc::go_abi]] int f(struct s v) { return v.a; }`, []string{`go_abi function "f"`, "parameter 1 (struct s)", "pass a pointer"}},
		{"record result", `struct s { int a, b; };
[[nyancc::go_abi]] struct s f(void) { struct s v = {1, 2}; return v; }`, []string{`go_abi function "f"`, "the result (struct s)", "by-value aggregates"}},
		{"long double", `[[nyancc::go_abi]] long double f(long double x) { return x; }`, []string{`go_abi function "f"`, "long double"}},
		{"complex", `[[nyancc::go_abi]] double _Complex f(double _Complex x) { return x; }`, []string{`go_abi function "f"`, "complex"}},
		{"too many parameters", `[[nyancc::go_abi]] int f(int a, int b, int c, int d, int e, int f_, int g, int h, int i) { return a + i; }`, []string{`go_abi function "f"`, "9 parameters"}},
		{"declared only", `[[nyancc::go_abi]] int f(int x);
int g(void) { return 0; }`, []string{`go_abi function "f" is not defined`}},
		{"declarations disagree across units", `[[nyancc::go_abi]] int f(int x) { return x; }`, []string{`must agree`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sources := []string{tc.source}
			if tc.name == "declarations disagree across units" {
				sources = append(sources, `int f(int x); int g(void) { return 0; }`)
			}
			wantGoABIError(t, compileGoABISources(t, nil, sources...), tc.want...)
		})
	}
}

// A go_abi function may call another go_abi function, and nothing else is
// rejected for the same source without the attribute.
func TestGoABIAcceptsWhatItRestrictsElsewhere(t *testing.T) {
	if err := compileGoABISources(t, nil, `
#include <setjmp.h>
int plain(void) { jmp_buf env; if (setjmp(env)) return 1; return 0; }
[[nyancc::go_abi]] int g(int x) { return x; }
[[nyancc::go_abi]] int f(int x) { return g(x) + 1; }
`); err != nil && frontend.GoABISplit {
		t.Fatal(err)
	}
}

// Outputs that cannot carry a managed Go function refuse the attribute with a
// reason, in every output mode.
func TestGoABIRefusedInOtherOutputs(t *testing.T) {
	skipOnILP32Host(t)
	const source = `int abs(int);
[[nyancc::go_abi]] int f(int x) { return abs(x); }
`
	spec := compile.TargetSpec{}
	t.Run("emit-object", func(t *testing.T) {
		_, err := EmitObject(goABIUnits(source)[0], spec, abi.C)
		wantGoABIError(t, err, `go_abi function "f"`, "JIT programs", "ELF object")
	})
	t.Run("emit-object go convention", func(t *testing.T) {
		_, err := EmitObject(goABIUnits(source)[0], spec, abi.Go)
		wantGoABIError(t, err, `go_abi function "f"`, "JIT programs")
	})
	t.Run("emit-go-system-stack-object", func(t *testing.T) {
		_, err := EmitGoSystemStackObject(goABIUnits(source)[0], spec)
		wantGoABIError(t, err, `go_abi function "f"`, "JIT programs")
	})
	t.Run("emit-go-asm", func(t *testing.T) {
		_, _, err := EmitGoAssemblyPackage(goABIUnits(source)[0], spec, "pkg", nil)
		wantGoABIError(t, err, `go_abi function "f"`, "JIT programs", "R4")
	})
	t.Run("emit-syso", func(t *testing.T) {
		err := EmitSysoPackage(context.Background(), goABIUnits(source)[0], spec, SysoOptions{Output: t.TempDir(), Package: "native"})
		wantGoABIError(t, err, `go_abi function "f"`, "JIT programs", "pclntab")
	})
	t.Run("freestanding executable object", func(t *testing.T) {
		_, err := EmitFreestandingExecutableObjectUnits(goABIUnits(source), spec)
		wantGoABIError(t, err, `go_abi function "f"`, "JIT programs")
	})
	t.Run("single function compile", func(t *testing.T) {
		_, err := CompileSource(`[[nyancc::go_abi]] int f(int x) { return x; }`, SourceOptions{Name: "a.c"}, spec, abi.Go)
		wantGoABIError(t, err, `go_abi function "f"`, "requires CompileProgram")
		_, err = EmitSource(`[[nyancc::go_abi]] int f(int x) { return x; }`, SourceOptions{Name: "a.c"}, spec, abi.Go)
		wantGoABIError(t, err, `go_abi function "f"`, "requires CompileProgram")
	})
}

func defaultSpec() compile.TargetSpec { return compile.TargetSpec{} }
func abiC() abi.Flavor                { return abi.C }

// A body that needs more values live across calls than nyanjit's frame holds
// is refused with the cause, not run through a C-ABI fallback.
func TestGoABIBackendLimitIsDiagnosed(t *testing.T) {
	var b strings.Builder
	b.WriteString("long ext(long);\n[[nyancc::go_abi]] long wide(long x) {\n")
	const n = 5000
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, "  long v%d = ext(x + %d);\n", i, i)
	}
	b.WriteString("  return 0")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&b, " + v%d", i)
	}
	b.WriteString(";\n}\n")
	err := compileGoABISources(t, map[string]uintptr{"ext": 1}, b.String())
	wantGoABIError(t, err, `go_abi function "wide"`, "more frame, registers or live values")
}

// On a Go release without the split prologue, frames stay within 640 bytes and
// say so.
func TestGoABIFrameLimitWithoutSplitPrologue(t *testing.T) {
	if frontend.GoABISplit {
		t.Skip("this build has the split prologue")
	}
	err := compileGoABISources(t, map[string]uintptr{"ext": 1}, `long ext(void *); [[nyancc::go_abi]] long f(void) { char buf[1000]; buf[0] = 1; return ext(buf) + buf[0]; }`)
	wantGoABIError(t, err, `go_abi function "f"`, "640 bytes")
}
