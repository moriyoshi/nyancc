package frontend

import (
	"testing"
)

func TestAutomaticVLADeclarationParsing(t *testing.T) {
	for _, tc := range []struct {
		decl        string
		initialized bool
	}{
		{`int a[n];`, false},
		{`int a[n] = {};`, true},
		{`register int a[n] = {};`, true},
		{`alignas(32) int a[2][n] = {};`, true},
		{`typedef int A[n]; A a = {};`, true},
	} {
		f, err := parseFunctionTest(t, `int f(int n) { `+tc.decl+` return 0; }`)
		if err != nil {
			t.Errorf("%s: %v", tc.decl, err)
			continue
		}
		var decl *IntStatement
		for _, stmt := range f.Statements {
			if stmt.Op == "decl" {
				decl = stmt
			}
		}
		if decl == nil || !decl.Typ.IsVLA() || decl.Typ.Size() != 0 || (decl.ArrayInit != nil) != tc.initialized || len(decl.ArrayInit) != 0 {
			t.Errorf("%s: unexpected declaration %#v", tc.decl, decl)
		}
	}
}
