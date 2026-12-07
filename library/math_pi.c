/* C23 pi-scaled trigonometric functions for hosts lacking them. */
#include <math.h>
#include <float.h>
#include <fenv.h>
#include <errno.h>

static const long double nyancc_pi = 3.1415926535897932384626433832795028841971693993751L;

static long double nyancc_acospi(long double x) {
    if (x == 1.0L) return 0.0L;
    if (x == -1.0L) return 1.0L;
    if (x == 0.0L) return 0.5L;
    return acosl(x) / nyancc_pi;
}
static long double nyancc_asinpi(long double x) {
    if (x == 0.0L) return x;
    if (x == 1.0L || x == -1.0L) return x * 0.5L;
    return asinl(x) / nyancc_pi;
}
static long double nyancc_atanpi(long double x) {
    if (x == 0.0L) return x;
    if (isinf(x)) return copysignl(0.5L, x);
    if (x == 1.0L || x == -1.0L) return x * 0.25L;
    return atanl(x) / nyancc_pi;
}
static long double nyancc_atan2pi(long double y, long double x) {
    if (isnan(x) || isnan(y)) return atan2l(y, x);
    if (y == 0.0L) return signbit(x) ? copysignl(1.0L, y) : y;
    if (x == 0.0L) return copysignl(0.5L, y);
    if (isinf(y)) {
        if (isinf(x)) return copysignl(signbit(x) ? 0.75L : 0.25L, y);
        return copysignl(0.5L, y);
    }
    if (isinf(x)) return copysignl(signbit(x) ? 1.0L : 0.0L, y);
    if (x == y) return x > 0.0L ? 0.25L : -0.75L;
    if (x == -y) return y > 0.0L ? 0.75L : -0.25L;
    return atan2l(y, x) / nyancc_pi;
}
/* Reduce modulo two first, preserving small distances from half-integers. */
static long double nyancc_sinpi(long double x) {
    long double r = fmodl(x, 2.0L);
    long double a = fabsl(r);
    long double v;
    if (a == 0.0L || a == 1.0L) return copysignl(0.0L, x);
    if (a == 0.5L) return copysignl(1.0L, x);
    if (a == 1.5L) return copysignl(-1.0L, -x);
    if (a > 1.0L) a = 2.0L - a;
    /* Fold onto [0, 1/2] with exact subtractions so that arguments close to
       an integer keep their full relative precision. */
    if (a > 0.5L) a = 1.0L - a;
    if (a > 0.25L) v = cosl(nyancc_pi * (0.5L - a));
    else v = sinl(nyancc_pi * a);
    if (fabsl(r) > 1.0L) v = -v;
    return signbit(x) ? -v : v;
}
static long double nyancc_cospi(long double x) {
    long double a = fabsl(fmodl(x, 2.0L));
    int neg = 0;
    if (a == 0.5L || a == 1.5L) return 0.0L;
    if (a > 1.0L) a = 2.0L - a;
    if (a > 0.5L) { a = 1.0L - a; neg = 1; }
    if (a == 0.0L) return neg ? -1.0L : 1.0L;
    long double v = a > 0.25L ? sinl(nyancc_pi * (0.5L - a)) : cosl(nyancc_pi * a);
    return neg ? -v : v;
}
static long double nyancc_tanpi(long double x) {
    long double r = fmodl(x, 2.0L);
    long double a = fabsl(r);
    if (a == 0.0L || a == 1.0L) {
        long double z = copysignl(0.0L, x);
        return a == 1.0L ? -z : z;
    }
    if (a == 0.5L || a == 1.5L) {
        errno = ERANGE;
        feraiseexcept(FE_DIVBYZERO);
        return copysignl(HUGE_VALL, (r == 0.5L || r == -1.5L) ? 1.0L : -1.0L);
    }
    /* tan(pi/4 + k*pi) is exactly +-1; dividing sine by cosine is not. */
    {
        long double t = fmodl(x, 1.0L);
        if (t == 0.25L || t == -0.75L) return 1.0L;
        if (t == -0.25L || t == 0.75L) return -1.0L;
    }
    return nyancc_sinpi(x) / nyancc_cospi(x);
}
#define NYANCC_UNARY(name) \
    double name(double x) { return (double)nyancc_##name((long double)x); } \
    float name##f(float x) { return (float)nyancc_##name((long double)x); } \
    long double name##l(long double x) { return nyancc_##name(x); }
NYANCC_UNARY(acospi)
NYANCC_UNARY(cospi)
/* For nonzero tiny inputs, asin(x)/pi and atan(x)/pi are inexact.
   Their conversion (or the long-double division itself) may round to zero. */
#define NYANCC_INVERSE_TINY(name, T, suffix, minval) \
    T name##suffix(T x) { \
        T result = (T)nyancc_##name((long double)x); \
        if (x != 0 && isfinite(x) && fabsl((long double)result) < (long double)(minval)) \
            errno = ERANGE; \
        return result; \
    }
NYANCC_INVERSE_TINY(asinpi, float, f, FLT_MIN)
NYANCC_INVERSE_TINY(asinpi, double, , DBL_MIN)
NYANCC_INVERSE_TINY(asinpi, long double, l, LDBL_MIN)
NYANCC_INVERSE_TINY(atanpi, float, f, FLT_MIN)
NYANCC_INVERSE_TINY(atanpi, double, , DBL_MIN)
NYANCC_INVERSE_TINY(atanpi, long double, l, LDBL_MIN)
#undef NYANCC_INVERSE_TINY
/* Report subnormal results consistently with the other math fallbacks.
   Exact zeros at integer arguments are not range errors. */
#define NYANCC_TINY_UNARY(name, T, suffix, minval) \
    T name##suffix(T x) { \
        T result = (T)nyancc_##name((long double)x); \
        if (isfinite(result) && result != 0 && fabsl((long double)result) < (long double)(minval)) \
            errno = ERANGE; \
        return result; \
    }
NYANCC_TINY_UNARY(sinpi, float, f, FLT_MIN)
NYANCC_TINY_UNARY(sinpi, double, , DBL_MIN)
NYANCC_TINY_UNARY(sinpi, long double, l, LDBL_MIN)
NYANCC_TINY_UNARY(tanpi, float, f, FLT_MIN)
NYANCC_TINY_UNARY(tanpi, double, , DBL_MIN)
NYANCC_TINY_UNARY(tanpi, long double, l, LDBL_MIN)
#undef NYANCC_TINY_UNARY
double atan2pi(double y, double x) { return (double)nyancc_atan2pi(y, x); }
float atan2pif(float y, float x) { return (float)nyancc_atan2pi(y, x); }
long double atan2pil(long double y, long double x) { return nyancc_atan2pi(y, x); }
