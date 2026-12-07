package nyancc

import "testing"

func TestUpdateExpressionConstraints(t *testing.T) {
	for _, source := range []string{
		"int f(int x) { return (x + 1)++; }",
		"int f(int x) { return ++(x++); }",
		"int f(int x, int *p) { return x += p; }",
		"int *f(int *p, int *q) { return p -= q; }",
		"int *f(int *p) { return p *= 2; }",
		"int f(void) { int a[2]; return a++; }",
		"struct S; struct S *f(struct S *p) { return p++; }",
		"struct S { int x; }; int f(struct S *p) { return (*p)++; }",
		"void f(double _Complex z) { ++z; }",
		"void f(float _Complex z) { z--; }",
		"void f(void) { _Atomic(double _Complex) z = 0; --z; }",
	} {
		if _, err := parseFunctionTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
	for _, op := range []string{"+=", "-=", "*=", "/=", "%=", "&=", "^=", "|=", "<<=", ">>="} {
		source := "int f(int x) { return x " + op + " 2; }"
		if _, err := parseFunctionTest(t, source); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
}
