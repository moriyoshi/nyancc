package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func attributeWarnings(t *testing.T, source string) []string {
	t.Helper()
	var warnings []string
	_, err := translateIntUnit(TranslationUnit{Source: source + "\n", Options: SourceOptions{Warning: func(m string) { warnings = append(warnings, m) }}})
	if err != nil {
		t.Fatalf("%s: %v", source, err)
	}
	return warnings
}

func TestDeprecatedWarnsOnUseOnly(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		want         []string // one substring per expected warning
	}{
		{"declaration only", `[[deprecated]] int f(void); [[deprecated]] int x; [[deprecated]] typedef int T; struct [[deprecated]] S { int a; }; enum [[deprecated]] E { A }; struct M { int a [[deprecated]]; };`, nil},
		{"function", `[[deprecated]] int f(void); int g(void) { return f(); }`, []string{"'f' is deprecated"}},
		{"function message", `[[deprecated("use h")]] int f(void); int g(void) { return f(); }`, []string{"'f' is deprecated: use h"}},
		{"declarator attribute", `int f [[deprecated]] (void); int g(void) { return f(); }`, []string{"'f' is deprecated"}},
		{"redeclaration keeps", `[[deprecated]] int f(void); int f(void); int g(void) { return f(); }`, []string{"'f' is deprecated"}},
		{"object", `[[deprecated("old")]] int x; int g(void) { return x + x; }`, []string{"'x' is deprecated: old", "'x' is deprecated: old"}},
		{"local", `int g(void) { [[deprecated]] int v = 1; return v; }`, []string{"'v' is deprecated"}},
		{"local shadow", `int g(void) { [[deprecated]] int v = 1; { int v = 2; return v; } }`, nil},
		{"local not stale", `int g(void) { { [[deprecated]] int v = 1; (void)v; } { int v = 2; return v; } }`, []string{"'v' is deprecated"}},
		{"block static", `int g(void) { [[deprecated]] static int v = 1; return v; }`, []string{"'v' is deprecated"}},
		{"block function", `int g(void) { [[deprecated]] int h(void); return h(); }`, []string{"'h' is deprecated"}},
		{"typedef", `[[deprecated]] typedef int T; T v;`, []string{"'T' is deprecated"}},
		{"typedef declarator attr", `typedef int T [[deprecated("t")]]; T v; T w;`, []string{"'T' is deprecated: t", "'T' is deprecated: t"}},
		{"block typedef", `int g(void) { [[deprecated]] typedef int T; T v = 1; return v; }`, []string{"'T' is deprecated"}},
		{"block typedef not stale", `int g(void) { { [[deprecated]] typedef int T; } { typedef int T; T v = 1; return v; } }`, nil},
		{"typedef in cast", `[[deprecated]] typedef int T; int g(void) { return (T)1; }`, []string{"'T' is deprecated"}},
		{"struct tag", `struct [[deprecated]] S { int a; }; struct S v;`, []string{"'S' is deprecated"}},
		{"typedef of deprecated tag", `struct [[deprecated]] S { int a; }; typedef struct S U;`, []string{"'S' is deprecated"}},
		{"union tag", `union [[deprecated("u")]] U { int a; }; union U v;`, []string{"'U' is deprecated: u"}},
		{"enum tag", `enum [[deprecated]] E { A }; enum E v;`, []string{"'E' is deprecated"}},
		{"enumerator", `enum E { A [[deprecated]], B [[deprecated("b")]] }; int g(void) { return A + B; }`, []string{"'A' is deprecated", "'B' is deprecated: b"}},
		{"member", `struct S { int a [[deprecated]]; int b; }; int g(struct S *s) { return s->a + s->b; }`, []string{"'a' is deprecated"}},
		{"member dot", `struct S { [[deprecated("m")]] int a, b; }; int g(struct S s) { return s.a + s.b; }`, []string{"'a' is deprecated: m", "'b' is deprecated: m"}},
		{"maybe_unused silent", `[[maybe_unused]] static int x; struct S { [[maybe_unused]] int a; }; enum E { A [[maybe_unused]] }; [[maybe_unused]] typedef int T; int g([[maybe_unused]] int p) { [[maybe_unused]] int v = A; [[maybe_unused]] L: ; return 0; }`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := attributeWarnings(t, tc.source)
			if len(got) != len(tc.want) {
				t.Fatalf("warnings = %q, want %d", got, len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.Contains(got[i], "warning:") || !strings.Contains(got[i], w) {
					t.Errorf("warning %d = %q, want %q", i, got[i], w)
				}
			}
		})
	}
}

