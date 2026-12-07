/* C23 integer scanning for glibc versions without __isoc23_scanf. */
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdarg.h>
#include <stdint.h>
#include <stddef.h>
#include <ctype.h>
#include <limits.h>

int __nyancc_legacy_vfscanf(FILE *, const char *, va_list);
int __nyancc_legacy_vsscanf(const char *, const char *, va_list);
int __nyancc_legacy_fscanf(FILE *, const char *, ...);
FILE *fmemopen(void *, size_t, const char *);
void flockfile(FILE *);
void funlockfile(FILE *);

/* These directives need C23 handling beyond the host scanner. */
static int needs_c23(const char *p) {
    while (*p) {
        if (*p++ != '%') continue;
        if (*p == '%') { ++p; continue; }
        { const char *q = p; while (*q >= '0' && *q <= '9') ++q; if (*q == '$') p = q + 1; }
        if (*p == '*') return 1;
        while (*p >= '0' && *p <= '9') ++p;
        if (*p == 'w' || *p == 'b' || *p == 'i') return 1;
        while (*p && strchr("hljztL", *p)) ++p;
        if (*p == 'i' || *p == 'b' || *p == 'c') return 1;
        if (*p == '[') {
            ++p;
            if (*p == '^') ++p;
            if (*p == ']') ++p;
            while (*p && *p != ']') ++p;
        }
        if (*p) ++p;
    }
    return 0;
}

static int digit(int c) {
    if (c >= '0' && c <= '9') return c - '0';
    if (c >= 'a' && c <= 'f') return c - 'a' + 10;
    if (c >= 'A' && c <= 'F') return c - 'A' + 10;
    return -1;
}

/* len: default, hh, h, l, ll, j, z, t, w8/16/32/64, wf8/16/32/64 */
static void store_signed(void *p, int len, long long v) {
    switch (len) {
    case 1: *(signed char *)p = v; break;
    case 2: *(short *)p = v; break;
    case 3: *(long *)p = v; break;
    case 4: *(long long *)p = v; break;
    case 5: *(intmax_t *)p = v; break;
    case 6: *(ptrdiff_t *)p = v; break;
    case 7: *(ptrdiff_t *)p = v; break;
    case 8: *(int_least8_t *)p = v; break;
    case 9: *(int_least16_t *)p = v; break;
    case 10: *(int_least32_t *)p = v; break;
    case 11: *(int_least64_t *)p = v; break;
    case 12: *(int_fast8_t *)p = v; break;
    case 13: *(int_fast16_t *)p = v; break;
    case 14: *(int_fast32_t *)p = v; break;
    case 15: *(int_fast64_t *)p = v; break;
    default: *(int *)p = v; break;
    }
}
static void store_unsigned(void *p, int len, unsigned long long v) {
    switch (len) {
    case 1: *(unsigned char *)p = v; break;
    case 2: *(unsigned short *)p = v; break;
    case 3: *(unsigned long *)p = v; break;
    case 4: *(unsigned long long *)p = v; break;
    case 5: *(uintmax_t *)p = v; break;
    case 6: *(size_t *)p = v; break;
    case 7: *(size_t *)p = v; break;
    case 8: *(uint_least8_t *)p = v; break;
    case 9: *(uint_least16_t *)p = v; break;
    case 10: *(uint_least32_t *)p = v; break;
    case 11: *(uint_least64_t *)p = v; break;
    case 12: *(uint_fast8_t *)p = v; break;
    case 13: *(uint_fast16_t *)p = v; break;
    case 14: *(uint_fast32_t *)p = v; break;
    case 15: *(uint_fast64_t *)p = v; break;
    default: *(unsigned int *)p = v; break;
    }
}

static void *positional_arg(va_list ap, int pos) {
    va_list copy;
    void *p = NULL;
    va_copy(copy, ap);
    while (pos-- > 0) p = va_arg(copy, void *);
    va_end(copy);
    return p;
}

