package nyancc

import "testing"

func TestFloatExpressionConstraints(t *testing.T) {
	for _, source := range []string{
		"int f(float x) { return x % 2; }",
		"int f(float x) { return x & 2; }",
		"int f(float x) { return x << 2; }",
		"int f(float x) { return ~x; }",
		"int f(float x) { return x %= 2; }",
		"float f(int *x) { return (float)x; }",
		"int *f(float x) { return (int *)x; }",
		"long double f(void);",
		"_Decimal64 f(void);",
		"unsigned float f(void);",
	} {
		if _, err := parseFunctionTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}

func TestFloatDeclarationsAndScalarConditions(t *testing.T) {
	for _, source := range []string{
		"float f(float x) { float y = x; if (y) y = 1.0f; return y; }",
		"double f(float x, double y) { while (x) x--; return x + y; }",
		"int f(void) { struct S { float x; double y; } s; return sizeof(s.x) + alignof(double); }",
		"int f(float x) { return !x || x && 1; }",
	} {
		if _, err := parseFunctionTest(t, source); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
}
