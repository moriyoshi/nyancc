package frontend

import "testing"

func TestQualifierDeclarations(t *testing.T) {
	unit, err := parseUnitTest(t, `typedef int *P; const P a; int const * restrict * const p; unsigned const long x; typedef int A[2]; const A arr; int f(const int x); int f(int x) { return x; }`)
	if err != nil {
		t.Fatal(err)
	}
	a, p, x, arr := unit.Objects[0].Typ, unit.Objects[1].Typ, unit.Objects[2].Typ, unit.Objects[3].Typ
	if a.Qualifiers()&CConst == 0 || !a.IsPointer() || a.Elem.Qualifiers() != 0 {
		t.Fatalf("typedef qualifier: %#v", a)
	}
	if p.Qualifiers()&CConst == 0 || p.Elem.Qualifiers()&CRestrict == 0 || p.Elem.Elem.Qualifiers()&CConst == 0 {
		t.Fatalf("pointer qualifiers: %#v", p)
	}
	if x.Qualifiers()&CConst == 0 || arr.Elem.Qualifiers()&CConst == 0 {
		t.Fatalf("base/array qualifiers: %#v %#v", x, arr)
	}
}
