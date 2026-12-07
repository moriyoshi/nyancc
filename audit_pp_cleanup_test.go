package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// Attributes and pragmas built by the preprocessor reach the parser as plain
// tokens, so every spelling below must behave exactly like the direct form.
// Each program returns 1 from f when the clean-up ran as expected.

const ppCleanupPrelude = `
static int trace;
static void mark_impl(int *p) { trace = trace * 10 + *p; }
static void other_impl(int *p) { trace = trace * 10 + 5; }
#define CAT_(a, b) a##b
#define CAT(a, b) CAT_(a, b)
#define STR_(x) #x
#define STR(x) STR_(x)
#define ID(...) __VA_ARGS__
`

var ppCleanupCases = []struct{ name, src string }{
	{"paste-function-name", `
#define CLEANUP(f) [[nyancc::cleanup(f ## _impl)]]
int f(void) { trace = 0; { CLEANUP(mark) int x = 3; } return trace == 3; }`},
	{"paste-attribute-name", `
int f(void) { trace = 0; { [[nyancc::CAT(clean, up)(mark_impl)]] int x = 4; } return trace == 4; }`},
	{"paste-prefix", `
int f(void) { trace = 0; { [[CAT(nyan, cc)::cleanup(mark_impl)]] int x = 4; } return trace == 4; }`},
	{"paste-prefix-and-name-underscores", `
int f(void) { trace = 0; { [[CAT(__nyan, cc__)::CAT(__clean, up__)(mark_impl)]] int x = 6; } return trace == 6; }`},
	{"paste-scope-operator", `
int f(void) { trace = 0; { [[nyancc CAT(:, :) cleanup(mark_impl)]] int x = 7; } return trace == 7; }`},
	{"empty-paste-prefix", `
int f(void) { trace = 0; { [[CAT(gnu, )::cleanup(mark_impl)]] int x = 8; } return trace == 8; }`},
	{"function-name-is-a-macro", `
#define NAME mark_impl
int f(void) { trace = 0; { [[nyancc::cleanup(NAME)]] int x = 2; } return trace == 2; }`},
	{"macro-argument-names-function", `
#define WITH(fn) [[gnu::cleanup(fn)]]
#define DECL(fn, init) WITH(fn) int obj = init
int f(void) { trace = 0; { DECL(mark_impl, 9); } return trace == 9; }`},
	{"nested-macro-arguments", `
#define A(x) [[nyancc::cleanup(x)]]
#define B(x) A(x)
int f(void) { trace = 0; { ID(B(ID(mark_impl))) int x = 1; } return trace == 1; }`},
	{"attribute-built-by-va-args", `
#define ATTRS(...) [[__VA_ARGS__]]
int f(void) { trace = 0; { ATTRS(maybe_unused, nyancc::cleanup(mark_impl), vendor::x(1, 2)) int x = 5; } return trace == 5; }`},
	{"whole-declaration-through-macro", `
#define OWNED(type, name, fn, init) type name __attribute__((cleanup(fn))) = init
int f(void) { trace = 0; { OWNED(int, v, mark_impl, 6); OWNED(int, w, other_impl, 0); } return trace == 56; }`},
	{"gnu-attribute-name-pasted", `
int f(void) { trace = 0; { int x __attribute__((CAT(clean, up)(mark_impl))) = 7; } return trace == 7; }`},
	{"gnu-attribute-keyword-pasted", `
int f(void) { trace = 0; { CAT(__attri, bute__)((cleanup(mark_impl))) int x = 3; } return trace == 3; }`},
	{"gnu-underscore-name", `
int f(void) { trace = 0; { int x __attribute__((__cleanup__(mark_impl))) = 3; } return trace == 3; }`},
	{"defer-built-by-macro", `
#define DEFER [[nyancc::defer]]
#define LATER(stmt) DEFER stmt
int f(void) { trace = 0; { LATER(trace = trace * 10 + 4;) trace = 1; } return trace == 14; }`},
	{"scope-built-by-macro", `
#define ONCE [[nyancc::scope]] for (int once_ = 1; once_; once_ = 0)
int f(void) {
    trace = 0;
    for (int i = 0; i < 2; i++) { ONCE { [[nyancc::cleanup(mark_impl)]] int x = 3; if (i == 0) continue; } trace = trace * 10 + 8; }
    return trace == 338;
}`},
	{"pragma-in-macro-near-cleanup", `
#define PACKED(decl) _Pragma("pack(push, 1)") decl _Pragma("pack(pop)")
PACKED(struct P { char c; int i; };)
static void markp(struct P *p) { trace = trace * 10 + p->i; }
int f(void) { trace = 0; { [[nyancc::cleanup(markp)]] struct P p = {1, 2}; } return sizeof(struct P) == 5 && trace == 2; }`},
	{"pragma-string-built-by-stringification", `
#define PRAGMA(x) _Pragma(#x)
#define PK(n) PRAGMA(pack(push, n))
#define K 2
PK(K) struct Q { char c; int i; };
_Pragma("pack(pop)")
int f(void) { return sizeof(struct Q) == 6; }`},
	{"pragma-directive-operand-not-expanded", `
#define N 1
#pragma pack(push, N)
struct R { char c; int i; };
#pragma pack(pop)
int f(void) { return sizeof(struct R) == 8; }`},
	{"pragma-once-operator", `
#define ONCE _Pragma("once")
ONCE
int f(void) { return 1; }`},
}

