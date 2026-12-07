package nyancc

import "testing"

func TestPointerExpressionConstraints(t *testing.T) {
	for _, source := range []string{
		"int f(int *p) { return p * 2; }",
		"int f(int *p) { return p + p; }",
		"int f(int *p, long *q) { return p == q; }",
		"int f(int *p) { return p < 0; }",
		"int f(int *p) { p = 1; return 0; }",
		"int f(int x) { return *x; }",
		"int f(void) { return &(1); }",
		"int *f(int *p, int *q) { &*p = q; return p; }",
		"int *f(int *p) { return ++(&*p); }",
		"int **f(int *p) { return &(&*p); }",
	} {
		if _, err := parseFunctionTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
