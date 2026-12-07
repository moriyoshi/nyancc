package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestRegisterAddressConstraints(t *testing.T) {
	invalid := []string{
		`int f(void) { register int x = 1; return *(&x); }`,
		`int f(register int x) { return *(&x); }`,
		`int f(int register x) { return *(&x); }`,
		`int f(void) { register struct S { struct { int x; } m; } s = { { 1 } }; return *(&s.m.x); }`,
		`int f(void) { auto register x = 1; return *(&x); }`,
	}
	for _, src := range invalid {
		if _, err := parseUnitTest(t, src); err == nil {
			t.Errorf("accepted register address: %s", src)
		}
	}
	valid := []string{
		`int f(register int x) { return x + 1; }`,
		`int f(int register long x) { return x + 1; }`,
		`int f(void) { register int x = 1; return x; }`,
		`int f(void) { int x = 1; register int *p = &x; return *(&*p); }`,
		`int f(void) { struct S { int x; } s = {1}; register struct S *p = &s; return *(&p->x); }`,
		`int f(void) { register int x = 1; { int x = 2; return *(&x); } }`,
	}
	for _, src := range valid {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("rejected valid register use %s: %v", src, err)
		}
	}
}

func TestRegisterInFunctionPrototypes(t *testing.T) {
	for _, src := range []string{
		`int f(register int n, int a[sizeof &n]);`,
		`int f(register struct S { int n; } s, int a[sizeof &s.n]);`,
		`int f(int (*cb)(register int n, int a[sizeof &n])) { return cb == nullptr; }`,
		`int f(void) { int g(register int n, int a[sizeof &n]); return 0; }`,
	} {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("rejected prototype %q: %v", src, err)
		}
	}
	for _, src := range []string{
		`int f(register int n, int a[sizeof &n]) { return n; }`,
		`int f(register struct S { int n; } s, int a[sizeof &s.n]) { return s.n; }`,
		`int f(register int n, int (*cb)(int a[sizeof &n])) { return n; }`,
		`int f(register int n) { int g(int a[sizeof &n]); return n; }`,
		`int f(void) { register int n = 1; int g(int a[sizeof &n]); return n; }`,
	} {
		if _, err := parseUnitTest(t, src); err == nil || !strings.Contains(err.Error(), "cannot take address of a register object") {
			t.Errorf("got %v for %q, want register address diagnostic", err, src)
		}
	}
}

func TestRegisterPrototypeThroughBothABIs(t *testing.T) {
	requireJITHost(t)
	const source = `
static int Sum(register int n, int (*row)[sizeof &n]);
static int Sum(int n, int (*row)[sizeof(int *)]) { return *(&n) + (*row)[0]; }

extern "Go" int Entry(void) {
    int row[sizeof(int *)] = {40};
    return Sum(2, &row);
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
			assertProgramResult(t, p, "Entry", 42)
		})
	}
}
