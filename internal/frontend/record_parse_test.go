package frontend

import "testing"

func TestRecordDeclarationScopesAndLayout(t *testing.T) {
	for _, tt := range []struct {
		source string
		value  uint64
	}{
		{"unsigned long f(void) { struct S { char a; long b; int c[2]; }; return sizeof(struct S); }", 24},
		{"unsigned long f(void) { union U { char a; long b; }; return sizeof(union U); }", 8},
		{"unsigned long f(void) { struct S; struct S { struct S *next; int n; }; return sizeof(struct S); }", 16},
		{"unsigned long f(void) { struct S { int n; }; { struct S; struct S { long n; }; } return sizeof(struct S); }", 4},
		{"unsigned long f(void) { struct { struct { int x; } v[2]; } a; return sizeof a; }", 8},
	} {
		f, err := parseFunctionTest(t, tt.source)
		if err != nil {
			t.Errorf("%s: %v", tt.source, err)
			continue
		}
		e := f.Statements[len(f.Statements)-1].Expr
		if e.Literal != tt.value {
			t.Errorf("%s: got size %d, want %d", tt.source, e.Literal, tt.value)
		}
	}
}
