/* External definitions for <stdbit.h> on the LP64 target. */

static unsigned int leading_zeros(unsigned long long x, unsigned int width) {
    unsigned int n = 0;
    while (n < width && ((x >> (width - 1 - n)) & 1) == 0)
        ++n;
    return n;
}

static unsigned int trailing_zeros(unsigned long long x, unsigned int width) {
    unsigned int n = 0;
    while (n < width && ((x >> n) & 1) == 0)
        ++n;
    return n;
}

static unsigned int count_ones(unsigned long long x) {
    unsigned int n = 0;
    while (x != 0) {
        x &= x - 1;
        ++n;
    }
    return n;
}

#define DEFINE_STDBIT(T, suffix, width) \
    unsigned int stdc_leading_zeros_##suffix(T x) { return leading_zeros(x, width); } \
    unsigned int stdc_leading_ones_##suffix(T x) { return leading_zeros((T)~x, width); } \
    unsigned int stdc_trailing_zeros_##suffix(T x) { return trailing_zeros(x, width); } \
    unsigned int stdc_trailing_ones_##suffix(T x) { return trailing_zeros((T)~x, width); } \
    unsigned int stdc_first_leading_zero_##suffix(T x) { \
        unsigned int n = leading_zeros((T)~x, width); \
        return n == width ? 0 : n + 1; \
    } \
    unsigned int stdc_first_leading_one_##suffix(T x) { \
        unsigned int n = leading_zeros(x, width); \
        return n == width ? 0 : n + 1; \
    } \
    unsigned int stdc_first_trailing_zero_##suffix(T x) { \
        unsigned int n = trailing_zeros((T)~x, width); \
        return n == width ? 0 : n + 1; \
    } \
    unsigned int stdc_first_trailing_one_##suffix(T x) { \
        unsigned int n = trailing_zeros(x, width); \
        return n == width ? 0 : n + 1; \
    } \
    unsigned int stdc_count_zeros_##suffix(T x) { return width - count_ones(x); } \
    unsigned int stdc_count_ones_##suffix(T x) { return count_ones(x); } \
    bool stdc_has_single_bit_##suffix(T x) { return x != 0 && (x & (x - 1)) == 0; } \
    unsigned int stdc_bit_width_##suffix(T x) { return width - leading_zeros(x, width); } \
    T stdc_bit_floor_##suffix(T x) { \
        return x == 0 ? 0 : (T)(1ULL << (width - 1 - leading_zeros(x, width))); \
    } \
    T stdc_bit_ceil_##suffix(T x) { \
        if (x <= 1) return 1; \
        unsigned int n = width - leading_zeros(x - 1, width); \
        return n == width ? 0 : (T)(1ULL << n); \
    }

DEFINE_STDBIT(unsigned char, uc, 8)
DEFINE_STDBIT(unsigned short, us, 16)
DEFINE_STDBIT(unsigned int, ui, 32)
DEFINE_STDBIT(unsigned long, ul, 64)
DEFINE_STDBIT(unsigned long long, ull, 64)
