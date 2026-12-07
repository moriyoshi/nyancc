package nyancc

import (
	"strings"
	"testing"
)

func TestInlineFunctionSpecifierDeclarations(t *testing.T) {
	for _, tc := range []struct {
		source string
		inline bool
	}{
		{`inline int f(void) { return 1; }`, true},
		{`inline inline int f(void) { return 1; } inline int f(void);`, true},
		{`inline int f(void) { return 1; } extern int f(void);`, false},
		{`int f(void); inline int f(void) { return 1; }`, false},
		{`static inline int f(void) { return 1; }`, false},
		{`void f(void); _Noreturn void f(void) { for (;;) {} }`, false},
		{`inline int f(void) { static const int x = 1; return x; }`, true},
		{`static int x; inline int f(void) { return sizeof(x); } extern int f(void);`, false},
	} {
		unit, err := translateIntUnit(TranslationUnit{Source: tc.source + "\n"})
		if err != nil {
			t.Errorf("%s: %v", tc.source, err)
			continue
		}
		if len(unit.Declarations) == 0 || unit.Declarations[0].InlineDefinition != tc.inline {
			t.Errorf("%s: unexpected inline classification", tc.source)
		}
	}
}

func TestInlineFunctionSpecifierConstraints(t *testing.T) {
	for _, tc := range []struct{ source, diagnostic string }{
		{`inline int x;`, "function specifier"},
		{`typedef inline int F(void);`, "function specifier"},
		{`int f(inline int x);`, "function specifier"},
		{`void f(void) { _Noreturn int x; }`, "function specifier"},
		{`inline int f(void);`, "same translation unit"},
		{`void g(void) { inline int f(void); }`, "same translation unit"},
		{`inline int f(void) { static int x; return x; }`, "modifiable object"},
		{`static int x; inline int f(void) { return sizeof(x); }`, "internal linkage"},
		{`static int g(void) { return 1; } inline int f(void) { return g(); }`, "internal linkage"},
		{`static int x; typeof(x) inline f(void) { return 0; }`, "internal linkage"},
	} {
		_, err := translateIntUnit(TranslationUnit{Source: tc.source + "\n"})
		if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
			t.Errorf("%s: got %v, want %q", tc.source, err, tc.diagnostic)
		}
	}
}
