package frontend

import (
	"testing"
)

func TestVolatileQualifierTypes(t *testing.T) {
	unit, err := parseUnitTest(t, `volatile int x; int *volatile p; volatile int a[2];`)
	if err != nil {
		t.Fatal(err)
	}
	for _, object := range unit.Objects {
		if object.Typ.Qualifiers()&CVolatile == 0 {
			t.Errorf("%s is not volatile", object.Name)
		}
	}
	if _, err := parseUnitTest(t, `int f(volatile int *); int f(int *);`); err == nil {
		t.Fatal("accepted incompatible pointed-to qualifiers")
	}
}
