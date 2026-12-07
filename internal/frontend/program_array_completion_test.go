package frontend

import (
	"strings"
	"testing"
)

func TestCompositeArrayBounds(t *testing.T) {
	if _, err := parseUnitTest(t, `
extern int (*a)[];
extern int (*a)[3];
int (*f(void))[];
int (*f(void))[3];
static_assert(sizeof(*a) == 3*sizeof(int));
static_assert(sizeof(*f()) == 3*sizeof(int));
`); err != nil {
		t.Fatal(err)
	}
	for _, declarations := range [][]string{
		{"extern int (*a)[];", "extern int (*a)[3];", "extern int (*a)[4];"},
		{"int f(int (*)[]);", "int f(int (*)[3]);", "int f(int (*)[4]);"},
	} {
		var units []*IntTranslationUnit
		for _, source := range declarations {
			unit, err := parseUnitTest(t, source)
			if err != nil {
				t.Fatal(err)
			}
			units = append(units, unit)
		}
		if _, err := LinkIntTranslationUnits(units); err == nil || !strings.Contains(err.Error(), "conflicting types") {
			t.Errorf("linking %v: %v", declarations, err)
		}
	}
}
