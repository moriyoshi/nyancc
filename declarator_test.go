package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestInvalidArrayDeclarators(t *testing.T) {
	for _, src := range []string{`int x[0];`, `int x[-1];`} {
		if _, err := parseUnitTest(t, src); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
}

func TestInvalidFunctionDeclarators(t *testing.T) {
	for _, src := range []string{`void x;`, `void f(void x);`, `int f(void, int);`, `int f(void)[3];`, `int a[3](void);`, `struct S { void x; };`, `struct S { int f(void); };`} {
		if _, err := parseUnitTest(t, src); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
}

func TestTypedefVoidParameterList(t *testing.T) {
	for _, source := range []string{
		`typedef void V; int f(V); int f(void) { return 42; } int g(void) { return f(); }`,
		`typedef void V; typedef V W; int f(W) { return 42; } int (*p)(void) = f;`,
	} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("rejected %q: %v", source, err)
		}
	}
	for _, source := range []string{
		`typedef void V; int f(V x);`,
		`typedef void V; int f(V, int);`,
		`typedef void V; int f(int, V);`,
		`typedef void V; int f(const V);`,
		`typedef void V; int f(register V);`,
		`typedef void V; int f(V); int g(void) { return f(1); }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}

func TestTypedefVoidParameterListTargets(t *testing.T) {
	skipOnILP32Host(t)
	const source = `typedef void V; int f(void); int f(V) { return 42; }`
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			if _, err := LowerSource(source+"\n", SourceOptions{}, compile.TargetSpec{Architecture: arch}, abi.C); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGroupedParameterAndAbstractDeclarators(t *testing.T) {
	const source = `
typedef int Word;
static_assert(sizeof(int (([2][3]))) == 6 * sizeof(int));
static_assert(alignof(int ([3])) == alignof(int));
int apply(int (Word), int ([[maybe_unused]] Word), int ([2]));
int apply(int (*a)(Word), int (*b)(Word), int (array)[2]) {
    return a(array[0]) + b(array[1]);
}
void shadow(int Word, int (*callback)(int (Word)));
void shadow(int n, int (*callback)(int value));
int twice(int ((x))) { return 2 * x; }
int entry(void) { int a[2] = {10, 11}; return apply(twice, twice, a); }
`
	if _, err := parseUnitTest(t, source); err != nil {
		t.Fatal(err)
	}
	requireJITHost(t)
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		program, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		defer program.Close()
		assertProgramResult(t, program, "entry", 42)
	}
}

func TestNestedPrototypeCanReferToEnclosingParameter(t *testing.T) {
	for _, src := range []string{
		`void f(int n, void (*p)(int a[n]));`,
		`void f(int n, void (*p)(int m, int a[n + m]));`,
		`void f(int n, void (*p)(int n, int a[n]));`,
		`void f(enum E { N = 3 } x, void (*p)(int a[N]));`,
		`void f(int n) { void g(int a[n]); }`,
		`void f(int n, void (*p)(int a[sizeof(&n)]));`,
		`void f(register int n, void (*p)(int a[sizeof(&n)]));`,
		`void f(int n, void (*p)(register int n, int a[sizeof(&n)]));`,
		`void f(register int n, void (*p)(register int n, int a[sizeof(&n)])) {}`,
	} {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("rejected %q: %v", src, err)
		}
	}
}
