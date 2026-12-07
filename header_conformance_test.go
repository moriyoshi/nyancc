package nyancc

import "testing"

func TestIntegerAndAssertHeaderConformance(t *testing.T) {
	const source = `
#include <assert.h>
#include <limits.h>
#include <stdint.h>
#include <stdatomic.h>
#if __STDC_VERSION_ASSERT_H__ != 202311L || __STDC_VERSION_LIMITS_H__ != 202311L || __STDC_VERSION_STDINT_H__ != 202311L
#error incorrect header version
#endif
static_assert(_Generic(__STDC_VERSION_ASSERT_H__, long: 1, default: 0));
static_assert(_Generic(UINT8_MAX, int: 1, default: 0));
static_assert(_Generic(UINT32_MAX, unsigned int: 1, default: 0));
static_assert(_Generic(UINT64_MAX, unsigned long: 1, default: 0));
static_assert(_Generic((atomic_flag){0}, atomic_bool: 0, default: 1));
static_assert(SIG_ATOMIC_WIDTH == 32 && WINT_WIDTH == 32);
#define NDEBUG
#include <assert.h>
void f(void) { assert(0); }
`
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			_, err := translateIntUnitForTarget(TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}, arch)
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAssertMacroArguments(t *testing.T) {
	for _, tc := range []struct {
		source string
		valid  bool
	}{
		{`void f(void) { assert(); }`, false},
		{`void f(void) { assert(1, 1); }`, false},
		{`void f(void) { assert((void)1); }`, false},
		{`void f(void) { assert((0, 1)); }`, true},
		{`void f(int n) { assert(n = 1); }`, true},
		{`void f(void) { assert((struct Pair { int a, b; }){19, 23}.a == 19); }`, true},
		{"#define NDEBUG\n#include <assert.h>\nvoid f(void) { assert(); assert(unknown, tokens); }", true},
	} {
		unit := TranslationUnit{Source: "#include <assert.h>\n" + tc.source + "\n", Options: SourceOptions{IncludeFS: StandardHeaders()}}
		if _, err := translateIntUnit(unit); (err == nil) != tc.valid {
			t.Errorf("%s: valid = %v, got %v", tc.source, tc.valid, err)
		}
	}
}
