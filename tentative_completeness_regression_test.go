package nyancc

import (
	"strings"
	"testing"
)

func TestInternalTentativeDefinitionCompleteness(t *testing.T) {
	for _, source := range []string{
		`static int a[]; static int a[2];`,
		`struct S; static struct S s; struct S { int x; };`,
		`static int a[]; static int a[] = {1};`,
	} {
		if _, err := parseUnitTest(t, source); err == nil || !strings.Contains(err.Error(), "internal tentative object") {
			t.Errorf("%q: expected incomplete tentative definition diagnostic, got %v", source, err)
		}
	}
	for _, source := range []string{
		`int a[]; int a[2];`,
		`static int a[2]; static int a[];`,
		`static int a[] = {1};`,
		`extern int a[]; int a[2];`,
		`struct S; extern struct S s; struct S { int x; }; struct S s;`,
	} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("%q: unexpected error: %v", source, err)
		}
	}
}
