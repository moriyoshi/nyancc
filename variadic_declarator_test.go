package nyancc

import "testing"

func TestVariadicDeclaratorDiagnostics(t *testing.T) {
	for _, source := range []string{
		`int f(int,);`, `int f(..., int);`, `int f(int, ..., int);`,
		`int f(int ...);`, `int f(void, ...);`, `int f(, ...);`,
		`int f(int); int f(int, ...);`, `int f(...); int f(void);`,
		`int (*p)(int); int (*p)(int, ...);`,
		`typedef int F(...); F f { return 0; }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
	for _, source := range []string{`int f(int x, ...) { return x; }`, `int f(...) { return 0; }`} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("unexpected error for %q: %v", source, err)
		}
	}
}
