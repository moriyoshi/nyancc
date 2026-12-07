package nyancc

import (
	"testing"

	"github.com/nyanjit/nyancc/internal/frontend"
)

// The bundled freestanding headers spell their types and limits from the
// target's data model: for every target the sizes, widths, limits and type
// identities must agree with the predefined macros, which the front end
// derives from the same Target (docs/PLAN-386.md, stage 1). The 386 values
// are also compared with gcc -m32 by TestI386Differential (headers.c).
func TestFreestandingHeadersMatchTarget(t *testing.T) {
	const source = `
#include <stddef.h>
#include <stdint.h>
#include <limits.h>
#include <inttypes.h>
#include <stdbool.h>

_Static_assert(sizeof(size_t) == __SIZEOF_SIZE_T__, "size_t");
_Static_assert(sizeof(ptrdiff_t) == __SIZEOF_PTRDIFF_T__, "ptrdiff_t");
_Static_assert(sizeof(intptr_t) == __SIZEOF_POINTER__ && sizeof(uintptr_t) == __SIZEOF_POINTER__, "intptr_t");
_Static_assert(sizeof(void *) == __SIZEOF_POINTER__, "pointer");
_Static_assert(sizeof(long) == __SIZEOF_LONG__ && sizeof(long long) == __SIZEOF_LONG_LONG__, "long");
_Static_assert(sizeof(int64_t) == 8 && sizeof(uint64_t) == 8 && sizeof(intmax_t) == 8, "64-bit types");
_Static_assert(_Generic((size_t)0, __SIZE_TYPE__: 1, default: 0), "size_t is __SIZE_TYPE__");
_Static_assert(_Generic((ptrdiff_t)0, __PTRDIFF_TYPE__: 1, default: 0), "ptrdiff_t is __PTRDIFF_TYPE__");
_Static_assert(_Generic((intptr_t)0, __INTPTR_TYPE__: 1, default: 0), "intptr_t");
_Static_assert(_Generic((uintptr_t)0, __UINTPTR_TYPE__: 1, default: 0), "uintptr_t");
_Static_assert(_Generic((intmax_t)0, __INTMAX_TYPE__: 1, default: 0), "intmax_t");
_Static_assert(_Generic((uintmax_t)0, __UINTMAX_TYPE__: 1, default: 0), "uintmax_t");
_Static_assert(_Generic((int64_t)0, __INT64_TYPE__: 1, default: 0), "int64_t");
_Static_assert(_Generic((uint64_t)0, __UINT64_TYPE__: 1, default: 0), "uint64_t");
_Static_assert(_Generic(INT64_C(1), int64_t: 1, default: 0), "INT64_C");
_Static_assert(_Generic(UINT64_C(1), uint64_t: 1, default: 0), "UINT64_C");
_Static_assert(_Generic(INTMAX_C(1), intmax_t: 1, default: 0), "INTMAX_C");
_Static_assert(_Generic(UINTMAX_C(1), uintmax_t: 1, default: 0), "UINTMAX_C");
_Static_assert(LONG_MAX == __LONG_MAX__ && LLONG_MAX == __LONG_LONG_MAX__, "LONG_MAX");
_Static_assert(LONG_MIN == -LONG_MAX - 1 && LLONG_MIN == -LLONG_MAX - 1, "LONG_MIN");
_Static_assert(ULONG_MAX == (unsigned long)-1 && ULLONG_MAX == (unsigned long long)-1, "ULONG_MAX");
_Static_assert(LONG_WIDTH == sizeof(long) * CHAR_BIT && ULONG_WIDTH == LONG_WIDTH, "LONG_WIDTH");
_Static_assert(LLONG_WIDTH == 64 && ULLONG_WIDTH == 64, "LLONG_WIDTH");
_Static_assert(SIZE_MAX == __SIZE_MAX__ && SIZE_MAX == (size_t)-1, "SIZE_MAX");
_Static_assert(SIZE_WIDTH == sizeof(size_t) * CHAR_BIT, "SIZE_WIDTH");
_Static_assert(PTRDIFF_MAX == __PTRDIFF_MAX__ && PTRDIFF_MIN == -PTRDIFF_MAX - 1, "PTRDIFF");
_Static_assert(PTRDIFF_WIDTH == sizeof(ptrdiff_t) * CHAR_BIT, "PTRDIFF_WIDTH");
_Static_assert(INTPTR_MAX == (intptr_t)(UINTPTR_MAX >> 1) && UINTPTR_MAX == (uintptr_t)-1, "INTPTR");
_Static_assert(INTPTR_WIDTH == sizeof(intptr_t) * CHAR_BIT && UINTPTR_WIDTH == INTPTR_WIDTH, "INTPTR_WIDTH");
_Static_assert(INT64_MAX == 0x7fffffffffffffffLL, "INT64_MAX");
_Static_assert(INT64_MIN == -INT64_MAX - 1 && UINT64_MAX == (uint64_t)-1, "INT64_MIN");
_Static_assert(INT64_WIDTH == 64 && UINT64_WIDTH == 64 && INT_LEAST64_WIDTH == 64 && INT_FAST64_WIDTH == 64, "INT64_WIDTH");
_Static_assert(INTMAX_MAX == INT64_MAX && UINTMAX_MAX == UINT64_MAX && INTMAX_WIDTH == 64, "INTMAX");
_Static_assert(INT_FAST16_MAX == INT_FAST32_MAX && UINT_FAST16_MAX == UINT_FAST32_MAX, "fast16/32");
_Static_assert(INT_FAST16_WIDTH == sizeof(int_fast16_t) * CHAR_BIT && INT_FAST32_WIDTH == sizeof(int_fast32_t) * CHAR_BIT, "fast widths");
_Static_assert(INT_FAST64_MAX == INT64_MAX, "fast64");
_Static_assert(sizeof(int_fast16_t) == (__SIZEOF_POINTER__ == 8 ? 8 : 4), "int_fast16_t is the register width of glibc");
_Static_assert(WCHAR_MAX == __WCHAR_MAX__, "WCHAR_MAX");
`
	for _, arch := range []string{"386", "amd64", "arm64", "riscv64", "loong64", "ppc64le"} {
		t.Run(arch, func(t *testing.T) {
			options := SourceOptions{Name: "headers.c", IncludeFS: StandardHeaders()}
			target := unitTarget(arch, options)
			tokens, err := frontend.PreprocessSourceForTarget(source, options, target)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := frontend.ParseIntTranslationUnitWarn(tokens, target, options.Hosted, options.GNU, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}
