package nyancc

import "testing"

func TestExternGoDeclarationConstraints(t *testing.T) {
	for _, source := range []string{
		`extern "Go" int variable;`,
		`extern "Go" int (*pointer)(int);`,
		`extern "Go" constexpr int object = 1;`,
		`extern "Go" int f(int), object;`,
		`extern "Other" int f(int);`,
		`static int f(int); extern "Go" int f(int);`,
		`int outer(void) { extern "Go" int f(int); return 0; }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
