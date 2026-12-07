package nyancc

import "testing"

func TestDeclarationWithoutDeclaratorConstraints(t *testing.T) {
	invalid := []string{
		`struct { int x; };`,
		`union { int x; };`,
		`struct { struct S { int x; } member; };`,
		`typeof(struct S { int x; });`,
		`typeof(enum { E });`,
		`enum E { A }; enum E;`,
		`enum E { A }; enum [[vendor::x(a:b)]] E;`,
		`typedef struct S { int x; } S; S;`,
		`int f(void) { struct { int x; }; return 0; }`,
		`int f(void) { typeof(enum { E }); return 0; }`,
	}
	for _, source := range invalid {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
	valid := []string{
		`struct S; union U; struct S { int x; };`,
		`enum { A }; enum E { B }; enum F : int;`,
		`int f(void) { struct S; union U { int x; }; enum { A }; return A; }`,
	}
	for _, source := range valid {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("rejected %q: %v", source, err)
		}
	}
}
