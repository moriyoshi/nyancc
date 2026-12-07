package nyancc

import "testing"

func TestStaticScalarInitializersRequireConstantExpressions(t *testing.T) {
	for _, source := range []string{
		`int n; int x = n;`,
		`int f(void); static int x = f();`,
		`int n; thread_local int x = n;`,
		`int n; int f(void) { static int x = n; return x; }`,
		`int n; auto x = n;`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted nonconstant static initializer: %s", source)
		}
	}
	for _, source := range []string{
		`int x = 1 + 2;`,
		`int x; int *p = &x;`,
		`int f(void) { static int x = 3; return x; }`,
		`int f(void) { int x = f(); return x; }`,
		`static auto x = 3;`,
	} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("rejected valid initializer %s: %v", source, err)
		}
	}
}
