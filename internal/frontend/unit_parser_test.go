package frontend

import "testing"

func parseUnitTest(t *testing.T, source string) (*IntTranslationUnit, error) {
	t.Helper()
	tokens, err := LexSource(source + "\n")
	if err != nil {
		t.Fatal(err)
	}
	return ParseIntTranslationUnit(tokens)
}

func TestIntTranslationUnitCallsAndRedeclarations(t *testing.T) {
	unit, err := parseUnitTest(t, `static unsigned long f(int, unsigned char);
 extern unsigned long f(int x, unsigned char y);
 int g(void) { return f(2, 3); }
 unsigned long f(int x, unsigned char y) { return x ? f(x - 1, y) : y; }`)
	if err != nil {
		t.Fatal(err)
	}
	if len(unit.Declarations) != 2 {
		t.Fatalf("declarations: %d", len(unit.Declarations))
	}
	f, g := unit.Declarations[0], unit.Declarations[1]
	if !f.Internal || f.Result != TargetULong || len(f.Params) != 2 || f.Params[1] != targetUChar || f.Definition == nil {
		t.Fatalf("bad declaration: %#v", f)
	}
	call := g.Definition.Body
	if call.Op != "call" || call.Callee != f || call.Typ != TargetULong || len(call.Arguments) != 2 {
		t.Fatalf("bad call: %#v", call)
	}
	recursive := f.Definition.Body.Right
	if recursive.Op != "call" || recursive.Callee != f {
		t.Fatalf("bad recursive call: %#v", recursive)
	}
}

func TestIntTranslationUnitVisibilityAndShadowing(t *testing.T) {
	unit, err := parseUnitTest(t, `int f(void); int g(int f) { return f; } int f(void) { return 1; }`)
	if err != nil {
		t.Fatal(err)
	}
	if unit.Declarations[1].Definition.Body.Op != "parameter" {
		t.Fatal("parameter did not shadow function")
	}
	if _, err := parseUnitTest(t, `int f(void); int g(int f) { return f(); }`); err == nil {
		t.Fatal("accepted call through integer parameter")
	}
}

func TestIntTranslationUnitObjects(t *testing.T) {
	unit, err := parseUnitTest(t, `extern int a; int a; int a = 3; extern int a;
 static unsigned long b, c = 5;
 extern unsigned long b;
 int f(int a) { b = a; return b + c; }`)
	if err != nil {
		t.Fatal(err)
	}
	if len(unit.Objects) != 3 {
		t.Fatalf("objects: %d", len(unit.Objects))
	}
	a, b, c := unit.Objects[0], unit.Objects[1], unit.Objects[2]
	if a.Initializer == nil || a.tentative || a.Internal || b.Typ != TargetULong || !b.Internal || !b.tentative || c.Initializer == nil || !c.Internal {
		t.Fatalf("bad objects: %#v %#v %#v", a, b, c)
	}
	body := unit.Declarations[0].Definition.Statements
	assign := body[0].Expr
	if assign.Op != "=" || assign.Left.Op != "object" || assign.Left.Object != b || assign.Right.Op != "parameter" {
		t.Fatalf("bad assignment: %#v", assign)
	}
	if body[1].Expr.Left.Object != b || body[1].Expr.Right.Object != c {
		t.Fatal("wrong objects referenced")
	}
}

func TestIntTranslationUnitObjectDeclarations(t *testing.T) {
	unit, err := parseUnitTest(t, `extern int x; int *y = &x; int x;`)
	if err != nil {
		t.Fatal(err)
	}
	if len(unit.Objects) != 2 || !unit.Objects[0].tentative {
		t.Fatalf("bad declarations: %#v", unit.Objects)
	}
	init := unit.Objects[1].Initializer
	if init == nil || init.Op != "addr" || init.Left.Object != unit.Objects[0] {
		t.Fatalf("bad declarations: %#v", unit.Objects)
	}
	for _, source := range []string{
		`int f(void) { return x; } int x;`,
		`int x; unsigned x;`,
		`int x = 1; int x = 2;`,
		`int x; static int x;`,
		`static int x; int x;`,
		`int x; int x(void);`,
		`int x(void); int x;`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
	if _, err := parseFunctionTest(t, `int x; int f(void) { return 0; }`); err == nil {
		t.Fatal("legacy parser accepted object")
	}
}
