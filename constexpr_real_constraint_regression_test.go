package nyancc

import "testing"

func TestConstexprRealInitializerTypeConstraint(t *testing.T) {
	invalid := []string{
		`constexpr float x = (double _Complex)1.0;`,
		`constexpr long double x = (double _Complex)1.0;`,
		`struct S { double x; }; constexpr struct S s = {(double _Complex)1.0};`,
		`int f(void) { return (constexpr double){(double _Complex)1.0}; }`,
	}
	for _, source := range invalid {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
	valid := []string{
		`constexpr float x = 1;`,
		`constexpr double x = 1.0f;`,
		`constexpr double x = (double)(double _Complex)1.0;`,
		`constexpr double _Complex x = (double _Complex)1.0;`,
	}
	for _, source := range valid {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err != nil {
			t.Errorf("rejected %s: %v", source, err)
		}
	}
}
