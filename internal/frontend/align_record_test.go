package frontend

import "testing"

func TestAlignedRecordMembers(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   uint64
	}{
		{"unsigned long f(void) { struct S { char a; alignas(16) int b; char c; }; return sizeof(struct S); }", 32},
		{"unsigned long f(void) { union U { char a; _Alignas(long) char b; }; return alignof(union U); }", 8},
		{"unsigned long f(void) { struct S { char a; alignas(0) alignas(8) int b; }; return sizeof(struct S); }", 16},
		{"unsigned long f(void) { struct S { char a; alignas(8) struct { int b; }; }; return sizeof(struct S); }", 16},
		{"unsigned long f(void) { struct S { char a; alignas(32) int b; }; return sizeof(struct S); }", 64},
		{"unsigned long f(void) { union U { alignas(64) int x; char b; }; return alignof(union U); }", 64},
	} {
		f, err := parseFunctionTest(t, tc.source)
		if err != nil {
			t.Errorf("%s: %v", tc.source, err)
			continue
		}
		if got := f.Statements[len(f.Statements)-1].Expr.Literal; got != tc.want {
			t.Errorf("%s: got %d, want %d", tc.source, got, tc.want)
		}
	}
}
