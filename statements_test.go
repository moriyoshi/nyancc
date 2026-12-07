package nyancc

import "testing"

func TestControlSyntaxErrors(t *testing.T) {
	for _, source := range []string{
		"int f(void) { if (1) return 1; else }",
		"int f(void) { return 1 ? 2; }",
		"int f(void) { return 1 ? : 2; }",
		"int f(void) { if (1 return 0; }",
		"int f(void) { { return 0; }",
	} {
		if _, err := parseFunctionTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}

func TestLocalScopesAndErrors(t *testing.T) {
	for _, source := range []string{
		"int f(int x) { int x; return 0; }",
		"int f(void) { int x, x; return 0; }",
		"int f(void) { { int x; } return x; }",
		"int f(void) { break; }",
		"int f(void) { continue; }",
		"int f(int x) { (x + 1) = 2; return x; }",
		"int f(int x) { if (x) int y; return x; }",
	} {
		if _, err := parseFunctionTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}
