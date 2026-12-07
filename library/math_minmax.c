/* C23 maximum and minimum functions for older host math libraries. */
#include <math.h>
#include <fenv.h>

#define NYANCC_MINMAX(T, S, ABS) \
static T nyancc_minmax##S(T x, T y, int maximum, int magnitude, int number) { \
    int xn = isnan(x), yn = isnan(y); \
    if (issignaling(x) || issignaling(y)) feraiseexcept(FE_INVALID); \
    if (xn || yn) { \
        if (number && xn != yn) return xn ? y : x; \
        return xn ? x + x : y + y; \
    } \
    if (magnitude) { \
        T ax = ABS(x), ay = ABS(y); \
        if (ax > ay) return maximum ? x : y; \
        if (ax < ay) return maximum ? y : x; \
    } \
    if (x > y) return maximum ? x : y; \
    if (x < y) return maximum ? y : x; \
    if (x == 0 && y == 0) { \
        if (maximum) return signbit(x) ? y : x; \
        return signbit(x) ? x : y; \
    } \
    return x; \
} \
T fmaximum##S(T x, T y) { return nyancc_minmax##S(x, y, 1, 0, 0); } \
T fminimum##S(T x, T y) { return nyancc_minmax##S(x, y, 0, 0, 0); } \
T fmaximum_mag##S(T x, T y) { return nyancc_minmax##S(x, y, 1, 1, 0); } \
T fminimum_mag##S(T x, T y) { return nyancc_minmax##S(x, y, 0, 1, 0); } \
T fmaximum_num##S(T x, T y) { return nyancc_minmax##S(x, y, 1, 0, 1); } \
T fminimum_num##S(T x, T y) { return nyancc_minmax##S(x, y, 0, 0, 1); } \
T fmaximum_mag_num##S(T x, T y) { return nyancc_minmax##S(x, y, 1, 1, 1); } \
T fminimum_mag_num##S(T x, T y) { return nyancc_minmax##S(x, y, 0, 1, 1); }

NYANCC_MINMAX(float, f, fabsf)
NYANCC_MINMAX(double, , fabs)
NYANCC_MINMAX(long double, l, fabsl)
