package nyancc

import "testing"

func TestForAndDoScopesAndErrors(t *testing.T) {
	for _, source := range []string{
		`int f(void) { for (int i = 0; i < 1; i = i + 1) ; return i; }`,
		`int f(void) { for (int i = 0; i < 1; i = i + 1) ; break; return 0; }`,
		`int f(void) { do ; while (1) return 0; }`,
		`int f(void) { struct S { int x; } s; for (; s; ) ; return 0; }`,
		`int f(void) { struct S { int x; } s; do ; while (s); return 0; }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
	if _, err := parseUnitTest(t, `int f(void) { for (struct S { int x; } *p = 0; p; ) break; struct S { long x; } s; return sizeof s; }`); err != nil {
		t.Fatal(err)
	}
}
