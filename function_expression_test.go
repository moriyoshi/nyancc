package nyancc

import "testing"

func TestFunctionAndVoidExpressionConstraints(t *testing.T) {
	for _, src := range []string{
		`int f(int (*p)(int)) { return p(); }`,
		`int f(int (*p)(int)) { return p(1, 2); }`,
		`int f(int (*p)(int)) { return p + 1 != 0; }`,
		`int f(int (*p)(int), int (*q)(int)) { return p < q; }`,
		`int f(void) { return (int)(void)1; }`,
		`int f(void) { return sizeof(void); }`,
		`int g(void); int f(void) { return sizeof(g); }`,
	} {
		if _, err := parseUnitTest(t, src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
	for _, src := range []string{
		`int f(int *p) { void *q = p; int *r = q; return r == p; }`,
		`int f(int *p, void *q) { return p == q; }`,
		`int f(int *p) { return &*p == p; }`,
		`int g(int); int (*f(void))(int) { return &g; }`,
		`int f(void) { (void)1; return 0; }`,
	} {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}
