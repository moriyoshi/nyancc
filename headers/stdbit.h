/* C23 bit and byte utilities for nyancc's little-endian LP64 target. */
#ifndef __NYANCC_STDBIT_H
#define __NYANCC_STDBIT_H
typedef __NYANCC_SIZE_TYPE__ size_t;
#define __STDC_VERSION_STDBIT_H__ 202311L
#define __STDC_ENDIAN_LITTLE__ 1234
#define __STDC_ENDIAN_BIG__ 4321
#define __STDC_ENDIAN_NATIVE__ __STDC_ENDIAN_LITTLE__

#define __NYANCC_STDBIT_DECLARE(T, suffix) \
    unsigned int stdc_leading_zeros_##suffix(T) [[unsequenced]]; \
    unsigned int stdc_leading_ones_##suffix(T) [[unsequenced]]; \
    unsigned int stdc_trailing_zeros_##suffix(T) [[unsequenced]]; \
    unsigned int stdc_trailing_ones_##suffix(T) [[unsequenced]]; \
    unsigned int stdc_first_leading_zero_##suffix(T) [[unsequenced]]; \
    unsigned int stdc_first_leading_one_##suffix(T) [[unsequenced]]; \
    unsigned int stdc_first_trailing_zero_##suffix(T) [[unsequenced]]; \
    unsigned int stdc_first_trailing_one_##suffix(T) [[unsequenced]]; \
    unsigned int stdc_count_zeros_##suffix(T) [[unsequenced]]; \
    unsigned int stdc_count_ones_##suffix(T) [[unsequenced]]; \
    bool stdc_has_single_bit_##suffix(T) [[unsequenced]]; \
    unsigned int stdc_bit_width_##suffix(T) [[unsequenced]]; \
    T stdc_bit_floor_##suffix(T) [[unsequenced]]; \
    T stdc_bit_ceil_##suffix(T) [[unsequenced]];

__NYANCC_STDBIT_DECLARE(unsigned char, uc)
__NYANCC_STDBIT_DECLARE(unsigned short, us)
__NYANCC_STDBIT_DECLARE(unsigned int, ui)
__NYANCC_STDBIT_DECLARE(unsigned long, ul)
__NYANCC_STDBIT_DECLARE(unsigned long long, ull)
#undef __NYANCC_STDBIT_DECLARE

/* Floor and ceiling retain the type of their argument. */
#define __NYANCC_STDBIT_BITINT(width, T, suffix) \
    static inline unsigned _BitInt(width) __nyancc_stdbit_bit_floor_b##width(unsigned _BitInt(width) __nyancc_x) { \
        return stdc_bit_floor_##suffix((T)__nyancc_x); \
    } \
    static inline unsigned _BitInt(width) __nyancc_stdbit_bit_ceil_b##width(unsigned _BitInt(width) __nyancc_x) { \
        return stdc_bit_ceil_##suffix((T)__nyancc_x); \
    }

__NYANCC_STDBIT_BITINT(8, unsigned char, uc)
__NYANCC_STDBIT_BITINT(16, unsigned short, us)
__NYANCC_STDBIT_BITINT(32, unsigned int, ui)
__NYANCC_STDBIT_BITINT(64, unsigned long, ul)
#undef __NYANCC_STDBIT_BITINT

#define __NYANCC_STDBIT_DISPATCH(op, x, b8, b16, b32, b64) \
    _Generic((x), unsigned char: stdc_##op##_uc, unsigned short: stdc_##op##_us, \
             unsigned int: stdc_##op##_ui, unsigned long: stdc_##op##_ul, \
             unsigned long long: stdc_##op##_ull, unsigned _BitInt(8): b8, \
             unsigned _BitInt(16): b16, unsigned _BitInt(32): b32, unsigned _BitInt(64): b64)(x)

#define __NYANCC_STDBIT(op, x) \
    __NYANCC_STDBIT_DISPATCH(op, x, stdc_##op##_uc, stdc_##op##_us, stdc_##op##_ui, stdc_##op##_ul)
#define __NYANCC_STDBIT_RETAIN_TYPE(op, x) \
    __NYANCC_STDBIT_DISPATCH(op, x, __nyancc_stdbit_##op##_b8, __nyancc_stdbit_##op##_b16, \
                        __nyancc_stdbit_##op##_b32, __nyancc_stdbit_##op##_b64)

#define stdc_leading_zeros(x) __NYANCC_STDBIT(leading_zeros, (x))
#define stdc_leading_ones(x) __NYANCC_STDBIT(leading_ones, (x))
#define stdc_trailing_zeros(x) __NYANCC_STDBIT(trailing_zeros, (x))
#define stdc_trailing_ones(x) __NYANCC_STDBIT(trailing_ones, (x))
#define stdc_first_leading_zero(x) __NYANCC_STDBIT(first_leading_zero, (x))
#define stdc_first_leading_one(x) __NYANCC_STDBIT(first_leading_one, (x))
#define stdc_first_trailing_zero(x) __NYANCC_STDBIT(first_trailing_zero, (x))
#define stdc_first_trailing_one(x) __NYANCC_STDBIT(first_trailing_one, (x))
#define stdc_count_zeros(x) __NYANCC_STDBIT(count_zeros, (x))
#define stdc_count_ones(x) __NYANCC_STDBIT(count_ones, (x))
#define stdc_has_single_bit(x) __NYANCC_STDBIT(has_single_bit, (x))
#define stdc_bit_width(x) __NYANCC_STDBIT(bit_width, (x))
#define stdc_bit_floor(x) __NYANCC_STDBIT_RETAIN_TYPE(bit_floor, (x))
#define stdc_bit_ceil(x) __NYANCC_STDBIT_RETAIN_TYPE(bit_ceil, (x))
#endif
