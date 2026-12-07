package nyancc

import (
	"testing"
)

func TestVariadicCallConstraints(t *testing.T) {
	for _, src := range []string{
		`int v(int, ...); int f(void) { return v(); }`,
		`int v(int, ...); int f(void) { return v((void)0); }`,
		`int v(int, ...); int f(void) { return v(1, (void)0); }`,
		`int v(int); int f(void) { return v(1, 2); }`,
		`struct S; int v(...); int f(struct S *s) { return v(*s); }`,
		`int f(int (*p)(int, ...)) { return p(); }`,
	} {
		if _, err := parseUnitTest(t, src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
	for _, src := range []string{
		`int v(int, ...); int f(void) { return v(1); }`,
		`int v(...); int f(void) { return v(); }`,
		`int v(...); int f(void) { return v(1, 2); }`,
		`int f(int (*p)(int, ...)) { return p(1, 2); }`,
		`struct S { int x; }; union U { int x; long y; }; int v(...); int f(const struct S s, union U u) { return v(s, u); }`,
	} {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}
