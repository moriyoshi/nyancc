/* C23 integer-width output modifiers for older GNU libc versions.
 * The LP64 types match those declared by our stdint.h. */
#include <errno.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <wchar.h>
/* Linux ENOMEM, used when the requested allocation size would overflow. */
#ifndef ENOMEM
#define ENOMEM 12
#endif
#ifndef EINVAL
#define EINVAL 22
#endif

void __nyancc_asu_check(const char *); /* docs/DESIGN-unwind.md 2.4: not for handlers */
int __nyancc_legacy_vfprintf(FILE *, const char *, va_list);
int __nyancc_legacy_vsprintf(char *, const char *, va_list);
int __nyancc_legacy_vsnprintf(char *, size_t, const char *, va_list);
int __nyancc_legacy_vfwprintf(FILE *, const wchar_t *, va_list);
int __nyancc_legacy_vswprintf(wchar_t *, size_t, const wchar_t *, va_list);

/* A replacement never exceeds the original modifier's length.  Parse the
 * complete directive prefix so literal w characters are left untouched. */
#define DEFINE_NORMALIZER(name, type, length) \
static type *name(const type *format) { \
    size_t n = length(format), i = 0, out = 0; \
    type *result; \
    while (i < n && format[i] != 'w') ++i; \
    if (i == n) return (type *)format; \
    i = 0; \
    if (n > SIZE_MAX / sizeof(type) - 1) { errno = ENOMEM; return NULL; } \
    result = malloc((n + 1) * sizeof(type)); \
    if (!result) return NULL; \
    while (i < n) { \
        size_t start, q, p, digits; \
        int fast, bits; \
        if (format[i] != '%') { result[out++] = format[i++]; continue; } \
        start = i++; \
        if (format[i] == '%') { result[out++] = '%'; result[out++] = format[i++]; continue; } \
        q = i; while (format[q] >= '0' && format[q] <= '9') ++q; \
        if (format[q] == '$') i = q + 1; \
        while (format[i] == '#' || format[i] == '0' || format[i] == '-' || \
               format[i] == ' ' || format[i] == '+' || format[i] == '\'' || format[i] == 'I') ++i; \
        if (format[i] == '*') { ++i; q = i; while (format[q] >= '0' && format[q] <= '9') ++q; if (format[q] == '$') i = q + 1; } \
        else while (format[i] >= '0' && format[i] <= '9') ++i; \
        if (format[i] == '.') { \
            ++i; \
            if (format[i] == '*') { ++i; q = i; while (format[q] >= '0' && format[q] <= '9') ++q; if (format[q] == '$') i = q + 1; } \
            else while (format[i] >= '0' && format[i] <= '9') ++i; \
        } \
        p = i; fast = 0; bits = 0; \
        if (format[i] == 'w') { \
            ++i; if (format[i] == 'f') { fast = 1; ++i; } \
            digits = i; \
            while (format[i] >= '0' && format[i] <= '9') { if (bits < 1000) bits = bits * 10 + format[i] - '0'; ++i; } \
            if (digits != i && format[digits] != '0' && \
                (format[i] == 'b' || format[i] == 'B' || format[i] == 'd' || format[i] == 'i' || \
                 format[i] == 'o' || format[i] == 'u' || format[i] == 'x' || format[i] == 'X' || format[i] == 'n')) { \
                if (bits != 8 && bits != 16 && bits != 32 && bits != 64) { free(result); errno = EINVAL; return NULL; } \
                while (start < p) result[out++] = format[start++]; \
                if (bits == 8) { result[out++] = 'h'; result[out++] = 'h'; } \
                else if (fast || bits == 64) result[out++] = 'l'; \
                else if (bits == 16) result[out++] = 'h'; \
                result[out++] = format[i++]; \
                continue; \
            } \
        } \
        /* Copy the parsed prefix and resume at the unrecognized character. */ \
        while (start < i) result[out++] = format[start++]; \
        if (i < n) result[out++] = format[i++]; \
    } \
    result[out] = 0; return result; \
}
DEFINE_NORMALIZER(normalize_narrow, char, strlen)
DEFINE_NORMALIZER(normalize_wide, wchar_t, wcslen)

