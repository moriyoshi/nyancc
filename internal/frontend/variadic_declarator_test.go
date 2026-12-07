package frontend

import "testing"

func TestVariadicDeclarators(t *testing.T) {
	unit, err := parseUnitTest(t, `typedef int F(int, ...); F f; int f(int x, ...); int only(...); int (*p)(...); int apply(int cb(int, ...));`)
	if err != nil {
		t.Fatal(err)
	}
	if !unit.Declarations[0].Variadic || len(unit.Declarations[0].Params) != 1 || !unit.Declarations[1].Variadic || len(unit.Declarations[1].Params) != 0 {
		t.Fatalf("bad function declarations: %#v", unit.Declarations)
	}
	if !unit.Objects[0].Typ.Elem.Function.Variadic || !unit.Declarations[2].Params[0].Elem.Function.Variadic {
		t.Fatal("variadic flag missing from nested function type")
	}
}
