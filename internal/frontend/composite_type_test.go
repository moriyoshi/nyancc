package frontend

import (
	"testing"
)

func TestCompositeUnionAcrossTranslationUnits(t *testing.T) {
	left, err := parseUnitTest(t, `
union Data { struct { int (*first)[2]; }; int (*second)[]; };
extern union Data data;
`)
	if err != nil {
		t.Fatal(err)
	}
	right, err := parseUnitTest(t, `
union Data { int (*second)[3]; struct { int (*first)[]; }; };
extern union Data data;
`)
	if err != nil {
		t.Fatal(err)
	}
	a, b := left.Objects[0].Typ, right.Objects[0].Typ
	if !CompatibleExternalCType(a, b) {
		t.Fatal("unions with reordered members should be compatible across translation units")
	}
	merged := compositeCType(a, b)
	for name, want := range map[string]int{"first": 2, "second": 3} {
		field, ok := merged.member(name)
		if !ok || field.Typ.Elem.Count != want {
			t.Errorf("composite member %s has wrong array bound: %+v", name, field)
		}
	}
	for typ, name := range map[CType]string{a: "second", b: "first"} {
		field, _ := typ.member(name)
		if !field.Typ.Elem.isIncompleteArray() {
			t.Errorf("composite type changed the original bound of %s", name)
		}
	}
}
