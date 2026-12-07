package nyancc

import "testing"

func TestFlexibleRecordConstraints(t *testing.T) {
	for _, source := range []string{
		"int f(void) { struct S { int n; double a[]; }; union U { struct S s; int n; }; union U u; return sizeof u; }",
		"int f(void) { struct S { int n; int a[]; }; struct T { struct S *p; }; return sizeof(struct T); }",
	} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("rejected %s: %v", source, err)
		}
	}
	for _, source := range []string{
		"int f(void) { struct S { int a[]; }; return 0; }",
		"int f(void) { struct S { int : 1; int a[]; }; return 0; }",
		"int f(void) { struct S { int n; int a[]; int b; }; return 0; }",
		"int f(void) { union U { int n; int a[]; }; return 0; }",
		"int f(void) { struct S { int n; int a[]; }; struct T { struct S s; }; return 0; }",
		"int f(void) { struct S { int n; int a[]; }; union U { struct S s; }; union V { union U u; }; struct T { union V v; }; return 0; }",
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
