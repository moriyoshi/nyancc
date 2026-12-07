package nyancc

import "testing"

func TestRecordFunctionTypes(t *testing.T) {
	valid := []string{
		`struct S; struct S f(struct S);`,
		`struct S; struct S f(struct S); struct S { int x; }; struct S f(struct S x) { return x; }`,
		`struct S { int x; }; struct S f(struct S x) { return x; } int g(void) { struct S x = { 1 }; struct S y = f(x); return y.x; }`,
		`struct S { int x; }; struct S f(void); int g(void) { return f().x; }`,
		`struct S { int x; }; struct S f(int c, const struct S a, struct S b) { return c ? a : b; }`,
		`struct S { int x; }; struct S f(void); struct S (*p)(void); int g(void) { p = f; return p().x; }`,
		`union U { int x; long y; }; union U f(int c, const union U a, union U b) { return c ? a : b; }`,
		`struct S { struct { int x; } nested; }; struct S f(void); int g(void) { return f().nested.x; }`,
		`struct S; struct S (*p)(struct S); struct S { int x; }; int f(struct S x) { return p(x).x; }`,
	}
	invalid := []string{
		`struct S; struct S f(void) { }`,
		`struct S; int f(struct S s) { return 0; }`,
		`struct S; struct S f(void); int g(void) { f(); return 0; }`,
		`struct S; int f(struct S); int g(struct S *p) { return f(*p); }`,
		`struct S { int x; }; struct S f(void); int g(void) { f().x = 1; return 0; }`,
		`struct S { int x; }; struct S f(void); int g(void) { return &f().x != 0; }`,
		`struct S { int x; }; int g(struct S a, struct S b) { (1 ? a : b).x = 1; return 0; }`,
		`struct S { int x; }; int g(struct S a, struct S b) { return &(1 ? a : b).x != 0; }`,
		`struct S { struct { int x; } nested; }; struct S f(void); int g(void) { f().nested.x = 1; return 0; }`,
		`struct S; struct S (*p)(void); int g(void) { p(); return 0; }`,
		`struct S { int x; }; struct T { int x; }; struct S f(struct S a, struct T b) { return 1 ? a : b; }`,
	}
	for _, source := range valid {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("rejected %s: %v", source, err)
		}
	}
	for _, source := range invalid {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
