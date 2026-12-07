package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

func parseFunctionTest(t *testing.T, source string) (*frontend.IntFunction, error) {
	t.Helper()
	tokens, err := frontend.LexSource(source + "\n")
	if err != nil {
		t.Fatal(err)
	}
	return frontend.ParseIntFunction(tokens)
}

func TestIntFunctionRejectsUnsupported(t *testing.T) {
	for _, source := range []string{
		"int f(int x, int x) { return x; }",
		"int f(int x) { return y; }",
		"unsigned signed f(void) { return 0; }",
		"int f(void x) { return 0; }",
		"int f(void) { return 0; } int g(void) { return 1; }",
	} {
		if _, err := parseFunctionTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}
