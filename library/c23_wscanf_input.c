/* Input cursor for the wide scanf fallback under development.
 * The scanner may put back its most recently read character, once. */
#include <stdio.h>
#include <wchar.h>
#include <wctype.h>
#include <limits.h>

struct __nyancc_wscan_input {
    FILE *stream;
    const wchar_t *next;
    wint_t last;
    unsigned long consumed;
    int can_unget;
};

static void __nyancc_wscan_input_stream(struct __nyancc_wscan_input *in, FILE *stream) {
    in->stream = stream;
    in->next = 0;
    in->last = WEOF;
    in->consumed = 0;
    in->can_unget = 0;
}

static void __nyancc_wscan_input_string(struct __nyancc_wscan_input *in, const wchar_t *source) {
    in->stream = 0;
    in->next = source;
    in->last = WEOF;
    in->consumed = 0;
    in->can_unget = 0;
}

static wint_t __nyancc_wscan_input_get(struct __nyancc_wscan_input *in) {
    wint_t c;
    if (in->stream) c = fgetwc(in->stream);
    else c = *in->next ? (wint_t)*in->next++ : WEOF;
    if (c != WEOF) {
        ++in->consumed;
        in->last = c;
        in->can_unget = 1;
    } else {
        in->can_unget = 0;
    }
    return c;
}

static int __nyancc_wscan_input_unget(struct __nyancc_wscan_input *in, wint_t c) {
    if (!in->can_unget || c != in->last || c == WEOF) return 0;
    if (in->stream) {
        if (ungetwc(c, in->stream) == WEOF) return 0;
    } else {
        --in->next;
    }
    --in->consumed;
    in->can_unget = 0;
    return 1;
}

/* Parse one integer input item, leaving assignment and type conversion to the
 * caller. Returns 1 on success, 0 on matching failure, and -1 on input
 * failure. width applies to the item, excluding leading whitespace. */
static int __nyancc_wscan_digit(wint_t c) {
    if (c >= L'0' && c <= L'9') return (int)(c - L'0');
    if (c >= L'a' && c <= L'f') return (int)(c - L'a') + 10;
    if (c >= L'A' && c <= L'F') return (int)(c - L'A') + 10;
    return -1;
}

static int __nyancc_wscan_integer(struct __nyancc_wscan_input *in, unsigned long width,
                        int base, unsigned long long *result) {
    wint_t c;
    int negative = 0, digits = 0;
    unsigned long long value = 0;
    do { c = __nyancc_wscan_input_get(in); } while (c != WEOF && iswspace(c));
    if (c == WEOF) return -1;
    if (!width) { __nyancc_wscan_input_unget(in, c); return 0; }
    if (c == L'+' || c == L'-') {
        negative = c == L'-';
        --width;
        c = width ? __nyancc_wscan_input_get(in) : WEOF;
    }
    if (width && c == L'0') {
        --width;
        digits = 1;
        c = width ? __nyancc_wscan_input_get(in) : WEOF;
        if (width && ((base == 0 || base == 16) && (c == L'x' || c == L'X'))) {
            base = 16; --width; digits = 0;
            c = width ? __nyancc_wscan_input_get(in) : WEOF;
        } else if (width && ((base == 0 || base == 2) && (c == L'b' || c == L'B'))) {
            base = 2; --width; digits = 0;
            c = width ? __nyancc_wscan_input_get(in) : WEOF;
        } else if (!base) base = 8;
    }
    if (!base) base = 10;
    while (width && c != WEOF) {
        int d = __nyancc_wscan_digit(c);
        if (d < 0 || d >= base) break;
        if (value > (ULLONG_MAX - (unsigned)d) / (unsigned)base) value = ULLONG_MAX;
        else value = value * (unsigned)base + (unsigned)d;
        digits = 1;
        --width;
        c = width ? __nyancc_wscan_input_get(in) : WEOF;
    }
    if (c != WEOF) __nyancc_wscan_input_unget(in, c);
    if (!digits) return 0;
    *result = negative ? 0ULL - value : value;
    return 1;
}
