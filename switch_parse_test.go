package nyancc

import "testing"

func TestSwitchErrors(t *testing.T) {
	for _, src := range []string{
		`int f(unsigned int x) { switch (x) { case -1: ; case 4294967295u: ; } return 0; }`,
		`int f(int x) { switch (x) { default: ; default: ; } return 0; }`,
		`int f(int x) { switch (x) { case x: ; } return 0; }`,
		`int f(int x) { case 1: return x; }`,
		`int f(int x) { switch (x) { continue; } return 0; }`,
		`int f(double x) { switch (x) {} return 0; }`,
		`int f(int x) { switch (x) { case 1: int y; } return y; }`,
		`int f(void) { return; }`,
		`void f(void) { return 1; }`,
	} {
		if _, err := parseUnitTest(t, src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
	for _, src := range []string{
		`int f(int x) { switch (x) { case 1: switch (x) { case 1: break; default:; } break; } return x; }`,
		`int f(int x) { while (x) { switch (x) { case 1: continue; } } return x; }`,
		`int f(int x) { switch (x) { if (x) case 1: ; } return 0; }`,
		`int f(int x) { switch (x) { { case 1: ; } } return 0; }`,
		`void f(void) { return; }`,
		`int f(void) { typedef int F(int); return 0; }`,
	} {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}
