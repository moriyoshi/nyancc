package frontend

import "testing"

func TestBitFieldExpressionPromotions(t *testing.T) {
	for _, tc := range []struct {
		expr string
		op   string
		typ  CType
	}{
		{"p->n + 1", "+", TargetIntType},
		{"p->n << 1", "<<", TargetIntType},
		{"+p->n", "+", TargetIntType},
		{"p->n ? p->n : 1", "?:", TargetIntType},
		{"p->n += 1", "compound", TargetUInt},
		{"p->n++", "postupdate", TargetUInt},
		{"p->wide + 1", "+", TargetUInt},
	} {
		src := "struct S { unsigned int n:3; unsigned int wide:32; }; int f(struct S *p) { return " + tc.expr + "; }"
		f, err := parseFunctionTest(t, src)
		if err != nil {
			t.Errorf("%s: %v", tc.expr, err)
			continue
		}
		e := f.Body
		if e.Op != tc.op || !CompatibleCType(e.Typ, tc.typ) {
			t.Errorf("%s: got %s %s", tc.expr, e.Op, e.Typ.Name)
		}
		if (tc.op == "compound" || tc.op == "postupdate") && e.CalcType != TargetIntType {
			t.Errorf("%s: calculation type %s", tc.expr, e.CalcType.Name)
		}
	}
}

func TestBitFieldPromotionsAtCallAndSwitch(t *testing.T) {
	u, err := parseUnitTest(t, `struct S { unsigned int n:3; unsigned int wide:32; }; int v(...); int f(struct S *p) { return v(p->n, p->wide); }`)
	if err != nil {
		t.Fatal(err)
	}
	args := u.Declarations[len(u.Declarations)-1].Definition.Body.Arguments
	if len(args) != 2 || args[0].Op != "cast" || args[0].Typ != TargetIntType || args[0].Left.Op != "member" || args[0].Left.Typ != TargetUInt || args[1].Typ != TargetUInt {
		t.Fatalf("unexpected promoted arguments: %#v", args)
	}
	f, err := parseFunctionTest(t, `struct S { unsigned int n:3; }; int f(struct S *p) { switch (p->n) { case -1: break; } return 0; }`)
	if err != nil {
		t.Fatal(err)
	}
	if expr := f.Statements[0].Expr; expr.Op != "cast" || expr.Typ != TargetIntType || expr.Left.Typ != TargetUInt {
		t.Fatalf("unexpected switch control: %#v", expr)
	}
}

func TestEnumBitFieldPromotions(t *testing.T) {
	prefix := `enum E : unsigned int { A = 1 }; struct S { enum E n:3; enum E wide:32; }; `
	for _, tc := range []struct{ expr, expected string }{
		{`+p->n`, `int`},
		{`p->n + 1`, `int`},
		{`p->n << 1`, `int`},
		{`+p->wide`, `unsigned int`},
	} {
		src := prefix + `int f(struct S *p) { return _Generic(` + tc.expr + `, ` + tc.expected + `: 1, default: 0); }`
		f, err := parseFunctionTest(t, src)
		if err != nil {
			t.Fatalf("%s: %v", tc.expr, err)
		}
		if f.Body.Op != "literal" || f.Body.Literal != 1 {
			t.Errorf("%s: wrong promoted type", tc.expr)
		}
	}
	u, err := parseUnitTest(t, prefix+`int v(...); int f(struct S *p) { return v(p->n); }`)
	if err != nil {
		t.Fatal(err)
	}
	arg := u.Declarations[len(u.Declarations)-1].Definition.Body.Arguments[0]
	if arg.Typ != TargetIntType {
		t.Errorf("variadic argument has type %s, want int", arg.Typ.Name)
	}
}
