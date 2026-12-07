/* C23 power functions missing from older host libm implementations. */
#include <math.h>
#include <fenv.h>
#include <errno.h>
#include <float.h>

static long double nyancc_power_domain(void) {
    errno = EDOM;
    feraiseexcept(FE_INVALID);
    return NAN;
}
static long double nyancc_power_pole(int negative) {
    errno = ERANGE;
    feraiseexcept(FE_DIVBYZERO);
    return negative ? -HUGE_VALL : HUGE_VALL;
}

#define NYANCC_NARROW(T, S, MAX, MIN) \
static T nyancc_power_narrow##S(long double y) { \
    T result = (T)y; \
    if (isfinite(y) && (fabsl(y) > (long double)(MAX) || \
        (y != 0 && fabsl(y) < (long double)(MIN) && (long double)result != y))) \
        errno = ERANGE; \
    return result; \
}
NYANCC_NARROW(float, f, FLT_MAX, FLT_MIN)
NYANCC_NARROW(double, , DBL_MAX, DBL_MIN)
NYANCC_NARROW(long double, l, LDBL_MAX, LDBL_MIN)

/* Keep the exponent's parity in integer arithmetic: converting a long long
   to float or double can discard its low bit.  Use a long double exponent
   and handle range errors when narrowing the result. */
/* The wide intermediates are evaluated to nearest so that exactly representable
   results are exact; the caller's rounding direction applies when narrowing. */
static long double nyancc_powl_nearest(long double x, long double y) {
    int mode = fegetround();
    long double r;
    fesetround(FE_TONEAREST);
    r = powl(x, y);
    fesetround(mode);
    return r;
}
static long double nyancc_expl_log1pl_nearest(long double n, long double x) {
    int mode = fegetround();
    long double r;
    fesetround(FE_TONEAREST);
    r = expl(n * log1pl(x));
    fesetround(mode);
    return r;
}

/* x**n by repeated squaring.  Every partial product is exact whenever the
   final power is, so exactly representable results are produced exactly in
   every rounding direction; powl does not guarantee that.  Range errors and
   large exponents are left to powl. */
static int nyancc_pown_fast(long double x, long long n, long double *out) {
    unsigned long long k = n < 0 ? 0ULL - (unsigned long long)n : (unsigned long long)n;
    long double r = 1.0L, b = x;
    if (k > 4096) return 0;
    while (k) {
        if (k & 1) r *= b;
        k >>= 1;
        if (k) b *= b;
    }
    if (n < 0) r = 1.0L / r;
    if (!isfinite(r) || r == 0.0L || fabsl(r) < LDBL_MIN) return 0;
    *out = r;
    return 1;
}

#define NYANCC_POWER(T, S, POW, SQRT, FABS, EXACT) \
T pown##S(T x, long long n) { \
    int odd = (n % 2) != 0; \
    if (issignaling(x)) return x + x; \
    if (n == 0) return 1; \
    if (isnan(x)) return x + x; \
    if (x == 0 && n < 0) return (T)nyancc_power_pole(signbit(x) && odd); \
    if (x == -1) return odd ? -1 : 1; \
    long double r; \
    if (EXACT && nyancc_pown_fast((long double)x, n, &r)) return nyancc_power_narrow##S(r); \
    r = nyancc_powl_nearest((long double)x, (long double)n); \
    return nyancc_power_narrow##S(r); \
} \
T rootn##S(T x, long long n) { \
    int odd = (n % 2) != 0; \
    if (n == 0 || (x < 0 && !odd)) return (T)nyancc_power_domain(); \
    if (isnan(x)) return x + x; \
    if (x == 0) { \
        if (n < 0) return (T)nyancc_power_pole(signbit(x) && odd); \
        return signbit(x) && odd ? x : (T)0; \
    } \
    if (n == 1) return x; \
    if (n == -1) { \
        return POW(x, (T)-1); \
    } \
    long double r = nyancc_powl_nearest(fabsl((long double)x), (long double)1 / (long double)n); \
    if (EXACT && n > 1) { \
        /* An exact root must not be perturbed by directed rounding. */ \
        int mode = fegetround(); \
        fesetround(FE_TONEAREST); \
        T c = (T)r; \
        long double p; \
        int exact = isfinite(c) && c != 0 && nyancc_pown_fast((long double)c, n, &p) && p == fabsl((long double)x); \
        fesetround(mode); \
        if (exact) return signbit(x) && odd ? -c : c; \
    } \
    return nyancc_power_narrow##S(signbit(x) && odd ? -r : r); \
} \
T compoundn##S(T x, long long n) { \
    if (x < -1) return (T)nyancc_power_domain(); \
    if (n == 0) return 1; \
    if (isnan(x)) return x + x; \
    if (x == -1) return n < 0 ? (T)nyancc_power_pole(0) : (T)0; \
    if (x == 0) return 1; \
    if (isinf(x)) return n < 0 ? (T)0 : x; \
    if (n == 1) return (T)1 + x; \
    if (EXACT) { \
        long double base = 1.0L + (long double)x, r; \
        if (base - 1.0L == (long double)x && nyancc_pown_fast(base, n, &r)) return nyancc_power_narrow##S(r); \
    } \
    return nyancc_power_narrow##S(nyancc_expl_log1pl_nearest((long double)n, (long double)x)); \
} \
T powr##S(T x, T y) { \
    /* Unlike pow, powr propagates NaNs with zero or one. */ \
    if (isnan(x) || isnan(y)) return x + y; \
    if (x < 0 || (x == 0 && y == 0) || \
        (isinf(x) && y == 0) || (x == 1 && isinf(y))) \
        return (T)nyancc_power_domain(); \
    if (x == 0 && y < 0 && !isinf(y)) return (T)nyancc_power_pole(0); \
    if (EXACT && fegetround() != FE_TONEAREST) \
        return nyancc_power_narrow##S(nyancc_powl_nearest((long double)FABS(x), (long double)y)); \
    return POW(FABS(x), y); \
} \
T rsqrt##S(T x) { \
    if (x < 0) return (T)nyancc_power_domain(); \
    if (x == 0) return (T)nyancc_power_pole(signbit(x)); \
    return (T)1 / SQRT(x); \
}
NYANCC_POWER(double, , pow, sqrt, fabs, 1)
NYANCC_POWER(float, f, powf, sqrtf, fabsf, 1)
NYANCC_POWER(long double, l, powl, sqrtl, fabsl, 0)
