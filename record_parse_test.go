package nyancc

import "testing"

func TestInvalidRecordDeclarations(t *testing.T) {
	for _, source := range []string{
		"int f(void) { struct S; struct S x; return 0; }",
		"int f(void) { struct S { int a; int a; }; return 0; }",
		"int f(void) { struct S { int a[]; }; return 0; }",
		"int f(void) { struct S { struct S a; }; return 0; }",
		"int f(void) { struct S { int a; }; union S *p; return 0; }",
		"struct S { int inline value; };",
		"union U { _Noreturn int (*callback)(void); };",
		"struct S { thread_local int value; };",
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}

func TestRecordSpecifierAttributesRequireDefinitionOrStandaloneDeclaration(t *testing.T) {
	for _, source := range []string{
		`struct S; struct [[vendor::x]] S *p;`,
		`union U; union [[]] U *p;`,
		`struct S; typedef struct [[vendor::x]] S S;`,
		`struct S; int f(struct [[vendor::x]] S *p);`,
		`struct S; int f(void) { return sizeof(struct [[vendor::x]] S *); }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
	for _, source := range []string{
		`struct [[vendor::x]] S; struct S *p;`,
		`union [[]] U; union U *p;`,
		`struct [[vendor::x]] S { int x; } *p;`,
		`union [[vendor::x]] U { int x; } *p;`,
	} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("rejected %q: %v", source, err)
		}
	}
}
