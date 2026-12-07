/* C23 exponential and logarithm variants absent from older libm versions. */
#include <math.h>
#include <float.h>
#include <errno.h>
#include <fenv.h>

static const long double nyancc_ln2 = 0.693147180559945309417232121458176568L;
static const long double nyancc_ln10 = 2.30258509299404568401799145468436421L;

static long double nyancc_expm1base(long double x, long double scale) {
    if (x == 0.0L || isnan(x)) return x;
    if (isinf(x)) return signbit(x) ? -1.0L : x;
    /* Avoid overflowing the multiplication for very large inputs. */
    if (x > (long double)LDBL_MAX_EXP)
        return expm1l(x);
    /* The rounding error of x * scale grows with |x| in the exponent.  Away
       from zero the subtraction no longer cancels, so use the exponential
       itself. */
    if (fabsl(x) >= 1.0L)
        return (scale == nyancc_ln2 ? exp2l(x) : exp10l(x)) - 1.0L;
    return expm1l(x * scale);
}

static long double nyancc_logp1base(long double x, long double scale) {
    /* When 1 + x is exact, the base-2 and base-10 logarithms of it are exact
       at powers of the base, in every rounding direction. */
    if (isfinite(x) && x > -1.0L && x != 0.0L) {
        long double one_plus = 1.0L + x;
        if (one_plus - 1.0L == x && one_plus != 1.0L)
            return scale == nyancc_ln2 ? log2l(one_plus) : log10l(one_plus);
    }
    long double y = log1pl(x);
    if (!isfinite(y) || y == 0.0L) return y;
    return y / scale;
}

/* Conversion can itself overflow or underflow when the intermediate is wider
   than the result.  Arithmetic conversion raises the corresponding exception;
   set errno as libm does for range errors. */
#define NYANCC_NARROW(T, suffix, maxval, minval, precision, next) \
static T nyancc_narrow##suffix(long double y, long double x) { \
    T result = (T)y; \
    if (isfinite(x) && isfinite(y) && \
        (fabsl(y) > (long double)(maxval) || \
         (y != 0.0L && fabsl(y) < (long double)(minval) && (long double)result != y))) \
        errno = ERANGE; \
    return result; \
} \
static T nyancc_calc##suffix(T x, long double scale, int is_log) { \
    fenv_t env; \
    T result; \
    int raised; \
    if (!is_log && isfinite(x) && x < -(long double)((precision) + 1)) { \
        int mode = fegetround(); \
        /* The exact result is just above -1 and far closer to it than to \
           the next representable value for every supported result type. */ \
        result = (mode == FE_UPWARD || mode == FE_TOWARDZERO) \
            ? next((T)-1, (T)0) : (T)-1; \
        feraiseexcept(FE_INEXACT); \
        return result; \
    } \
    feholdexcept(&env); \
    { \
        /* Evaluate the wide intermediate to nearest, so exactly representable \
           results come out exact, and apply the caller's direction only when \
           converting to the result type. */ \
        int caller_mode = fegetround(); \
        long double wide; \
        fesetround(FE_TONEAREST); \
        wide = is_log ? nyancc_logp1base(x, scale) : nyancc_expm1base(x, scale); \
        fesetround(caller_mode); \
        result = nyancc_narrow##suffix(wide, x); \
    } \
    raised = fetestexcept(FE_OVERFLOW | FE_UNDERFLOW); \
    feupdateenv(&env); \
    if (isfinite(x) && x != 0.0L && raised) errno = ERANGE; \
    return result; \
} \
T exp10m1##suffix(T x) { \
    /* 10**n - 1 is an integer below 2**64 for these arguments; converting it \
       directly honors the rounding direction exactly. */ \
    if (x >= 1 && x <= 19 && truncl(x) == x) { \
        unsigned long long v = 1; \
        for (int i = 0; i < (int)x; i++) v *= 10; \
        return (T)(v - 1); \
    } \
    return nyancc_calc##suffix(x, nyancc_ln10, 0); \
} \
T exp2m1##suffix(T x) { \
    /* For these integral arguments the exact result fits in T.  Computing it \
       through ln(2) would introduce a rounding error, especially in directed \
       rounding modes.  Keep zero on the normal path to preserve its sign. */ \
    if (x != 0 && isfinite(x) && x >= -(precision) && x <= (precision) && truncl(x) == x) \
        return (T)(ldexpl(1.0L, (int)x) - 1.0L); \
    return nyancc_calc##suffix(x, nyancc_ln2, 0); \
} \
T log10p1##suffix(T x) { return nyancc_calc##suffix(x, nyancc_ln10, 1); } \
T log2p1##suffix(T x) { return nyancc_calc##suffix(x, nyancc_ln2, 1); }

NYANCC_NARROW(float, f, FLT_MAX, FLT_MIN, FLT_MANT_DIG, nextafterf)
NYANCC_NARROW(double, , DBL_MAX, DBL_MIN, DBL_MANT_DIG, nextafter)
NYANCC_NARROW(long double, l, LDBL_MAX, LDBL_MIN, LDBL_MANT_DIG, nextafterl)

float logp1f(float x) { return log1pf(x); }
double logp1(double x) { return log1p(x); }
long double logp1l(long double x) { return log1pl(x); }
