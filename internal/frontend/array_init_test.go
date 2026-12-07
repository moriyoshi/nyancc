package frontend

import "testing"

func TestArrayInitializers(t *testing.T) {
	u, err := parseUnitTest(t, `int a[3][2] = {{1,2}, [2] = {3}}; int b[3] = {}; int f(void) { int a[3] = {[1] = 4, 5}; return 0; }`)
	if err != nil {
		t.Fatal(err)
	}
	a := u.Objects[0].ArrayInit
	if len(a) != 3 || a[0].Offset != 0 || a[1].Offset != 4 || a[2].Offset != 16 {
		t.Fatalf("nested initialization: %#v", a)
	}
	if u.Objects[1].ArrayInit == nil || len(u.Objects[1].ArrayInit) != 0 {
		t.Fatal("empty initializer not preserved")
	}
	local := u.Declarations[0].Definition.Statements[0].ArrayInit
	if len(local) != 2 || local[0].Offset != 4 || local[1].Offset != 8 {
		t.Fatalf("local initializer: %#v", local)
	}
}

func TestArrayInitializerOverride(t *testing.T) {
	u, err := parseUnitTest(t, `int a[2][2] = {{1,2}, [0] = {3}, [1][1] = 4, [1][1] = 5};`)
	if err != nil {
		t.Fatal(err)
	}
	a := u.Objects[0].ArrayInit
	if len(a) != 2 || a[0].Offset != 0 || a[0].Expr.Literal != 3 || a[1].Offset != 12 || a[1].Expr.Literal != 5 {
		t.Fatalf("overrides: %#v", a)
	}
}

func TestStringArrayInitializers(t *testing.T) {
	u, err := parseUnitTest(t, `char a[2] = "ab"; unsigned char b[4] = {"x"};`)
	if err != nil {
		t.Fatal(err)
	}
	if a := u.Objects[0].ArrayInit; len(a) != 2 || a[0].Expr.Literal != 'a' || a[1].Expr.Literal != 'b' {
		t.Fatalf("a: %#v", a)
	}
	if b := u.Objects[1].ArrayInit; len(b) != 2 || b[0].Expr.Literal != 'x' || b[1].Expr.Literal != 0 {
		t.Fatalf("b: %#v", b)
	}
	for _, s := range []string{`char a[1] = "ab";`, `int a[2] = "a";`} {
		if _, err := parseUnitTest(t, s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestIncompleteArrayInitializers(t *testing.T) {
	u, err := parseUnitTest(t, `typedef int A[]; extern int a[]; int a[] = {[5]=1, [2]=2, 3}; char s[] = "hi"; int t[]; int f(int x[]) { A local = {1,2}; return sizeof local; }`)
	if err != nil {
		t.Fatal(err)
	}
	if u.Objects[0].Typ.Count != 6 || u.Objects[1].Typ.Count != 3 || u.Objects[2].Typ.Count != 1 {
		t.Fatalf("wrong inferred bounds: %d %d %d", u.Objects[0].Typ.Count, u.Objects[1].Typ.Count, u.Objects[2].Typ.Count)
	}
	local := u.Declarations[0].Definition.Locals[0]
	if local.Typ.Count != 2 {
		t.Fatalf("local bound: %d", local.Typ.Count)
	}
	if !u.Declarations[0].Params[0].IsPointer() {
		t.Fatal("array parameter was not adjusted")
	}
}

func TestAggregateInitializerContinuation(t *testing.T) {
	u, err := parseUnitTest(t, `
 int a[][2] = {1, 2, 3, 4};
 struct S { int a[3]; int b; } s = {.a[1] = 5, 6, 7};
 struct S t[2] = {[0].a[1] = 1, 2, 3, 4, 5};
 struct T { char s[4]; int x; } z[2] = {"ab", 9, "c", 10};
 union U { struct S s; long l; } q = {.s.a[1] = 1, 2, 3};
 `)
	if err != nil {
		t.Fatal(err)
	}
	if u.Objects[0].Typ.Count != 2 {
		t.Fatalf("inferred count %d", u.Objects[0].Typ.Count)
	}
	for i, want := range [][]int{{0, 4, 8, 12}, {4, 8, 12}, {4, 8, 12, 16, 20}, {0, 1, 2, 4, 8, 9, 12}, {4, 8, 12}} {
		got := u.Objects[i].ArrayInit
		if len(got) != len(want) {
			t.Fatalf("object %d: %#v", i, got)
		}
		for j, off := range want {
			if got[j].Offset != off {
				t.Fatalf("object %d element %d: got %d want %d", i, j, got[j].Offset, off)
			}
		}
	}
}

func TestAggregateExpressionPartialOverride(t *testing.T) {
	u, err := parseUnitTest(t, `
 struct S { int a[2]; int y; unsigned b:3, c:3; };
 struct W { struct S s; };
 int f(void) {
   struct S source = {{1,2},3,4,5};
   struct W w = {.s=source, .s.y=9};
   struct W x = {.s=source, .s.a={9}};
   struct W z = {.s=source, .s.y={}, .s.b={}};
   return 0;
 }`)
	if err != nil {
		t.Fatal(err)
	}
	stmts := u.Declarations[0].Definition.Statements
	w := stmts[1].ArrayInit
	if len(w) != 2 || !w[0].Typ.IsRecord() || w[1].Offset != 8 || w[1].Clear {
		t.Fatalf("scalar override: %#v", w)
	}
	x := stmts[2].ArrayInit
	if len(x) != 3 || !x[0].Typ.IsRecord() || !x[1].Clear || x[1].Offset != 0 || x[1].Typ.Size() != 8 || x[2].Offset != 0 {
		t.Fatalf("braced override: %#v", x)
	}
	z := stmts[3].ArrayInit
	if len(z) != 3 || !z[1].Clear || z[1].Offset != 8 || !z[2].Clear || z[2].Field == nil || z[2].Field.Name != "b" {
		t.Fatalf("empty overrides: %#v", z)
	}
}
