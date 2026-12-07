package frontend

import "testing"

func TestPointerExpressionTrees(t *testing.T) {
	tests := []struct{ source, op, left, right string }{
		{"int f(int *p) { return p[2]; }", "deref", "ptradd", ""},
		{"long f(int *p, int *q) { return p - q; }", "ptrdiff", "parameter", "parameter"},
		{"int *f(int *p) { return 2 + p; }", "ptradd", "parameter", "literal"},
		{"int f(int *p) { return p == 0; }", "==", "parameter", "literal"},
		{"int *f(int *p) { return p ? p : 0; }", "?:", "parameter", "parameter"},
		{"int *f(int x) { return &x; }", "addr", "parameter", ""},
	}
	for _, tt := range tests {
		f, err := parseFunctionTest(t, tt.source)
		if err != nil {
			t.Errorf("%s: %v", tt.source, err)
			continue
		}
		e := f.Body
		if e.Op != tt.op || e.Left == nil || e.Left.Op != tt.left || (tt.right != "" && (e.Right == nil || e.Right.Op != tt.right)) {
			t.Errorf("%s: unexpected tree %#v", tt.source, e)
		}
	}
}
