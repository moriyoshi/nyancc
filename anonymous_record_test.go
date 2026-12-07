package nyancc

import "testing"

func TestAnonymousRecordMembers(t *testing.T) {
	for _, source := range []string{
		"int f(void) { struct S { char c; union { struct { int x; int y; }; long z; }; }; struct S s; return sizeof s + __nyancc_offsetof(struct S, y); }",
		"int f(void) { struct S { struct { int i; }; int a[]; }; return sizeof(struct S); }",
		"int f(void) { struct S { const struct { int x; }; }; struct S s; return s.x; }",
	} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("rejected %s: %v", source, err)
		}
	}
	for _, source := range []string{
		"int f(void) { struct S { struct T { int x; }; }; return 0; }",
		"int f(void) { struct T { int x; }; struct S { struct T; }; return 0; }",
		"int f(void) { typedef struct { int x; } T; struct S { T; }; return 0; }",
		"int f(void) { struct S { int x; union { int x; }; }; return 0; }",
		"int f(void) { struct S { struct { int x; }; union { int x; }; }; return 0; }",
		"int f(void) { struct S { const struct { int x; }; }; struct S s; s.x = 1; return 0; }",
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
