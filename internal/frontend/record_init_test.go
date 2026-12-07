package frontend

import "testing"

func TestRecordInitializers(t *testing.T) {
	u, err := parseUnitTest(t, `
 struct S { int a; int b[2]; int c; };
 struct S a = {1, {2, 3}, 4};
 struct S b = {.b[1] = 7, .a = 8, .c = 9};
 struct S empty = {};
 struct S list[2] = {[1].b[0] = 6};
 `)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range [][]int{{0, 4, 8, 12}, {8, 0, 12}, {}, {20}} {
		got := u.Objects[i].ArrayInit
		if got == nil || len(got) != len(want) {
			t.Fatalf("object %d: %#v", i, got)
		}
		for j, off := range want {
			if got[j].Offset != off {
				t.Fatalf("object %d element %d: offset %d, want %d", i, j, got[j].Offset, off)
			}
		}
	}
}

func TestUnionInitializerOverrides(t *testing.T) {
	u, err := parseUnitTest(t, `
 union U { struct { int a; int b; } pair; long value; };
 union U u = {.pair.a = 1, .pair.b = 2, .value = 3, .pair.b = 4};
 union U v = {{5, 6}};
 `)
	if err != nil {
		t.Fatal(err)
	}
	a := u.Objects[0].ArrayInit
	if len(a) != 1 || a[0].Offset != 4 || a[0].Expr.Literal != 4 {
		t.Fatalf("union overrides: %#v", a)
	}
	b := u.Objects[1].ArrayInit
	if len(b) != 2 || b[0].Offset != 0 || b[1].Offset != 4 {
		t.Fatalf("default member: %#v", b)
	}
}
