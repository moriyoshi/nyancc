package frontend

import "testing"

func TestSizeofAlignofExpressionsAndTypes(t *testing.T) {
	tests := []struct {
		source string
		value  uint64
	}{
		{"unsigned long f(void) { int a[3]; return sizeof a; }", 12},
		{"unsigned long f(void) { int a[3]; return sizeof(a); }", 12},
		{"unsigned long f(int *p) { return sizeof *p; }", 4},
		{"unsigned long f(void) { return sizeof(int (*)[3]); }", 8},
		{"unsigned long f(void) { return sizeof(int [2][3]); }", 24},
		{"unsigned long f(void) { return alignof(long [3]); }", 8},
		{"unsigned long f(void) { return _Alignof(char); }", 1},
		{"unsigned long f(void) { return sizeof(1 / 0); }", 4},
	}
	for _, tt := range tests {
		f, err := parseFunctionTest(t, tt.source)
		if err != nil {
			t.Errorf("%s: %v", tt.source, err)
			continue
		}
		e := f.Statements[len(f.Statements)-1].Expr
		if e.Op != "literal" || e.Typ != TargetULong || e.Literal != tt.value {
			t.Errorf("%s: got %#v", tt.source, e)
		}
	}
}

func TestScalarCasts(t *testing.T) {
	for _, source := range []string{
		"int f(long x) { return (int)x; }",
		"int *f(unsigned long x) { return (int *)x; }",
		"unsigned long f(int *x) { return (unsigned long)x; }",
		"long *f(int *x) { return (long *)x; }",
	} {
		f, err := parseFunctionTest(t, source)
		if err != nil {
			t.Errorf("%s: %v", source, err)
			continue
		}
		if f.Body.Op != "cast" || f.Body.Left == nil {
			t.Errorf("%s: got %#v", source, f.Body)
		}
	}
	for _, source := range []string{
		"int f(void) { return sizeof(int x); }",
		"int f(void) { return alignof(1); }",
		"int f(void) { return (int [3])0; }",
		"int f(void) { return sizeof(void); }",
	} {
		if _, err := parseFunctionTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}

func TestStringLiteralExpression(t *testing.T) {
	f, err := parseFunctionTest(t, `unsigned long f(void) { return sizeof("a" "bc"); }`)
	if err != nil {
		t.Fatal(err)
	}
	if f.Body.Literal != 4 || f.Body.Typ != TargetULong {
		t.Fatalf("unexpected sizeof: %#v", f.Body)
	}
	f, err = parseFunctionTest(t, `char *f(void) { return "a" "b"; }`)
	if err != nil {
		t.Fatal(err)
	}
	e := f.Body
	if e.Op != "decay" || e.Left.Op != "string" || !e.Left.Typ.IsArray() || len(e.Left.StringUnits) != 3 || e.Left.StringUnits[0] != 'a' || e.Left.StringUnits[1] != 'b' || e.Left.StringUnits[2] != 0 {
		t.Fatalf("unexpected string expression: %#v", e)
	}
}