func TestNodiscardWarnsOnDiscardedResult(t *testing.T) {
	for _, tc := range []struct {
		name, source string
		want         []string
	}{
		{"statement", `[[nodiscard]] int f(void); void g(void) { f(); }`, []string{"'f'"}},
		{"message", `[[nodiscard("check it")]] int f(void); void g(void) { f(); }`, []string{"check it"}},
		{"void cast", `[[nodiscard]] int f(void); void g(void) { (void)f(); (void)(f()); }`, nil},
		{"used", `[[nodiscard]] int f(void); int g(void) { int x = f(); x = f(); return f() + x; }`, nil},
		{"parenthesized", `[[nodiscard]] int f(void); void g(void) { (f()); }`, []string{"'f'"}},
		{"comma left", `[[nodiscard]] int f(void); int g(void) { return (f(), 1); }`, []string{"'f'"}},
		{"comma right", `[[nodiscard]] int f(void); int g(void) { return (1, f()); }`, nil},
		{"for clauses", `[[nodiscard]] int f(void); void g(void) { for (f(); ; f()) { break; } }`, []string{"'f'", "'f'"}},
		{"declarator attr", `int f [[nodiscard]] (void); void g(void) { f(); }`, []string{"'f'"}},
		{"redeclaration", `[[nodiscard]] int f(void); int f(void); void g(void) { f(); }`, []string{"'f'"}},
		{"definition", `[[nodiscard]] int f(void) { return 1; } void g(void) { f(); }`, []string{"'f'"}},
		{"function pointer", `[[nodiscard]] int f(void); void g(void) { int (*p)(void) = f; p(); }`, nil},
		{"unattributed", `int f(void); void g(void) { f(); }`, nil},
		{"struct type", `struct [[nodiscard]] S { int a; }; struct S f(void); void g(void) { f(); (void)f(); }`, []string{"'struct S'"}},
		{"struct type message", `struct [[nodiscard("keep")]] S { int a; }; struct S f(void); void g(void) { f(); }`, []string{"keep"}},
		{"type via pointer call", `struct [[nodiscard]] S { int a; }; struct S (*p)(void); void g(void) { p(); }`, []string{"'struct S'"}},
		{"enum type", `enum [[nodiscard]] E { A }; enum E f(void); void g(void) { f(); }`, []string{"'enum E'"}},
		{"union type", `union [[nodiscard]] U { int a; }; union U f(void); void g(void) { f(); }`, []string{"'union U'"}},
		{"pointer to type", `struct [[nodiscard]] S { int a; }; struct S *f(void); void g(void) { f(); }`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := attributeWarnings(t, tc.source)
			if len(got) != len(tc.want) {
				t.Fatalf("warnings = %q, want %d", got, len(tc.want))
			}
			for i, w := range tc.want {
				if !strings.Contains(got[i], "warning:") || !strings.Contains(got[i], w) {
					t.Errorf("warning %d = %q, want %q", i, got[i], w)
				}
			}
		})
	}
}

func TestAttributeQueryValues(t *testing.T) {
	const source = `
#if __has_c_attribute(deprecated) != 202311L
#error deprecated
#endif
#if __has_c_attribute(__deprecated__) != 202311L
#error __deprecated__
#endif
#if __has_c_attribute(fallthrough) != 202311L
#error fallthrough
#endif
#if __has_c_attribute(maybe_unused) != 202311L
#error maybe_unused
#endif
#if __has_c_attribute(nodiscard) != 202311L
#error nodiscard
#endif
#if __has_c_attribute(noreturn) != 202311L || __has_c_attribute(_Noreturn) != 202311L
#error noreturn
#endif
#if __has_c_attribute(unsequenced) != 202311L || __has_c_attribute(reproducible) != 202311L
#error unsequenced
#endif
int ok;
`
	if got := attributeWarnings(t, source); len(got) != 0 {
		t.Fatalf("warnings = %q", got)
	}
}

func TestAttributeWarningsDoNotChangeOutputs(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	const plain = `
struct S { int a; int b; };
static int helper(int n) { return n + 1; }
int entry(int n) { struct S s = {n, 2}; helper(n); return s.a + s.b + helper(n); }
`
	const attributed = `
struct [[nodiscard]] S { int a [[deprecated]]; [[maybe_unused]] int b; };
[[nodiscard, deprecated]] static int helper(int n) { return n + 1; }
int entry(int n) { struct S s = {n, 2}; helper(n); return s.a + s.b + helper(n); }
`
	quiet := SourceOptions{Warning: func(string) {}}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: attributed, Options: quiet}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 13, 5)
			if tc.abi != abi.C {
				return
			}
			a, err := EmitObject(TranslationUnit{Source: attributed, Options: quiet}, compile.TargetSpec{Architecture: "arm64"}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			b, err := EmitObject(TranslationUnit{Source: plain, Options: quiet}, compile.TargetSpec{Architecture: "arm64"}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			if string(a) != string(b) {
				t.Errorf("attributes changed emitted object code (%d vs %d bytes)", len(a), len(b))
			}
		})
	}
	da, aa, err := EmitGoAssembly(TranslationUnit{Source: attributed, Options: quiet}, compile.TargetSpec{Architecture: "arm64"}, "main", "Entry")
	if err != nil {
		t.Fatal(err)
	}
	db, ab, err := EmitGoAssembly(TranslationUnit{Source: plain, Options: quiet}, compile.TargetSpec{Architecture: "arm64"}, "main", "Entry")
	if err != nil {
		t.Fatal(err)
	}
	if da != db || aa != ab {
		t.Error("attributes changed Go assembly output")
	}
}
