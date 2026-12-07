/* C23 binary integer input for GNU libc versions predating __isoc23_*. */
#include <ctype.h>
#include <errno.h>
#include <inttypes.h>
#include <limits.h>
#include <stdlib.h>
#include <wchar.h>
#include <wctype.h>

#define DECLARE_LEGACY(name, type, ch) type __nyancc_legacy_##name(const ch *, ch **, int)
DECLARE_LEGACY(strtol, long, char);
DECLARE_LEGACY(strtoll, long long, char);
DECLARE_LEGACY(strtoul, unsigned long, char);
DECLARE_LEGACY(strtoull, unsigned long long, char);
DECLARE_LEGACY(strtoimax, intmax_t, char);
DECLARE_LEGACY(strtoumax, uintmax_t, char);
DECLARE_LEGACY(wcstol, long, wchar_t);
DECLARE_LEGACY(wcstoll, long long, wchar_t);
DECLARE_LEGACY(wcstoul, unsigned long, wchar_t);
DECLARE_LEGACY(wcstoull, unsigned long long, wchar_t);
DECLARE_LEGACY(wcstoimax, intmax_t, wchar_t);
DECLARE_LEGACY(wcstoumax, uintmax_t, wchar_t);

/* On LP64 targets long and long long are both 64 bits, so every conversion
   saturates at the long long limits.  On ILP32 (386) long is 32 bits: the
   limit of the converted type is passed in. */
#if defined(__ILP32__)
#define LIMIT_PARAM , unsigned long long maxv
#define LIMIT_ARG(type, sign) , ((sign) ? (unsigned long long)((1ULL << (sizeof(type) * 8 - 1)) - 1) : (ULLONG_MAX >> (64 - sizeof(type) * 8)))
#define LIMIT_EXPR(sign, negative) ((sign) ? ((negative) ? maxv + 1ULL : maxv) : maxv)
#else
#define LIMIT_PARAM
#define LIMIT_ARG(type, sign)
#define LIMIT_EXPR(sign, negative) (sign ? (negative ? (unsigned long long)LLONG_MAX + 1ULL : (unsigned long long)LLONG_MAX) : ULLONG_MAX)
#endif
#define DEFINE_BINARY(tag, ch, space) \
static int binary_##tag(const ch *s, ch **end, int base, int sign, unsigned long long *result LIMIT_PARAM) { \
    const ch *p = s; \
    int negative = 0, overflow = 0; \
    unsigned long long value = 0, limit; \
    if (base != 0 && base != 2) return 0; \
    while (space(*p)) ++p; \
    if (*p == '+' || *p == '-') { negative = *p == '-'; ++p; } \
    if (p[0] != '0' || (p[1] != 'b' && p[1] != 'B') || (p[2] != '0' && p[2] != '1')) return 0; \
    p += 2; \
    limit = LIMIT_EXPR(sign, negative); \
    while (*p == '0' || *p == '1') { \
        unsigned digit = *p++ - '0'; \
        if (value > (limit - digit) / 2) overflow = 1; \
        else if (!overflow) value = value * 2 + digit; \
    } \
    if (end) *end = (ch *)p; \
    if (overflow) { errno = ERANGE; *result = limit; } \
    else *result = value; \
    if (negative && (!overflow || sign)) *result = 0ULL - *result; \
    return 1; \
}
#define byte_space(c) isspace((unsigned char)(c))
#define wide_space(c) iswspace(c)
DEFINE_BINARY(narrow, char, byte_space)
DEFINE_BINARY(wide, wchar_t, wide_space)

#define DEFINE_CONVERSION(name, type, ch, tag, sign) \
type name(const ch *s, ch **end, int base) { \
    unsigned long long value; \
    if (binary_##tag(s, end, base, sign, &value LIMIT_ARG(type, sign))) return (type)value; \
    return __nyancc_legacy_##name(s, end, base); \
}
DEFINE_CONVERSION(strtol, long, char, narrow, 1)
DEFINE_CONVERSION(strtoll, long long, char, narrow, 1)
DEFINE_CONVERSION(strtoul, unsigned long, char, narrow, 0)
DEFINE_CONVERSION(strtoull, unsigned long long, char, narrow, 0)
DEFINE_CONVERSION(strtoimax, intmax_t, char, narrow, 1)
DEFINE_CONVERSION(strtoumax, uintmax_t, char, narrow, 0)
DEFINE_CONVERSION(wcstol, long, wchar_t, wide, 1)
DEFINE_CONVERSION(wcstoll, long long, wchar_t, wide, 1)
DEFINE_CONVERSION(wcstoul, unsigned long, wchar_t, wide, 0)
DEFINE_CONVERSION(wcstoull, unsigned long long, wchar_t, wide, 0)
DEFINE_CONVERSION(wcstoimax, intmax_t, wchar_t, wide, 1)
DEFINE_CONVERSION(wcstoumax, uintmax_t, wchar_t, wide, 0)
