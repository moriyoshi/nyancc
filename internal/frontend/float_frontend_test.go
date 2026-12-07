package frontend

import "testing"

func TestFloatExpressionTypes(t *testing.T) {
	for _, tt := range []struct {
		source, op string
		typ, calc  CType
	}{
		{"float f(float x) { return +x; }", "+", TargetFloat, CType{}},
		{"double f(float x, int y) { return x + y; }", "+", TargetFloat, CType{}},
		{"double f(float x, double y) { return x * y; }", "*", TargetDouble, CType{}},
		{"int f(float x, double y) { return x < y; }", "<", TargetIntType, CType{}},
		{"double f(float x, double y) { return x ? x : y; }", "?:", TargetDouble, CType{}},
		{"float f(float x) { return x += 1.0; }", "compound", TargetFloat, TargetDouble},
		{"float f(float x) { return x++; }", "postupdate", TargetFloat, TargetFloat},
		{"float f(void) { return 1.25f; }", "float", TargetFloat, CType{}},
		{"double f(int x) { return (double)x; }", "cast", TargetDouble, CType{}},
	} {
		f, err := parseFunctionTest(t, tt.source)
		if err != nil {
			t.Errorf("%s: %v", tt.source, err)
			continue
		}
		e := f.Body
		if e.Op != tt.op || !CompatibleCType(e.Typ, tt.typ) || ((tt.op == "compound" || tt.op == "postupdate") && !CompatibleCType(e.CalcType, tt.calc)) {
			t.Errorf("%s: unexpected expression %#v", tt.source, e)
		}
	}
}
