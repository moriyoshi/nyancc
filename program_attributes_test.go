package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileStandardAttributes(t *testing.T) {
	requireJITHost(t)
	const source = `
#define DISCARD __nodiscard__
#if !defined(__has_c_attribute) || __has_c_attribute(DISCARD) != 202311L
#error nodiscard attribute query failed
#endif
#if __has_c_attribute(vendor::testing) || __has_c_attribute(unknown)
#error unknown attribute advertised
#endif

[[vendor::testing((a), [b], {c})]];
[[deprecated("old API")]] typedef int Result;
[[nodiscard("use the result")]] Result entry(int n) {
    [[maybe_unused]] auto [[vendor::type_attr]] value [[maybe_unused]] = 40;
    switch (n) {
    case 1:
        {
            value += 2;
            [[fallthrough]];
        }
    [[maybe_unused]] case 2:
        return value;
    default:
        return 0;
    }
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 42, 1)
			assertProgramResult(t, p, "entry", 40, 2)
		})
	}
}

func TestAttributeDeclarationConstraints(t *testing.T) {
	for _, tc := range []struct{ source, diagnostic string }{
		{`[[nodiscard]] int x;`, "not permitted here"},
		{`int x; void f(void); [[noreturn]] void f(void);`, "first declaration"},
		{`void f(void); void f [[_Noreturn]] (void);`, "first declaration"},
		{`void f(void) { void g(void); [[noreturn]] void g(void); }`, "first declaration"},
		{`typedef void F [[noreturn]] (void);`, "not permitted here"},
		{`[[fallthrough]];`, "fallthrough outside switch"},
		{`int f(int n) { switch (n) { case 1: [[fallthrough]]; typedef int T; case 2: return 1; } return 0; }`, "followed by a switch label"},
		{`int f(int n) { switch (n) { case 1: [[fallthrough]]; static_assert(1); case 2: return 1; } return 0; }`, "followed by a switch label"},
	} {
		_, err := translateIntUnit(TranslationUnit{Source: tc.source + "\n"})
		if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
			t.Errorf("%s returned %v, want %q", tc.source, err, tc.diagnostic)
		}
	}
}
