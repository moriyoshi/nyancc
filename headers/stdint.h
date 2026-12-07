/* N3220 stdint.h for the target's integer model (the __NYANCC_ macros come
   from the compiler's Target; see headerMacros). */
#ifndef __NYANCC_STDINT_H
#define __NYANCC_STDINT_H
#define __STDC_VERSION_STDINT_H__ 202311L
typedef signed char int8_t;
typedef unsigned char uint8_t;
typedef signed char int_least8_t;
typedef unsigned char uint_least8_t;
typedef signed char int_fast8_t;
typedef unsigned char uint_fast8_t;
typedef short int16_t;
typedef unsigned short uint16_t;
typedef short int_least16_t;
typedef unsigned short uint_least16_t;
typedef __NYANCC_INT_FAST16_TYPE__ int_fast16_t;
typedef __NYANCC_UINT_FAST16_TYPE__ uint_fast16_t;
typedef int int32_t;
typedef unsigned int uint32_t;
typedef int int_least32_t;
typedef unsigned int uint_least32_t;
typedef __NYANCC_INT_FAST32_TYPE__ int_fast32_t;
typedef __NYANCC_UINT_FAST32_TYPE__ uint_fast32_t;
typedef __NYANCC_INT64_TYPE__ int64_t;
typedef __NYANCC_UINT64_TYPE__ uint64_t;
typedef __NYANCC_INT64_TYPE__ int_least64_t;
typedef __NYANCC_UINT64_TYPE__ uint_least64_t;
typedef __NYANCC_INT64_TYPE__ int_fast64_t;
typedef __NYANCC_UINT64_TYPE__ uint_fast64_t;
typedef __NYANCC_INTPTR_TYPE__ intptr_t;
typedef __NYANCC_UINTPTR_TYPE__ uintptr_t;
typedef __NYANCC_INTMAX_TYPE__ intmax_t;
typedef __NYANCC_UINTMAX_TYPE__ uintmax_t;
#define INT8_MIN (-127 - 1)
#define INT8_MAX 127
#define UINT8_MAX 255
#define INT8_WIDTH 8
#define UINT8_WIDTH 8
#define INT_LEAST8_MIN (-127 - 1)
#define INT_LEAST8_MAX 127
#define UINT_LEAST8_MAX 255
#define INT_LEAST8_WIDTH 8
#define UINT_LEAST8_WIDTH 8
#define INT_FAST8_MIN (-127 - 1)
#define INT_FAST8_MAX 127
#define UINT_FAST8_MAX 255
#define INT_FAST8_WIDTH 8
#define UINT_FAST8_WIDTH 8
#define INT16_MIN (-32767 - 1)
#define INT16_MAX 32767
#define UINT16_MAX 65535
#define INT16_WIDTH 16
#define UINT16_WIDTH 16
#define INT_LEAST16_MIN (-32767 - 1)
#define INT_LEAST16_MAX 32767
#define UINT_LEAST16_MAX 65535
#define INT_LEAST16_WIDTH 16
#define UINT_LEAST16_WIDTH 16
#define INT_FAST16_MIN __NYANCC_INT_FAST_MIN__
#define INT_FAST16_MAX __NYANCC_INT_FAST_MAX__
#define UINT_FAST16_MAX __NYANCC_UINT_FAST_MAX__
#define INT_FAST16_WIDTH __NYANCC_INT_FAST_WIDTH__
#define UINT_FAST16_WIDTH __NYANCC_UINT_FAST_WIDTH__
#define INT32_MIN (-2147483647 - 1)
#define INT32_MAX 2147483647
#define UINT32_MAX 4294967295U
#define INT32_WIDTH 32
#define UINT32_WIDTH 32
#define INT_LEAST32_MIN (-2147483647 - 1)
#define INT_LEAST32_MAX 2147483647
#define UINT_LEAST32_MAX 4294967295U
#define INT_LEAST32_WIDTH 32
#define UINT_LEAST32_WIDTH 32
#define INT_FAST32_MIN __NYANCC_INT_FAST_MIN__
#define INT_FAST32_MAX __NYANCC_INT_FAST_MAX__
#define UINT_FAST32_MAX __NYANCC_UINT_FAST_MAX__
#define INT_FAST32_WIDTH __NYANCC_INT_FAST_WIDTH__
#define UINT_FAST32_WIDTH __NYANCC_UINT_FAST_WIDTH__
#define INT64_MIN __NYANCC_INT64_MIN__
#define INT64_MAX __NYANCC_INT64_MAX__
#define UINT64_MAX __NYANCC_UINT64_MAX__
#define INT64_WIDTH __NYANCC_INT64_WIDTH__
#define UINT64_WIDTH __NYANCC_UINT64_WIDTH__
#define INT_LEAST64_MIN __NYANCC_INT64_MIN__
#define INT_LEAST64_MAX __NYANCC_INT64_MAX__
#define UINT_LEAST64_MAX __NYANCC_UINT64_MAX__
#define INT_LEAST64_WIDTH __NYANCC_INT64_WIDTH__
#define UINT_LEAST64_WIDTH __NYANCC_UINT64_WIDTH__
#define INT_FAST64_MIN __NYANCC_INT64_MIN__
#define INT_FAST64_MAX __NYANCC_INT64_MAX__
#define UINT_FAST64_MAX __NYANCC_UINT64_MAX__
#define INT_FAST64_WIDTH __NYANCC_INT64_WIDTH__
#define UINT_FAST64_WIDTH __NYANCC_UINT64_WIDTH__
#define INTPTR_MIN __NYANCC_INTPTR_MIN__
#define INTPTR_MAX __NYANCC_INTPTR_MAX__
#define INTPTR_WIDTH __NYANCC_INTPTR_WIDTH__
#define INTMAX_MIN __NYANCC_INTMAX_MIN__
#define INTMAX_MAX __NYANCC_INTMAX_MAX__
#define INTMAX_WIDTH __NYANCC_INTMAX_WIDTH__
#define PTRDIFF_MIN __NYANCC_PTRDIFF_MIN__
#define PTRDIFF_MAX __NYANCC_PTRDIFF_MAX__
#define PTRDIFF_WIDTH __NYANCC_PTRDIFF_WIDTH__
#define UINTPTR_MAX __NYANCC_UINTPTR_MAX__
#define UINTPTR_WIDTH __NYANCC_UINTPTR_WIDTH__
#define UINTMAX_MAX __NYANCC_UINTMAX_MAX__
#define UINTMAX_WIDTH __NYANCC_UINTMAX_WIDTH__
#define SIZE_MAX __NYANCC_SIZE_MAX__
#define SIZE_WIDTH __NYANCC_SIZE_WIDTH__
#include <__nyancc_wchar.h>
#define WCHAR_MIN __NYANCC_WCHAR_MIN
#define WCHAR_MAX __NYANCC_WCHAR_MAX
#define WCHAR_WIDTH __NYANCC_WCHAR_WIDTH
#define WINT_MIN 0U
#define WINT_MAX 4294967295U
#define WINT_WIDTH 32
#define SIG_ATOMIC_MIN (-2147483647 - 1)
#define SIG_ATOMIC_MAX 2147483647
#define SIG_ATOMIC_WIDTH 32
#define INT8_C(x) x
#define UINT8_C(x) x
#define INT16_C(x) x
#define UINT16_C(x) x
#define INT32_C(x) x
#define UINT32_C(x) x ## U
#define __NYANCC_CAT2(a, b) a ## b
#define __NYANCC_CAT(a, b) __NYANCC_CAT2(a, b)
#define INT64_C(x) __NYANCC_CAT(x, __NYANCC_INT64_SUFFIX__)
#define UINT64_C(x) __NYANCC_CAT(x, __NYANCC_UINT64_SUFFIX__)
#define INTMAX_C(x) __NYANCC_CAT(x, __NYANCC_INTMAX_SUFFIX__)
#define UINTMAX_C(x) __NYANCC_CAT(x, __NYANCC_UINTMAX_SUFFIX__)
#endif
