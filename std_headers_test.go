package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"io/fs"
	"testing"
)

func TestStandardHeaders(t *testing.T) {
	skipOnILP32Host(t)
	headers := StandardHeaders()
	for _, name := range []string{"stdbool.h", "stdalign.h", "stdnoreturn.h", "iso646.h", "stddef.h", "stdint.h", "limits.h", "stdio.h"} {
		if _, err := fs.ReadFile(headers, name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	source := `
#include <stdbool.h>
#include <stdalign.h>
#include <stdnoreturn.h>
#include <iso646.h>
#include <stddef.h>
#include <stdint.h>
#include <stdatomic.h>
#include <limits.h>
#include <stdio.h>
#include <stdint.h>
#include <stddef.h>
#include <stdio.h>
#ifndef noreturn
#error missing noreturn macro
#endif
#if !__bool_true_false_are_defined || INT_MAX != 2147483647 || INT64_WIDTH != 64
#error invalid integer limits
#endif
static_assert(sizeof(int8_t) == 1 && sizeof(uint16_t) == 2);
static_assert(sizeof(int32_t) == 4 && sizeof(uint64_t) == 8);
static_assert(sizeof(int_fast16_t) == 8 && sizeof(int_fast32_t) == 8 && sizeof(int_least32_t) == 4);
static_assert(INT_FAST16_WIDTH == 64 && UINT_FAST32_WIDTH == 64);
static_assert(sizeof(atomic_int_fast16_t) == 8 && sizeof(atomic_uint_fast32_t) == 8);
static_assert(_Generic((int_fast16_t)0, long: 1, default: 0));
static_assert(_Generic((uint_fast32_t)0, unsigned long: 1, default: 0));
static_assert(INT_FAST16_MIN == INT64_MIN && INT_FAST32_MAX == INT64_MAX);
static_assert(UINT_FAST16_MAX == UINT64_MAX && UINT_FAST32_MAX == UINT64_MAX);
static_assert(sizeof(size_t) == 8 && sizeof(ptrdiff_t) == 8);
static_assert(__STDC_VERSION_STDDEF_H__ == 202311L);
static_assert(sizeof(nullptr_t) == sizeof(void *));
static_assert(_Generic(nullptr, nullptr_t: 1, void *: 0));
static_assert(sizeof(wchar_t) * CHAR_BIT == WCHAR_WIDTH);
static_assert(INT8_MIN == -128 && UINT16_MAX == 65535);
static_assert(INT64_MIN < 0 && UINT64_MAX > INT64_MAX);
static_assert(INT64_C(42) == 42 && UINT32_C(42) == 42);
int f(void) { int *p = NULL; if (p != NULL) unreachable(); return (p == NULL) and true; }
`
	if _, err := translateIntUnit(TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: headers}}); err != nil {
		t.Fatal(err)
	}
}

func TestFloatHeaderTargets(t *testing.T) {
	for _, tc := range []struct{ arch, precision, digits string }{{"amd64", "64", "21"}, {"arm64", "113", "36"}} {
		t.Run(tc.arch, func(t *testing.T) {
			source := `#include <float.h>
#if FLT_MANT_DIG != 24 || DBL_MANT_DIG != 53 || LDBL_MANT_DIG != ` + tc.precision + ` || LDBL_DECIMAL_DIG != ` + tc.digits + `
#error wrong floating limits
#endif
long double max_value(void) { return LDBL_MAX; }
long double min_value(void) { return LDBL_TRUE_MIN; }
float single_max(void) { return FLT_MAX; }
double double_min(void) { return DBL_TRUE_MIN; }
`
			tokens, err := frontend.PreprocessSourceForTarget(source, SourceOptions{IncludeFS: StandardHeaders()}, frontend.TargetFor(tc.arch))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := frontend.ParseIntTranslationUnitForTarget(tokens, frontend.TargetFor(tc.arch)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCharacterTypesByTarget(t *testing.T) {
	const source = `
#include <limits.h>
#include <stddef.h>
#include <stdint.h>

#if CHAR_MAX == 255
#if '\xff' != 255 || L'\xffffffff' != WCHAR_MAX
#error unexpected Arm64 character constants
#endif
static_assert(CHAR_MIN == 0 && WCHAR_MIN == 0);
static_assert(_Generic(L'x', unsigned int: 1, default: 0));
#else
#if '\xff' != -1 || L'\xffffffff' != -1
#error unexpected AMD64 character constants
#endif
static_assert(CHAR_MIN == -128 && WCHAR_MIN < 0);
static_assert(_Generic(L'x', int: 1, default: 0));
#endif
static_assert(_Generic((char)0, char: 1, signed char: 0, unsigned char: 0));
static_assert(_Generic(L'x', wchar_t: 1, default: 0));
static_assert(_Generic(*L"x", wchar_t: 1, default: 0));
static_assert(((char)255 > 0) == (CHAR_MIN == 0));
static wchar_t text[] = L"wide";
`
	for _, tc := range []struct{ arch, charMax string }{{"amd64", "127"}, {"arm64", "255"}} {
		t.Run(tc.arch, func(t *testing.T) {
			unit := TranslationUnit{
				Source:  source + "static_assert(CHAR_MAX == " + tc.charMax + ");\n",
				Options: SourceOptions{IncludeFS: StandardHeaders()},
			}
			if _, err := translateIntUnitForTarget(unit, tc.arch); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestStdioHeaderTargets(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			const source = `
#include <stdio.h>
#include <stdarg.h>
#include <stdio.h>
#if __STDC_VERSION_STDIO_H__ != 202311L || EOF != -1 || SEEK_SET != 0 || SEEK_CUR != 1 || SEEK_END != 2 || !defined(stdout)
#error invalid stdio definitions
#endif
static_assert(sizeof(fpos_t) == 16 && alignof(fpos_t) == 8);
static_assert(sizeof(FILE *) == sizeof(void *));
int vsnprintf(char * restrict, size_t, const char * restrict, va_list);
int vsscanf(const char * restrict, const char * restrict, va_list);
FILE **standard_stream(void) { return &stdout; }
`
			tokens, err := frontend.PreprocessSourceForTarget(source, SourceOptions{IncludeFS: StandardHeaders()}, frontend.TargetFor(arch))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := frontend.ParseIntTranslationUnitForTarget(tokens, frontend.TargetFor(arch)); err != nil {
				t.Fatal(err)
			}
		})
	}
}