func TestAttributesBuiltByMacros(t *testing.T) {
	requireJITHost(t)
	for _, c := range ppCleanupCases {
		t.Run(c.name, func(t *testing.T) {
			for _, flavor := range []struct {
				name string
				abi  abi.Flavor
			}{{"C", abi.C}, {"Go", abi.Go}} {
				prog, err := CompileProgram([]TranslationUnit{{Source: ppCleanupPrelude + c.src + "\n", Options: SourceOptions{Name: "m.c", Warning: func(string) {}}}}, compile.TargetSpec{}, flavor.abi)
				if err != nil {
					t.Fatalf("%s: %v", flavor.name, err)
				}
				got, err := prog.Call("f")
				prog.Close()
				if err != nil || int32(got) != 1 {
					t.Errorf("%s: f() = %d, %v", flavor.name, int32(got), err)
				}
			}
		})
	}
}

// A malformed attribute built by macros fails at the use site and names the
// macros that produced it.
func TestMacroBuiltAttributeDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"missing-argument", "#define CLEAN [[nyancc::cleanup]]\nvoid g(void) {\n  CLEAN int x;\n}\n",
			[]string{"m.c:3:3:", "nyancc::cleanup attribute requires a function identifier argument", `in expansion of macro "CLEAN" at m.c:3:3`}},
		{"pasted-function-undeclared", "#define CLEANUP(f) [[nyancc::cleanup(f ## _impl)]]\nvoid g(void) {\n  CLEANUP(nothing) int x;\n}\n",
			[]string{"m.c:3:", `cleanup function "nothing_impl" is not declared`, `in expansion of macro "CLEANUP" at m.c:3:3`}},
		{"nested-expansion", "#define INNER(f) [[gnu::cleanup(f)]]\n#define OUTER(f) INNER(f)\nvoid g(void) {\n  OUTER(missing) int x;\n}\n",
			[]string{`cleanup function "missing" is not declared`, `in expansion of macro "INNER" at`, `in expansion of macro "OUTER" at m.c:4:3`}},
		{"unsupported-gnu-attribute", "#define PACKED __attribute__((packed))\nstruct S { char c; int i; } PACKED;\n",
			[]string{"m.c:2:", "unsupported attribute 'packed'; nyancc does not implement it", `in expansion of macro "PACKED" at m.c:2:`}},
		{"invalid-paste", "#define CAT(a,b) a##b\nvoid g(void) {\n  [[nyancc CAT(::,cleanup)(f)]] int x;\n}\n",
			[]string{"m.c:3:", "'##' produced an invalid preprocessing token"}},
		{"attribute-not-permitted-here", "#define SCOPE [[nyancc::scope]]\nSCOPE int x;\n",
			[]string{"m.c:2:1:", "nyancc::scope attribute is not permitted here", `in expansion of macro "SCOPE" at m.c:2:1`}},
		{"defer-with-return", "#define DEFER [[nyancc::defer]]\nint g(void) {\n  DEFER return 1;\n}\n",
			[]string{"m.c:3:", "cannot contain return"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileProgram([]TranslationUnit{{Source: tc.src, Options: SourceOptions{Name: "m.c", Warning: func(string) {}}}}, compile.TargetSpec{}, abi.C)
			if err == nil {
				t.Fatal("accepted")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error lacks %q:\n%v", want, err)
				}
			}
		})
	}
}
