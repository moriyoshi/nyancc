/* C23 UTF-8 conversion for GNU libc versions before mbrtoc8/c8rtomb.
 * Like glibc's implementations, this reserves the high __count bit and
 * __value while a UTF-8 sequence is pending. GNU conversion modules must
 * preserve their completed-character shift state in the other count bits.
 */
#include <errno.h>
#include <limits.h>
#include <uchar.h>

#define PENDING 0x80000000U
#define BAD ((size_t)-1)
#define MORE ((size_t)-2)
#define EMIT ((size_t)-3)

static thread_local mbstate_t input_state;
static thread_local mbstate_t output_state;

size_t mbrtoc8(char8_t *restrict out, const char *restrict s, size_t n,
               mbstate_t *restrict state) {
    char32_t c;
    size_t result;
    unsigned int packed;
    if (!state) state = &input_state;
    if (!s) { out = 0; s = ""; n = 1; }
    if ((unsigned int)state->__count & PENDING) {
        packed = state->__value.__wch;
        if (out) *out = (char8_t)packed;
        packed >>= 8;
        state->__value.__wch = packed;
        if (!packed) state->__count = (int)((unsigned int)state->__count & ~PENDING);
        return EMIT;
    }
    result = mbrtoc32(&c, s, n, state);
    if (result == BAD || result == MORE) return result;
    if (c > 0x10ffff || (c >= 0xd800 && c <= 0xdfff)) {
        errno = EILSEQ;
        return BAD;
    }
    if (c < 0x80) {
        if (out) *out = (char8_t)c;
        return result;
    }
    if (c < 0x800) {
        if (out) *out = (char8_t)(0xc0 | (c >> 6));
        packed = 0x80 | (c & 0x3f);
    } else if (c < 0x10000) {
        if (out) *out = (char8_t)(0xe0 | (c >> 12));
        packed = (0x80 | ((c >> 6) & 0x3f)) | ((0x80 | (c & 0x3f)) << 8);
    } else {
        if (out) *out = (char8_t)(0xf0 | (c >> 18));
        packed = (0x80 | ((c >> 12) & 0x3f)) | ((0x80 | ((c >> 6) & 0x3f)) << 8) | ((0x80 | (c & 0x3f)) << 16);
    }
    state->__value.__wch = packed;
    state->__count = (int)((unsigned int)state->__count | PENDING);
    return result;
}

size_t c8rtomb(char *restrict s, char8_t c8, mbstate_t *restrict state) {
    char buffer[MB_LEN_MAX];
    unsigned int c = c8, value, remaining, first;
    if (!state) state = &output_state;
    if (!s) { s = buffer; c = 0; }
    if (!((unsigned int)state->__count & PENDING)) {
        if (c < 0x80) return c32rtomb(s, (char32_t)c, state);
        if (c >= 0xc2 && c <= 0xdf) { remaining = 1; value = c & 0x1f; }
        else if (c >= 0xe0 && c <= 0xef) { remaining = 2; value = c & 0x0f; }
        else if (c >= 0xf0 && c <= 0xf4) { remaining = 3; value = c & 0x07; }
        else { errno = EILSEQ; return BAD; }
        state->__value.__wch = (c << 24) | (remaining << 21) | value;
        state->__count = (int)((unsigned int)state->__count | PENDING);
        return 0;
    }
    value = state->__value.__wch;
    first = value >> 24;
    remaining = (value >> 21) & 3;
    if (c < 0x80 || c > 0xbf ||
        (first == 0xe0 && remaining == 2 && c < 0xa0) ||
        (first == 0xed && remaining == 2 && c >= 0xa0) ||
        (first == 0xf0 && remaining == 3 && c < 0x90) ||
        (first == 0xf4 && remaining == 3 && c >= 0x90)) {
        errno = EILSEQ;
        return BAD;
    }
    value = ((value & 0x1fffff) << 6) | (c & 0x3f);
    --remaining;
    if (remaining) {
        state->__value.__wch = (first << 24) | (remaining << 21) | value;
        return 0;
    }
    state->__count = (int)((unsigned int)state->__count & ~PENDING);
    state->__value.__wch = 0;
    return c32rtomb(s, (char32_t)value, state);
}
