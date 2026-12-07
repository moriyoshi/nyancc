package frontend

import (
	"strings"
	"testing"
)

func TestVariadicFunctionLinkageConflict(t *testing.T) {
	a, err := parseUnitTest(t, `int f(int);`)
	if err != nil {
		t.Fatal(err)
	}
	b, err := parseUnitTest(t, `int f(int, ...);`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LinkIntTranslationUnits([]*IntTranslationUnit{a, b}); err == nil || !strings.Contains(err.Error(), "conflicting types") {
		t.Fatalf("unexpected linker result: %v", err)
	}
}
