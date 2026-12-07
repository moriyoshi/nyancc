package frontend

import "testing"

func TestComplexTypeLayoutAndConversions(t *testing.T) {
	for _, tc := range []struct {
		component   CType
		size, align int
	}{
		{TargetFloat, 8, 4}, {TargetDouble, 16, 8}, {LongDoubleType(TargetFor("amd64")), 32, 16},
	} {
		typ := ComplexType(tc.component)
		if !typ.IsArithmetic() || !typ.IsComplex() || typ.IsFloating() || !typ.IsMemoryValue() || typ.Size() != tc.size || typ.Align() != tc.align || !CompatibleCType(typ.ComplexComponent(), tc.component) {
			t.Errorf("bad complex type: %#v", typ)
		}
		if atomic, err := qualifyCType(typ, CAtomic); err != nil || !atomic.AtomicUsesRuntime() {
			t.Errorf("atomic complex type: %#v, %v", atomic, err)
		}
	}
	if got := CommonArithmeticType(ComplexType(TargetFloat), TargetDouble); !CompatibleCType(got, ComplexType(TargetDouble)) {
		t.Errorf("common type: %#v", got)
	}
	for _, source := range []string{
		"float _Complex f(float _Complex x) { return +x; }",
		"double _Complex f(float _Complex x, double y) { return x + y; }",
		"int f(double _Complex x) { return !x || x == 0; }",
		"float _Complex f(float _Complex x) { return x += 1; }",
		"double _Complex f(int x, double _Complex y) { return x ? x : y; }",
		"int f(void) { return sizeof(float _Complex) == 8 && alignof(double _Complex) == 8; }",
	} {
		if _, err := parseFunctionTest(t, source); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
	for _, source := range []string{
		"int f(float _Complex x) { return x < 1; }",
		"int f(float _Complex x) { return x % 1; }",
		"int f(float _Complex x) { return ~x; }",
		"int *f(float _Complex x) { return (int *)x; }",
		"float _Complex f(int *x) { return (float _Complex)x; }",
		"unsigned float _Complex f(void);",
	} {
		if _, err := parseFunctionTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
