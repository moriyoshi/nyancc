package frontend

import "testing"

func TestControlExpressionPrecedenceAndTypes(t *testing.T) {
	f, err := parseFunctionTest(t, "int f(unsigned char x, unsigned long y) { return !x || x + 1 << 2 < y && x == 2 ? x : y ? 3 : 4; }")
	if err != nil {
		t.Fatal(err)
	}
	e := f.Body
	if e.Op != "?:" || e.Typ != TargetIntType || e.Left.Op != "||" ||
		e.Left.Left.Op != "!" || e.Left.Left.Typ != TargetIntType ||
		e.Left.Right.Op != "&&" || e.Left.Right.Left.Op != "<" ||
		e.Left.Right.Left.Left.Op != "<<" || e.Left.Right.Left.Left.Typ != TargetIntType ||
		e.Left.Right.Left.Left.Left.Op != "+" || e.Left.Right.Right.Op != "==" ||
		e.Otherwise.Op != "?:" {
		t.Fatalf("unexpected control expression: %#v", e)
	}
	f, err = parseFunctionTest(t, "int f(int a, unsigned long b) { return a ? a : b; }")
	if err != nil {
		t.Fatal(err)
	}
	if f.Body.Typ != TargetULong {
		t.Fatalf("conditional type: %#v", f.Body.Typ)
	}
}

func TestStatementsAndDanglingElse(t *testing.T) {
	f, err := parseFunctionTest(t, "int f(int x) { ; x; if (x) if (x - 1) return 1; else { return 2; } return 3; }")
	if err != nil {
		t.Fatal(err)
	}
	if f.Body != nil || len(f.Statements) != 4 {
		t.Fatalf("unexpected function: %#v", f)
	}
	outer := f.Statements[2]
	if f.Statements[0].Op != "empty" || f.Statements[1].Op != "expr" ||
		outer.Op != "if" || outer.ElseBranch != nil ||
		outer.ThenBranch.Op != "if" || outer.ThenBranch.ElseBranch.Op != "block" ||
		outer.ThenBranch.ElseBranch.Statements[0].Op != "return" {
		t.Fatalf("unexpected statements: %#v", outer)
	}
}
func TestLocalsAssignmentsAndLoops(t *testing.T) {
	f, err := parseFunctionTest(t, "int f(int p) { unsigned char x = 1, y = x; while (p) { int x = y; if (x) break; p = p - 1; continue; } return p = x = y; }")
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Locals) != 3 || len(f.Statements) != 4 {
		t.Fatalf("unexpected function: %#v", f)
	}
	x, y, loop := f.Statements[0], f.Statements[1], f.Statements[2]
	if x.Op != "decl" || x.Local != 0 || x.Typ != targetUChar || y.Expr.Op != "local" || y.Expr.Local != 0 {
		t.Fatalf("unexpected declarations: %#v %#v", x, y)
	}
	if loop.Op != "while" || loop.ThenBranch.Op != "block" ||
		loop.ThenBranch.Statements[0].Local != 2 || loop.ThenBranch.Statements[1].ThenBranch.Op != "break" ||
		loop.ThenBranch.Statements[3].Op != "continue" {
		t.Fatalf("unexpected loop: %#v", loop)
	}
	e := f.Statements[3].Expr
	if e.Op != "=" || e.Typ != TargetIntType || e.Left.Op != "parameter" ||
		e.Right.Op != "=" || e.Right.Typ != targetUChar || e.Right.Left.Local != 0 {
		t.Fatalf("unexpected assignment: %#v", e)
	}
}

func TestAssignmentConditionalPrecedence(t *testing.T) {
	f, err := parseFunctionTest(t, "int f(int a, int b, int c) { return a = b ? a = c : b; }")
	if err != nil {
		t.Fatal(err)
	}
	e := f.Body
	if e.Op != "=" || e.Right.Op != "?:" || e.Right.Right.Op != "=" || e.Right.Otherwise.Op != "parameter" {
		t.Fatalf("unexpected tree: %#v", e)
	}
}
