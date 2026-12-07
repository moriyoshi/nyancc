package nyancc

import "testing"

func TestRecordInitializerDiagnostics(t *testing.T) {
	for _, source := range []string{
		`struct S { int a; } s = {.missing = 1};`,
		`struct S { int a; } s = {1, 2};`,
		`union U { int a; int b; } u = {1, 2};`,
		`struct S { int a; } s = {[0] = 1};`,
		`int a[2] = {.a = 1};`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}
