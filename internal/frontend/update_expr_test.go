package frontend

import "testing"

func TestUpdateExpressionTrees(t *testing.T) {
	for _, tt := range []struct {
		source, node, operation string
		result, calc            CType
	}{
		{"int f(unsigned char x) { return ++x; }", "compound", "+", targetUChar, TargetIntType},
		{"int f(unsigned char x) { return x++; }", "postupdate", "+", targetUChar, TargetIntType},
		{"int f(unsigned char x) { return x <<= 2L; }", "compound", "<<", targetUChar, TargetIntType},
		{"int f(unsigned char x) { return x += 2L; }", "compound", "+", targetUChar, TargetLong},
		{"int *f(int *p) { return p--; }", "postupdate", "ptrsub", PointerTo(TargetIntType), PointerTo(TargetIntType)},
		{"int *f(int *p) { return p += 2; }", "compound", "ptradd", PointerTo(TargetIntType), PointerTo(TargetIntType)},
	} {
		f, err := parseFunctionTest(t, tt.source)
		if err != nil {
			t.Errorf("%s: %v", tt.source, err)
			continue
		}
		e := f.Body
		if e.Op != tt.node || e.Operation != tt.operation || !CompatibleCType(e.Typ, tt.result) || !CompatibleCType(e.CalcType, tt.calc) || e.Left == nil || e.Right == nil {
			t.Errorf("%s: unexpected expression %#v", tt.source, e)
		}
	}
}
