/* C23 wide integer scanning on libcs without __isoc23_vfwscanf.
 * c23_wscanf_input.c precedes this translation unit. */
#include <stdlib.h>
#include <stdarg.h>
#include <stdint.h>
#include <stddef.h>
#include <string.h>

int __nyancc_legacy_vfwscanf(FILE *, const wchar_t *, va_list);
int __nyancc_legacy_vswscanf(const wchar_t *, const wchar_t *, va_list);
int __nyancc_legacy_fwscanf(FILE *, const wchar_t *, ...);
int __nyancc_legacy_swscanf(const wchar_t *, const wchar_t *, ...);
void flockfile(FILE *);
void funlockfile(FILE *);

/* These directives need C23 handling beyond the host scanner. */
static int needs_c23_wide(const wchar_t *p) {
    while (*p) {
        if (*p++ != L'%') continue;
        if (*p == L'%') { ++p; continue; }
        { const wchar_t *q = p; while (*q >= L'0' && *q <= L'9') ++q; if (*q == L'$') p = q + 1; }
        if (*p == L'*') return 1;
        while (*p >= L'0' && *p <= L'9') ++p;
        if (*p == L'w' || *p == L'b' || *p == L'i') return 1;
        while (*p && wcschr(L"hljztL", *p)) ++p;
        if (*p == L'i' || *p == L'b' || *p == L'c') return 1;
        if (*p == L'[') {
            ++p; if (*p == L'^') ++p; if (*p == L']') ++p;
            while (*p && *p != L']') ++p;
        }
        if (*p) ++p;
    }
    return 0;
}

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

static wint_t read_wide_character(void *input) {
    return __nyancc_wscan_input_get(input);
}

