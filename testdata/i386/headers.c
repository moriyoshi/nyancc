#include <stddef.h>
#include <stdint.h>
#include <limits.h>
#include <stdbool.h>
#include <stdalign.h>
#include <stdarg.h>
#include "prelude.h"

/* The types and limits the freestanding headers define must be the ones gcc
   -m32 defines: print them and compare. */
#define SZ(t) put(sizeof(t)); put(_Alignof(t))
#define S(x) put((unsigned long long)(x))

int run(void) {
    put(_Alignof(max_align_t)); SZ(size_t); SZ(ptrdiff_t); SZ(wchar_t); SZ(intptr_t); SZ(uintptr_t); SZ(intmax_t);
    SZ(int8_t); SZ(int16_t); SZ(int32_t); SZ(int64_t); SZ(uint64_t);
    SZ(int_fast8_t); SZ(int_fast16_t); SZ(int_fast32_t); SZ(int_fast64_t); SZ(int_least64_t);
    SZ(long); SZ(long long); SZ(void *); SZ(double); SZ(float); SZ(long double); SZ(_Bool);
    S(CHAR_BIT); S(SCHAR_MAX); S(UCHAR_MAX); S(SHRT_MAX); S(USHRT_MAX); S(INT_MAX); S(UINT_MAX);
    S(LONG_MAX); S(ULONG_MAX); S(LLONG_MAX); S(ULLONG_MAX); S(LONG_MIN); S(LLONG_MIN); S(CHAR_MIN); S(CHAR_MAX);
    S(INT8_MAX); S(INT16_MAX); S(INT32_MAX); S(UINT32_MAX); S(INT64_MAX); S(UINT64_MAX); S(INT64_MIN);
    S(INTPTR_MAX); S(UINTPTR_MAX); S(INTPTR_MIN); S(SIZE_MAX); S(PTRDIFF_MAX); S(PTRDIFF_MIN); S(INTMAX_MAX); S(UINTMAX_MAX);
    S(INT_FAST16_MAX); S(UINT_FAST16_MAX); S(INT_FAST32_MAX); S(INT_FAST64_MAX); S(UINT_FAST64_MAX); S(INT_LEAST64_MIN);
    S(WCHAR_MAX); S(WCHAR_MIN);
    S(sizeof(INT64_C(1))); S(sizeof(UINT64_C(1))); S(sizeof(INTMAX_C(1))); S(sizeof(INT32_C(1)));
    S(INT64_C(-9223372036854775807) - 1); S(UINT64_C(18446744073709551615));
    S(_Generic((size_t)0, unsigned int: 1, unsigned long: 2, unsigned long long: 3));
    S(_Generic((ptrdiff_t)0, int: 1, long: 2, long long: 3));
    S(_Generic((int64_t)0, int: 1, long: 2, long long: 3));
    S(_Generic((intptr_t)0, int: 1, long: 2, long long: 3));
    S(_Generic((intmax_t)0, int: 1, long: 2, long long: 3));
    S(_Generic((int_fast16_t)0, short: 1, int: 2, long: 3));
    S(_Generic((int_fast64_t)0, int: 1, long: 2, long long: 3));
    S(offsetof(struct { char c; long long l; }, l));
    S(offsetof(struct { char c; double d; }, d));
    S(offsetof(struct { char c; long double d; }, d));
    S(sizeof(struct { char c; long long l; }));
    S(alignof(long long)); S(alignof(double));
    S(true + 10 * false);
    return 0;
}
