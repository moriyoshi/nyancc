package frontend

import "testing"

func TestCompoundLiteralParsing(t *testing.T) {
	source := `
struct Pair { int a, b; };
int *global = (int[]){ 2, 3 };
int f(int n) {
    int *p = (int[]){ n, 4 };
    typeof((struct Pair){1, 2}) pair = (struct Pair){3, 4};
    (struct Pair){1, 2}.b = 7;
    return sizeof (int[]){1, 2, 3} + ((int[]){6, 7})[1] + (static int){5} + pair.a + *p;
}`
	unit, err := parseUnitTest(t, source)
	if err != nil {
		t.Fatal(err)
	}
	if len(unit.Objects) != 3 {
		t.Fatalf("expected global and two static literal objects, got %d", len(unit.Objects))
	}
	if !unit.Objects[1].Internal || unit.Objects[1].Typ.Count != 2 || !unit.Objects[2].Internal {
		t.Fatal("incorrect static compound literal objects")
	}
	fn := unit.Declarations[0].Definition
	var addressable int
	for _, local := range fn.Locals {
		if local.Addressable {
			addressable++
		}
	}
	if addressable < 4 {
		t.Fatalf("expected synthetic addressable locals, got %d", addressable)
	}
}

func TestCompoundLiteralPrototypeScope(t *testing.T) {
	source := `
extern int f(void);
void g(int a[sizeof (int){f()}]);
int h(void) {
    int (*p)(int [sizeof (int){f()}]);
    return sizeof p;
}`
	unit, err := parseUnitTest(t, source)
	if err != nil {
		t.Fatal(err)
	}
	if len(unit.Objects) != 0 {
		t.Fatalf("prototype literals created %d static objects", len(unit.Objects))
	}
	if len(unit.Declarations[2].Definition.Locals) != 1 {
		t.Fatal("prototype literal allocated a local object")
	}
}

func TestStaticCompoundLiteralPrototypeInitializer(t *testing.T) {
	unit, err := parseUnitTest(t, `void f(int a[sizeof (static char *){"nyancc"}]);`)
	if err != nil {
		t.Fatal(err)
	}
	if len(unit.Objects) != 0 {
		t.Fatal("static prototype literal created an object")
	}
	if _, err := parseUnitTest(t, `int f(void); void g(int a[sizeof (static int){f()}]);`); err == nil {
		t.Fatal("accepted nonconstant static initializer in prototype scope")
	}
}
