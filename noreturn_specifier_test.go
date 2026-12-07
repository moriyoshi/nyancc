package nyancc

import (
	"strings"
	"testing"
)

func TestNoReturnSpecifier(t *testing.T) {
	for _, source := range []string{
		`_Noreturn _Noreturn void f(void); void f(void) { for (;;) {} }`,
		`void f(void); _Noreturn void f(void) { for (;;) {} }`,
		`void g(void) { void f(void); _Noreturn void f(void); }`,
		`_Noreturn void f(void), g(void);`,
	} {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
	for _, source := range []string{
		`_Noreturn int x;`,
		`typedef _Noreturn void F(void);`,
		`_Noreturn void (*p)(void);`,
		`void f(_Noreturn int x);`,
		`void g(void) { _Noreturn int x; }`,
	} {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err == nil || !strings.Contains(err.Error(), "function specifier") {
			t.Errorf("%s: expected function specifier diagnostic, got %v", source, err)
		}
	}
}

func TestStdNoReturnHeader(t *testing.T) {
	source := `#include <stdnoreturn.h>
#include <stdnoreturn.h>
#ifndef noreturn
#error missing noreturn macro
#endif
noreturn void f(void);
void f(void) { for (;;) {} }
[[noreturn]] void g(void) { for (;;) {} }
`
	if _, err := translateIntUnit(TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}); err != nil {
		t.Fatal(err)
	}
	// The first-declaration rule applies to the attribute, not the specifier.
	for _, source := range []string{
		`_Noreturn void f(void); [[noreturn]] void f(void);`,
		`void f(void) { _Noreturn void g(void); [[noreturn]] void g(void); }`,
	} {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err == nil || !strings.Contains(err.Error(), "first declaration") {
			t.Errorf("%s: expected first declaration diagnostic, got %v", source, err)
		}
	}
}
