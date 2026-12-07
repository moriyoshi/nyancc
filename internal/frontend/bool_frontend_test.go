package frontend

import "testing"

func TestBoolFrontend(t *testing.T) {
	for _, tt := range []struct {
		source string
		op     string
		typ    CType
		value  uint64
	}{
		{"bool f(void) { return true; }", "literal", TargetBool, 1},
		{"_Bool f(void) { return false; }", "literal", TargetBool, 0},
		{"int f(bool x) { return x + true; }", "+", TargetIntType, 0},
		{"bool f(int *p) { return p; }", "parameter", PointerTo(TargetIntType), 0},
		{"int f(void) { return sizeof(bool); }", "literal", TargetULong, 1},
	} {
		f, err := parseFunctionTest(t, tt.source)
		if err != nil {
			t.Errorf("%s: %v", tt.source, err)
			continue
		}
		if f.Body.Op != tt.op || !CompatibleCType(f.Body.Typ, tt.typ) || (tt.op == "literal" && f.Body.Literal != tt.value) {
			t.Errorf("%s: unexpected expression %#v", tt.source, f.Body)
		}
	}
	for _, source := range []string{
		"bool int f(void) { return 0; }", "unsigned bool f(void) { return 0; }", "_Bool bool f(void) { return 0; }", "bool bool f(void) { return 0; }", "long _Bool f(void) { return 0; }",
	} {
		if _, err := parseFunctionTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
