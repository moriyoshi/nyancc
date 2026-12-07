package nyancc

import "testing"

func TestLongDoubleConstexprConversion(t *testing.T) {
	for _, source := range []string{
		`constexpr double x = 0x1.0000000000000002p0L;`,
		`constexpr int x = 1.0L;`,
	} {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
	for _, source := range []string{
		`constexpr long double x = 1.0; static long double y = x;`,
		`constexpr double x = 1.0L;`,
	} {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err != nil {
			t.Errorf("rejected %s: %v", source, err)
		}
	}
}
