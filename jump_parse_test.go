package nyancc

import (
	"strings"
	"testing"
)

func TestJumpParsingConstraints(t *testing.T) {
	for _, src := range []string{
		`int f(void) { goto absent; }`,
		`int f(void) { x: { x:; } return 0; }`,
		`int f(void) { goto x; } int g(void) { x: return 0; }`,
		`int f(int x) { switch(x) { case 1: if (x) case 1:; } return 0; }`,
		`int f(int x) { switch(x) { default: { default:; } } return 0; }`,
	} {
		if _, err := parseUnitTest(t, src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
	for _, src := range []string{
		`int f(void) { goto x; x: } int g(void) { x: return 1; }`,
		`int f(int x) { switch(x) { case 1: switch(x) { case 1:; default:; } default:; } return 0; }`,
		`int f(void) { typedef int T; goto T; T: T x = 1; return x; }`,
	} {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestUndefinedGotoDiagnosticOrder(t *testing.T) {
	_, err := parseUnitTest(t, `int f(void) { goto first; goto second; }`)
	if err == nil || !strings.Contains(err.Error(), `"first"`) {
		t.Fatalf("expected first undefined goto diagnostic, got %v", err)
	}
}