static int scan_wide(struct __nyancc_wscan_input *in, const wchar_t *fmt, va_list ap) {
    int assigned = 0, completed = 0;
    wint_t c;
    while (*fmt) {
        const wchar_t *start;
        int suppress = 0, len = 0, pos = 0, conv, base, result;
        unsigned long width = ULONG_MAX;
        unsigned long long value;
        if (iswspace(*fmt)) {
            while (iswspace(*fmt)) ++fmt;
            while ((c = __nyancc_wscan_input_get(in)) != WEOF && iswspace(c)) {}
            if (c != WEOF) __nyancc_wscan_input_unget(in, c);
            continue;
        }
        if (*fmt != L'%' || fmt[1] == L'%') {
            wint_t expect = *fmt++;
            if (expect == L'%') {
                ++fmt;
                while ((c = __nyancc_wscan_input_get(in)) != WEOF && iswspace(c)) {}
                if (c != WEOF) __nyancc_wscan_input_unget(in, c);
            }
            c = __nyancc_wscan_input_get(in);
            if (c == WEOF) return completed ? assigned : EOF;
            if (c != expect) { __nyancc_wscan_input_unget(in, c); return assigned; }
            continue;
        }
        start = fmt++;
        { const wchar_t *q = fmt; int x = 0;
          while (*q >= L'0' && *q <= L'9') { if (x < 1000000) x = x * 10 + *q - L'0'; ++q; }
          if (*q == L'$') { pos = x; fmt = q + 1; } }
        if (*fmt == L'*') { suppress = 1; ++fmt; }
        int has_width = *fmt >= L'0' && *fmt <= L'9';
        if (has_width) {
            width = 0;
            while (*fmt >= L'0' && *fmt <= L'9') {
                unsigned d = *fmt++ - L'0';
                width = width > (ULONG_MAX - d) / 10 ? ULONG_MAX : width * 10 + d;
            }
        }
        if (*fmt == L'h') { ++fmt; len = 2; if (*fmt == L'h') { ++fmt; len = 1; } }
        else if (*fmt == L'l') { ++fmt; len = 3; if (*fmt == L'l') { ++fmt; len = 4; } }
        else if (*fmt == L'j') { ++fmt; len = 5; }
        else if (*fmt == L'z') { ++fmt; len = 6; }
        else if (*fmt == L't') { ++fmt; len = 7; }
        else if (*fmt == L'L') { ++fmt; }
        else if (*fmt == L'w') {
            int fast = 0, bits = 0;
            ++fmt;
            if (*fmt == L'f') { fast = 1; ++fmt; }
            while (*fmt >= L'0' && *fmt <= L'9') { if (bits < 1000) bits = bits * 10 + *fmt - L'0'; ++fmt; }
            if (bits == 8) len = 8; else if (bits == 16) len = 9;
            else if (bits == 32) len = 10; else if (bits == 64) len = 11;
            else return assigned;
            if (fast) len += 4;
        }
        int allocated = *fmt == L'm';
        if (allocated) ++fmt;
        conv = *fmt;
        if (!conv) return assigned;
        ++fmt;
        if (conv == L'n') {
            if (!suppress) store_signed(pos ? positional_arg(ap, pos) : va_arg(ap, void *), len, in->consumed);
            continue;
        }
        if (conv == L'c' && !allocated) {
            void *dest = suppress ? NULL : pos ? positional_arg(ap, pos) : va_arg(ap, void *);
            size_t field = has_width ? width : 1;
            int result = scan_characters(in, read_wide_character, field, 1, len == 3, dest);
            if (result <= 0) return result < 0 && !completed ? EOF : assigned;
            completed = 1;
            if (!suppress) ++assigned;
            continue;
        }
        if (conv != L'b' && conv != L'i' && conv != L'd' && conv != L'u' && conv != L'o' && conv != L'x' && conv != L'X') {
            wchar_t *spec;
            size_t n;
            long used = -1;
            void *dest = NULL;
            if (conv == L'[') {
                if (*fmt == L'^') ++fmt;
                if (*fmt == L']') ++fmt;
                while (*fmt && *fmt != L']') ++fmt;
                if (*fmt) ++fmt;
            }
            n = fmt - start;
            spec = malloc((n + 4) * sizeof(*spec));
            if (!spec) return assigned;
            if (pos) {
                const wchar_t *q = start + 1;
                while (*q >= L'0' && *q <= L'9') ++q;
                ++q;
                spec[0] = L'%';
                wmemcpy(spec + 1, q, fmt - q);
                n = 1 + (fmt - q);
            } else wmemcpy(spec, start, n);
            spec[n++] = L'%'; spec[n++] = L'l'; spec[n++] = L'n'; spec[n] = 0;
            if (!suppress) dest = pos ? positional_arg(ap, pos) : va_arg(ap, void *);
            if (in->stream) {
                if (suppress) result = __nyancc_legacy_fwscanf(in->stream, spec, &used);
                else result = __nyancc_legacy_fwscanf(in->stream, spec, dest, &used);
            } else {
                if (suppress) result = __nyancc_legacy_swscanf(in->next, spec, &used);
                else result = __nyancc_legacy_swscanf(in->next, spec, dest, &used);
            }
            free(spec);
            in->can_unget = 0;
            if (used < 0) return result == EOF && !completed ? EOF : assigned;
            in->consumed += used;
            if (!in->stream) in->next += used;
            completed = 1;
            if (!suppress) ++assigned;
            continue;
        }
        base = conv == L'i' ? 0 : conv == L'b' ? 2 : conv == L'o' ? 8 : (conv == L'x' || conv == L'X') ? 16 : 10;
        result = __nyancc_wscan_integer(in, width, base, &value);
        if (result <= 0) return result < 0 && !completed ? EOF : assigned;
        if (!suppress) {
            void *p = pos ? positional_arg(ap, pos) : va_arg(ap, void *);
            if (conv == L'i' || conv == L'd') store_signed(p, len, (long long)value);
            else store_unsigned(p, len, value);
            ++assigned;
        }
        completed = 1;
    }
    return assigned;
}

int __nyancc_c23_vfwscanf(FILE *s, const wchar_t *fmt, va_list ap) {
    struct __nyancc_wscan_input in;
    int r;
    if (!needs_c23_wide(fmt)) return __nyancc_legacy_vfwscanf(s, fmt, ap);
    __nyancc_wscan_input_stream(&in, s);
    flockfile(s);
    r = scan_wide(&in, fmt, ap);
    funlockfile(s);
    return r;
}
int __nyancc_c23_vswscanf(const wchar_t *s, const wchar_t *fmt, va_list ap) {
    struct __nyancc_wscan_input in;
    if (!needs_c23_wide(fmt)) return __nyancc_legacy_vswscanf(s, fmt, ap);
    __nyancc_wscan_input_string(&in, s);
    return scan_wide(&in, fmt, ap);
}
