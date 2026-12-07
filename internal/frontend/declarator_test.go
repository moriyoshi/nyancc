package frontend

import (
	"testing"
)

func TestPointerArrayDeclarators(t *testing.T) {
	unit, err := parseUnitTest(t, `int *a[1 + 1][3]; int (*b)[3]; int **p; int *f(int x[2][3]); int *f(int (*x)[3]);`)
	if err != nil {
		t.Fatal(err)
	}
	a, b, p := unit.Objects[0].Typ, unit.Objects[1].Typ, unit.Objects[2].Typ
	if !a.IsArray() || a.Count != 2 || !a.Elem.IsArray() || a.Elem.Count != 3 || !a.Elem.Elem.IsPointer() {
		t.Fatalf("wrong multidimensional array: %#v", a)
	}
	if !b.IsPointer() || !b.Elem.IsArray() || b.Elem.Count != 3 {
		t.Fatalf("wrong pointer to array: %#v", b)
	}
	if !p.IsPointer() || !p.Elem.IsPointer() {
		t.Fatalf("wrong pointer depth: %#v", p)
	}
	f := unit.Declarations[0]
	if !f.Result.IsPointer() || !CompatibleCType(f.Params[0], b) {
		t.Fatalf("wrong function types: %#v", f)
	}
}

func TestFunctionDeclarators(t *testing.T) {
	unit, err := parseUnitTest(t, `typedef int F(int); F f; int (*p)(int); int (*factory(void))(int); void *vp; int use(int cb(int), int a[3]); int use(int (*cb)(int), int *a);`)
	if err != nil {
		t.Fatal(err)
	}
	if len(unit.Declarations) != 3 || len(unit.Objects) != 2 {
		t.Fatalf("unexpected declarations: %#v", unit)
	}
	p := unit.Objects[0].Typ
	if !p.IsPointer() || !p.Elem.IsFunction() || !p.Elem.Function.Result.IsInteger() {
		t.Fatalf("bad function pointer: %#v", p)
	}
	factory := unit.Declarations[1].Result
	if !factory.IsPointer() || !factory.Elem.IsFunction() {
		t.Fatalf("bad factory result: %#v", factory)
	}
	if !unit.Objects[1].Typ.Elem.IsVoid() {
		t.Fatal("expected void pointer")
	}
	if !unit.Declarations[2].Params[0].Elem.IsFunction() || !unit.Declarations[2].Params[1].IsPointer() {
		t.Fatal("parameters were not adjusted")
	}
}

func TestFunctionReturnQualifiers(t *testing.T) {
	unit, err := parseUnitTest(t, `
		typedef const int CI;
		typedef int *const CP;
		CI f(void); int f(void);
		_Atomic(int) g(void); int g(void);
		CP h(void); int *h(void);
		const int *p(void);
		CI (*fp)(void);
	`)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range unit.Declarations {
		if decl.Result.Qualifiers() != 0 {
			t.Errorf("%s retains return qualifiers: %#v", decl.Name, decl.Result)
		}
	}
	if result := unit.Declarations[3].Result; !result.IsPointer() || result.Elem.Qualifiers()&CConst == 0 {
		t.Fatalf("pointed-to qualifier was lost: %#v", result)
	}
	fp := unit.Objects[0].Typ
	if !fp.IsPointer() || !fp.Elem.IsFunction() || fp.Elem.Function.Result.Qualifiers() != 0 {
		t.Fatalf("function pointer retains return qualifiers: %#v", fp)
	}
}

func TestMixedFunctionAndObjectDeclarations(t *testing.T) {
	unit, err := parseUnitTest(t, `int f(void), x, (*p)(int), g(int);`)
	if err != nil {
		t.Fatal(err)
	}
	if len(unit.Declarations) != 2 || len(unit.Objects) != 2 {
		t.Fatalf("unexpected declaration counts: %#v", unit)
	}
}
