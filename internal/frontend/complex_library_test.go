package frontend

import (
	"testing"
)

func TestComplexLibraryBuiltinTypes(t *testing.T) {
	for _, tc := range []struct {
		source, op string
		typ        CType
	}{
		{"float f(float _Complex x) { return __nyancc_cimag(x); }", "complex_cimag", TargetFloat},
		{"float _Complex f(float _Complex x) { return __nyancc_conj(x); }", "complex_conj", ComplexType(TargetFloat)},
		{"double _Complex f(double _Complex x) { return __nyancc_cproj(x); }", "complex_cproj", ComplexType(TargetDouble)},
	} {
		fn, err := parseFunctionTest(t, tc.source)
		if err != nil {
			t.Errorf("%s: %v", tc.source, err)
			continue
		}
		if fn.Body.Op != tc.op || !CompatibleCType(fn.Body.Typ, tc.typ) {
			t.Errorf("%s: got %#v", tc.source, fn.Body)
		}
	}
	if _, err := parseFunctionTest(t, "double f(double x) { return __nyancc_cimag(x); }"); err == nil {
		t.Error("accepted real operand")
	}
}
