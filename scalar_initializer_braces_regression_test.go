package nyancc

import "testing"

func TestScalarInitializerBraces(t *testing.T) {
	invalid := []string{
		`int x = {{1}};`,
		`int x = {{{}}};`,
		`int a[] = {{1}, {{2}}};`,
		`struct S { int x; }; struct S s = { .x = {{1}} };`,
		`constexpr int x = {{1}};`,
		`int f(void) { int x = {{1}}; return x; }`,
		`int f(void) { return (int){{1}}; }`,
	}
	for _, source := range invalid {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
	valid := []string{
		`int x = {1};`,
		`int x = {};`,
		`int a[] = {{1}, {2}};`,
		`struct S { int x; }; struct S s = { .x = {1} };`,
		`constexpr int x = {1};`,
		`int f(void) { int x = {1}; return x; }`,
		`int f(void) { return (int){1}; }`,
	}
	for _, source := range valid {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err != nil {
			t.Errorf("rejected %s: %v", source, err)
		}
	}
}
