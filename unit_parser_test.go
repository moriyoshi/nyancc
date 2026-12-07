package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"testing"
)

func parseUnitTest(t *testing.T, source string) (*frontend.IntTranslationUnit, error) {
	t.Helper()
	tokens, err := frontend.LexSource(source + "\n")
	if err != nil {
		t.Fatal(err)
	}
	return frontend.ParseIntTranslationUnit(tokens)
}

func TestIntTranslationUnitDiagnostics(t *testing.T) {
	for _, source := range []string{
		`int f(void) { return missing(); }`,
		`int f(void) { return g(); } int g(void) { return 0; }`,
		`int f(int); int g(void) { return f(); }`,
		`int f(int); int f(unsigned);`,
		`int f(void); static int f(void);`,
		`int f(void) { return 0; } int f(void) { return 1; }`,
		`int f(int x, int x);`,
		`int f(void, int x);`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}