static wint_t read_narrow_character(void *input) {
    int c = fgetc(input);
    return c == EOF ? WEOF : (wint_t)c;
}

static int scan(FILE *s, const char *fmt, va_list ap) {
    int assigned = 0, completed = 0, c;
    unsigned long count = 0;
    while (*fmt) {
        const char *start;
        int suppress = 0, len = 0, pos = 0, conv, base, negative, digits, got;
        unsigned long long width = ULLONG_MAX;
        unsigned long long value;
        if (isspace((unsigned char)*fmt)) {
            while (isspace((unsigned char)*fmt)) ++fmt;
            while ((c = fgetc(s)) != EOF && isspace((unsigned char)c)) ++count;
            if (c != EOF) ungetc(c, s);
            continue;
        }
        if (*fmt != '%' || fmt[1] == '%') {
            int expect = (unsigned char)*fmt++;
            if (expect == '%') {
                ++fmt;
                while ((c = fgetc(s)) != EOF && isspace((unsigned char)c)) ++count;
                if (c != EOF) ungetc(c, s);
            }
            c = fgetc(s);
            if (c == EOF) return completed ? assigned : EOF;
            if (c != expect) { ungetc(c, s); return assigned; }
            ++count;
            continue;
        }
        start = fmt++;
        { const char *q = fmt; int x = 0;
          while (*q >= '0' && *q <= '9') { if (x < 1000000) x = x * 10 + *q - '0'; ++q; }
          if (*q == '$') { pos = x; fmt = q + 1; } }
        if (*fmt == '*') { suppress = 1; ++fmt; }
        int has_width = *fmt >= '0' && *fmt <= '9';
        if (has_width) {
            width = 0;
            while (*fmt >= '0' && *fmt <= '9') {
                int d = *fmt++ - '0';
                width = width > (ULLONG_MAX - d) / 10 ? ULLONG_MAX : width * 10 + d;
            }
        }
        if (*fmt == 'h') { ++fmt; len = 2; if (*fmt == 'h') { ++fmt; len = 1; } }
        else if (*fmt == 'l') { ++fmt; len = 3; if (*fmt == 'l') { ++fmt; len = 4; } }
        else if (*fmt == 'j') { ++fmt; len = 5; }
        else if (*fmt == 'z') { ++fmt; len = 6; }
        else if (*fmt == 't') { ++fmt; len = 7; }
        else if (*fmt == 'L') { ++fmt; }
        else if (*fmt == 'w') {
            int fast = 0, bits = 0;
            ++fmt;
            if (*fmt == 'f') { fast = 1; ++fmt; }
            while (*fmt >= '0' && *fmt <= '9') { if (bits < 1000) bits = bits * 10 + *fmt - '0'; ++fmt; }
            if (bits == 8) len = 8; else if (bits == 16) len = 9;
            else if (bits == 32) len = 10; else if (bits == 64) len = 11;
            else return assigned;
            if (fast) len += 4;
        }
        int allocated = *fmt == 'm'; /* glibc's allocation modifier */
        if (allocated) ++fmt;
        conv = (unsigned char)*fmt;
        if (!conv) return assigned;
        ++fmt;
        if (conv == 'n') {
            if (!suppress) store_signed(pos ? positional_arg(ap, pos) : va_arg(ap, void *), len, count);
            continue;
        }
        if (conv == 'c' && !allocated) {
            void *dest = suppress ? NULL : pos ? positional_arg(ap, pos) : va_arg(ap, void *);
            size_t field = has_width ? width : 1;
            int result = scan_characters(s, read_narrow_character, field, 0, len == 3, dest);
            if (result <= 0) return result < 0 && !completed ? EOF : assigned;
            count += field;
            completed = 1;
            if (!suppress) ++assigned;
            continue;
        }
        if (conv != 'b' && conv != 'i' && conv != 'd' && conv != 'u' && conv != 'o' && conv != 'x' && conv != 'X') {
            char *spec;
            size_t n;
            long used = -1;
            int result;
            if (conv == '[') {
                if (*fmt == '^') ++fmt;
                if (*fmt == ']') ++fmt;
                while (*fmt && *fmt != ']') ++fmt;
                if (*fmt) ++fmt;
            }
            n = fmt - start;
            spec = malloc(n + 4);
            if (!spec) return assigned;
            if (pos) {
                const char *q = start + 1;
                while (*q >= '0' && *q <= '9') ++q;
                ++q; /* $: the individual call has only one destination */
                spec[0] = '%';
                memcpy(spec + 1, q, fmt - q);
                n = 1 + (fmt - q);
            } else memcpy(spec, start, n);
            spec[n++] = '%'; spec[n++] = 'l'; spec[n++] = 'n'; spec[n] = 0;
            if (suppress) result = __nyancc_legacy_fscanf(s, spec, &used);
            else result = __nyancc_legacy_fscanf(s, spec, pos ? positional_arg(ap, pos) : va_arg(ap, void *), &used);
            free(spec);
            if (used < 0) return result == EOF && !completed ? EOF : assigned;
            count += used;
            completed = 1;
            if (!suppress) ++assigned;
            continue;
        }
        while ((c = fgetc(s)) != EOF && isspace((unsigned char)c)) ++count;
        if (c == EOF) return completed ? assigned : EOF;
        negative = 0; digits = 0; value = 0; got = 0;
        if (width > 0 && (c == '+' || c == '-')) {
            negative = c == '-'; ++count; --width; got = 1;
            c = width ? fgetc(s) : EOF;
        }
        base = conv == 'i' ? 0 : conv == 'b' ? 2 : conv == 'o' ? 8 : (conv == 'x' || conv == 'X') ? 16 : 10;
        if (width > 0 && c == '0') {
            ++count; --width; ++digits; got = 1;
            c = width ? fgetc(s) : EOF;
            if (width > 0 && ((base == 0 || base == 16) && (c == 'x' || c == 'X'))) {
                base = 16; ++count; --width; digits = 0;
                c = width ? fgetc(s) : EOF;
            } else if (width > 0 && ((base == 0 || base == 2) && (c == 'b' || c == 'B'))) {
                base = 2; ++count; --width; digits = 0;
                c = width ? fgetc(s) : EOF;
            } else if (!base) base = 8;
        }
        if (!base) base = 10;
        while (width > 0 && c != EOF && digit(c) >= 0 && digit(c) < base) {
            unsigned d = digit(c);
            if (value > (ULLONG_MAX - d) / (unsigned)base) value = ULLONG_MAX;
            else value = value * (unsigned)base + d;
            digits = 1; ++count; --width; got = 1;
            c = width ? fgetc(s) : EOF;
        }
        if (c != EOF) ungetc(c, s);
        if (!digits) return !got && c == EOF && !completed ? EOF : assigned;
        if (negative) value = 0ULL - value;
        if (!suppress) {
            void *p = pos ? positional_arg(ap, pos) : va_arg(ap, void *);
            if (conv == 'i' || conv == 'd') store_signed(p, len, (long long)value);
            else store_unsigned(p, len, value);
            ++assigned;
        }
        completed = 1;
    }
    return assigned;
}

int __nyancc_c23_vfscanf(FILE *s, const char *fmt, va_list ap) {
    int r;
    if (!needs_c23(fmt)) return __nyancc_legacy_vfscanf(s, fmt, ap);
    flockfile(s);
    r = scan(s, fmt, ap);
    funlockfile(s);
    return r;
}
int __nyancc_c23_vsscanf(const char *s, const char *fmt, va_list ap) {
    FILE *f;
    int r;
    if (!needs_c23(fmt)) return __nyancc_legacy_vsscanf(s, fmt, ap);
    f = fmemopen((void *)s, strlen(s), "r");
    if (!f) return EOF;
    r = scan(f, fmt, ap);
    fclose(f);
    return r;
}
