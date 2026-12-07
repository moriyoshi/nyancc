/* C23 floating-return integer rounding functions.  The similarly named glibc
   functions return intmax_t, so they cannot be used for these interfaces. */
#include <math.h>
#include <fenv.h>
#include <float.h>
#include <errno.h>

static long double nyancc_fromfp(long double x, int rnd, unsigned int width,
                              int is_unsigned, int exact) {
    fenv_t saved;
    long double y, limit;
    int invalid = 0;
    int inexact = 0;

    feholdexcept(&saved);
    if (width == 0 || !isfinite(x)) {
        invalid = 1;
        y = NAN;
    } else {
        if (rnd == FP_INT_UPWARD)
            y = ceill(x);
        else if (rnd == FP_INT_DOWNWARD)
            y = floorl(x);
        else if (rnd == FP_INT_TOWARDZERO)
            y = truncl(x);
        else if (rnd == FP_INT_TONEARESTFROMZERO)
            y = roundl(x);
        else
            y = roundevenl(x);

        if (is_unsigned && y < 0.0L) {
            invalid = 1;
        } else if (is_unsigned && width < LDBL_MAX_EXP) {
            limit = ldexpl(1.0L, (int)width);
            invalid = y >= limit;
        } else if (!is_unsigned && width <= LDBL_MAX_EXP) {
            limit = ldexpl(1.0L, (int)(width - 1));
            invalid = y < -limit || y >= limit;
        }
        if (invalid)
            y = NAN;
        else if (exact && y != x)
            inexact = 1;
    }
    fesetenv(&saved);
    if (invalid) {
        errno = EDOM;
        feraiseexcept(FE_INVALID);
    } else if (inexact) {
        feraiseexcept(FE_INEXACT);
    }
    return y;
}

#define NYANCC_FROMFP(T, suffix) \
 T fromfp##suffix(T x, int r, unsigned int w) { return (T)nyancc_fromfp(x, r, w, 0, 0); } \
 T ufromfp##suffix(T x, int r, unsigned int w) { return (T)nyancc_fromfp(x, r, w, 1, 0); } \
 T fromfpx##suffix(T x, int r, unsigned int w) { return (T)nyancc_fromfp(x, r, w, 0, 1); } \
 T ufromfpx##suffix(T x, int r, unsigned int w) { return (T)nyancc_fromfp(x, r, w, 1, 1); }

NYANCC_FROMFP(float, f)
NYANCC_FROMFP(double, )
NYANCC_FROMFP(long double, l)