/* Restore errno after allocation, so e.g. the GNU %m extension sees the
 * caller's value; preserve the actual formatting call's errno across free. */
#define CALL_NORMALIZED(type, normalize, call) \
    int saved = errno, result; \
    type *normalized = normalize(format); \
    if (!normalized) return -1; \
    errno = saved; \
    result = (call); \
    saved = errno; if (normalized != format) free(normalized); errno = saved; \
    return result

static int format_stream(FILE *restrict stream, const char *restrict format, va_list args) {
    __nyancc_asu_check("printf");
    CALL_NORMALIZED(char, normalize_narrow, __nyancc_legacy_vfprintf(stream, normalized, args));
}
static int format_string(char *restrict output, const char *restrict format, va_list args) {
    __nyancc_asu_check("sprintf");
    CALL_NORMALIZED(char, normalize_narrow, __nyancc_legacy_vsprintf(output, normalized, args));
}
static int format_bounded(char *restrict output, size_t size, const char *restrict format, va_list args) {
    __nyancc_asu_check("snprintf");
    CALL_NORMALIZED(char, normalize_narrow, __nyancc_legacy_vsnprintf(output, size, normalized, args));
}
int vfprintf(FILE *restrict stream, const char *restrict format, va_list args) { return format_stream(stream, format, args); }
int vsprintf(char *restrict output, const char *restrict format, va_list args) { return format_string(output, format, args); }
int vsnprintf(char *restrict output, size_t size, const char *restrict format, va_list args) { return format_bounded(output, size, format, args); }
int vprintf(const char *restrict format, va_list args) { return format_stream(stdout, format, args); }
int fprintf(FILE *restrict stream, const char *restrict format, ...) {
    va_list args; va_start(args, format); int result = format_stream(stream, format, args); va_end(args); return result;
}
int printf(const char *restrict format, ...) {
    va_list args; va_start(args, format); int result = format_stream(stdout, format, args); va_end(args); return result;
}
int sprintf(char *restrict output, const char *restrict format, ...) {
    va_list args; va_start(args, format); int result = format_string(output, format, args); va_end(args); return result;
}
int snprintf(char *restrict output, size_t size, const char *restrict format, ...) {
    va_list args; va_start(args, format); int result = format_bounded(output, size, format, args); va_end(args); return result;
}
static int format_wstream(FILE *restrict stream, const wchar_t *restrict format, va_list args) {
    __nyancc_asu_check("wprintf");
    CALL_NORMALIZED(wchar_t, normalize_wide, __nyancc_legacy_vfwprintf(stream, normalized, args));
}
static int format_wstring(wchar_t *restrict output, size_t size, const wchar_t *restrict format, va_list args) {
    __nyancc_asu_check("swprintf");
    CALL_NORMALIZED(wchar_t, normalize_wide, __nyancc_legacy_vswprintf(output, size, normalized, args));
}
int vfwprintf(FILE *restrict stream, const wchar_t *restrict format, va_list args) { return format_wstream(stream, format, args); }
int vswprintf(wchar_t *restrict output, size_t size, const wchar_t *restrict format, va_list args) { return format_wstring(output, size, format, args); }
int vwprintf(const wchar_t *restrict format, va_list args) { return format_wstream(stdout, format, args); }
int fwprintf(FILE *restrict stream, const wchar_t *restrict format, ...) {
    va_list args; va_start(args, format); int result = format_wstream(stream, format, args); va_end(args); return result;
}
int wprintf(const wchar_t *restrict format, ...) {
    va_list args; va_start(args, format); int result = format_wstream(stdout, format, args); va_end(args); return result;
}
int swprintf(wchar_t *restrict output, size_t size, const wchar_t *restrict format, ...) {
    va_list args; va_start(args, format); int result = format_wstring(output, size, format, args); va_end(args); return result;
}
