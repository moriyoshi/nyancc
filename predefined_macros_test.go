package nyancc

import (
	"testing"
)

// The macros must agree with the compiler's own types: check them with
// _Static_assert, which the compiler evaluates with its type model.
func TestPlatformMacrosMatchTypeModel(t *testing.T) {
	const source = `#include <stddef.h>
#include <stdint.h>
#include <limits.h>
_Static_assert(__CHAR_BIT__ == CHAR_BIT);
_Static_assert(__SIZEOF_SHORT__ == sizeof(short));
_Static_assert(__SIZEOF_INT__ == sizeof(int));
_Static_assert(__SIZEOF_LONG__ == sizeof(long));
_Static_assert(__SIZEOF_LONG_LONG__ == sizeof(long long));
_Static_assert(__SIZEOF_POINTER__ == sizeof(void *));
_Static_assert(__SIZEOF_FLOAT__ == sizeof(float));
_Static_assert(__SIZEOF_DOUBLE__ == sizeof(double));
#ifdef __SIZEOF_LONG_DOUBLE__
_Static_assert(__SIZEOF_LONG_DOUBLE__ == sizeof(long double));
#endif
_Static_assert(__SIZEOF_SIZE_T__ == sizeof(size_t));
_Static_assert(__SIZEOF_WCHAR_T__ == sizeof(wchar_t));
_Static_assert(__SIZEOF_PTRDIFF_T__ == sizeof(ptrdiff_t));
_Static_assert(_Generic(sizeof(0), __SIZE_TYPE__: 1, default: 0));
_Static_assert(_Generic((char *)0 - (char *)0, __PTRDIFF_TYPE__: 1, default: 0));
_Static_assert(_Generic(L'a', __WCHAR_TYPE__: 1, default: 0));
_Static_assert(_Generic((size_t)0, __SIZE_TYPE__: 1, default: 0));
_Static_assert(_Generic((ptrdiff_t)0, __PTRDIFF_TYPE__: 1, default: 0));
_Static_assert(_Generic((wchar_t)0, __WCHAR_TYPE__: 1, default: 0));
_Static_assert(_Generic((int64_t)0, __INT64_TYPE__: 1, default: 0));
_Static_assert(_Generic((uint64_t)0, __UINT64_TYPE__: 1, default: 0));
_Static_assert(_Generic((int32_t)0, __INT32_TYPE__: 1, default: 0));
_Static_assert(_Generic((intptr_t)0, __INTPTR_TYPE__: 1, default: 0));
_Static_assert(_Generic((uintptr_t)0, __UINTPTR_TYPE__: 1, default: 0));
_Static_assert(_Generic((intmax_t)0, __INTMAX_TYPE__: 1, default: 0));
_Static_assert(__SCHAR_MAX__ == SCHAR_MAX);
_Static_assert(__SHRT_MAX__ == SHRT_MAX);
_Static_assert(__INT_MAX__ == INT_MAX);
_Static_assert(__LONG_MAX__ == LONG_MAX);
_Static_assert(__LONG_LONG_MAX__ == LLONG_MAX);
_Static_assert(__SIZE_MAX__ == SIZE_MAX);
_Static_assert(__PTRDIFF_MAX__ == PTRDIFF_MAX);
_Static_assert(__WCHAR_MAX__ == WCHAR_MAX);
#ifdef __CHAR_UNSIGNED__
_Static_assert((char)-1 > 0);
#else
_Static_assert((char)-1 < 0);
#endif
#ifdef __LP64__
_Static_assert(sizeof(long) == 8 && sizeof(void *) == 8 && sizeof(int) == 4);
#endif
int main(void) { return 0; }
`
	for _, arch := range []string{"arm64", "amd64", "riscv64", "loong64", "ppc64le"} {
		t.Run(arch, func(t *testing.T) {
			if _, err := translateIntUnitForTarget(TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders(), IncludePaths: []string{"."}, Hosted: true}}, arch); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// A realistic program that branches on the platform and uses only nyancc's
// own headers.
func TestPlatformMacrosBranchProgram(t *testing.T) {
	const source = `#include <stdio.h>
#include <stddef.h>
#if defined(__linux__) && defined(__unix__)
#  define OS_NAME "linux"
#else
#  define OS_NAME "unknown"
#endif
#if defined(__aarch64__)
#  define ARCH_NAME "aarch64"
#elif defined(__x86_64__)
#  define ARCH_NAME "x86_64"
#else
#  define ARCH_NAME "other"
#endif
#if __BYTE_ORDER__ == __ORDER_LITTLE_ENDIAN__
#  define ENDIAN 1
#else
#  define ENDIAN 0
#endif
int main(void) {
  printf("%s %s %d\n", OS_NAME, ARCH_NAME, ENDIAN);
  return __SIZEOF_POINTER__ == sizeof(void *) ? 0 : 1;
}
`
	for _, arch := range []string{"arm64", "amd64"} {
		units := []TranslationUnit{{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders(), IncludePaths: []string{"."}}}}
		if _, err := translateIntUnitForTarget(units[0], arch); err != nil {
			t.Fatalf("%s: %v", arch, err)
		}
	}
}
