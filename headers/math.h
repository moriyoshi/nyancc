/* C23 binary mathematics for Linux glibc on amd64 and arm64. */
#ifndef __NYANCC_MATH_H
#define __NYANCC_MATH_H
#define __STDC_VERSION_MATH_H__ 202311L

typedef float float_t;
typedef double double_t;
#define HUGE_VAL (__nyancc_inf())
#define HUGE_VALF (__nyancc_inff())
#define HUGE_VALL (__nyancc_infl())
#define INFINITY (__nyancc_inff())
#define NAN (__nyancc_nanf())
#define FP_NAN 0
#define FP_INFINITE 1
#define FP_ZERO 2
#define FP_SUBNORMAL 3
#define FP_NORMAL 4
#define FP_INT_UPWARD 0
#define FP_INT_DOWNWARD 1
#define FP_INT_TOWARDZERO 2
#define FP_INT_TONEARESTFROMZERO 3
#define FP_INT_TONEAREST 4
#if defined(__NYANCC_LONG_DOUBLE_BINARY128__)
/* GNU libc on AArch64 returns +-INT_MAX/LONG_MAX, not the minimum value. */
#define FP_ILOGB0 (-2147483647)
#define FP_ILOGBNAN 2147483647
#define FP_LLOGB0 (-9223372036854775807L)
#define FP_LLOGBNAN 9223372036854775807L
#else
#define FP_ILOGB0 (-2147483647 - 1)
#define FP_ILOGBNAN (-2147483647 - 1)
#define FP_LLOGB0 (-9223372036854775807L - 1L)
#define FP_LLOGBNAN (-9223372036854775807L - 1L)
#endif
#define MATH_ERRNO 1
#define MATH_ERREXCEPT 2
#define math_errhandling (MATH_ERRNO | MATH_ERREXCEPT)

#define __NYANCC_MATH_UNARY(name) \
 double name(double); float name##f(float); long double name##l(long double)
#define __NYANCC_MATH_BINARY(name) \
 double name(double, double); float name##f(float, float); long double name##l(long double, long double)
__NYANCC_MATH_UNARY(acos);
__NYANCC_MATH_UNARY(asin);
__NYANCC_MATH_UNARY(atan);
__NYANCC_MATH_UNARY(cos);
__NYANCC_MATH_UNARY(sin);
__NYANCC_MATH_UNARY(tan);
__NYANCC_MATH_UNARY(acospi);
__NYANCC_MATH_UNARY(asinpi);
__NYANCC_MATH_UNARY(atanpi);
__NYANCC_MATH_UNARY(cospi);
__NYANCC_MATH_UNARY(sinpi);
__NYANCC_MATH_UNARY(tanpi);
__NYANCC_MATH_UNARY(acosh);
__NYANCC_MATH_UNARY(asinh);
__NYANCC_MATH_UNARY(atanh);
__NYANCC_MATH_UNARY(cosh);
__NYANCC_MATH_UNARY(sinh);
__NYANCC_MATH_UNARY(tanh);
__NYANCC_MATH_UNARY(exp);
__NYANCC_MATH_UNARY(exp10);
__NYANCC_MATH_UNARY(exp10m1);
__NYANCC_MATH_UNARY(exp2);
__NYANCC_MATH_UNARY(exp2m1);
__NYANCC_MATH_UNARY(expm1);
__NYANCC_MATH_UNARY(log);
__NYANCC_MATH_UNARY(log10);
__NYANCC_MATH_UNARY(log10p1);
__NYANCC_MATH_UNARY(log1p);
__NYANCC_MATH_UNARY(logp1);
__NYANCC_MATH_UNARY(log2);
__NYANCC_MATH_UNARY(log2p1);
__NYANCC_MATH_UNARY(logb);
__NYANCC_MATH_UNARY(cbrt);
__NYANCC_MATH_UNARY(fabs);
__NYANCC_MATH_UNARY(rsqrt);
__NYANCC_MATH_UNARY(sqrt);
__NYANCC_MATH_UNARY(erf);
__NYANCC_MATH_UNARY(erfc);
__NYANCC_MATH_UNARY(lgamma);
__NYANCC_MATH_UNARY(tgamma);
__NYANCC_MATH_UNARY(ceil);
__NYANCC_MATH_UNARY(floor);
__NYANCC_MATH_UNARY(nearbyint);
__NYANCC_MATH_UNARY(rint);
__NYANCC_MATH_UNARY(round);
__NYANCC_MATH_UNARY(roundeven);
__NYANCC_MATH_UNARY(trunc);
__NYANCC_MATH_UNARY(nextup);
__NYANCC_MATH_UNARY(nextdown);
__NYANCC_MATH_BINARY(atan2);
__NYANCC_MATH_BINARY(atan2pi);
__NYANCC_MATH_BINARY(hypot);
__NYANCC_MATH_BINARY(pow);
__NYANCC_MATH_BINARY(powr);
__NYANCC_MATH_BINARY(fmod);
__NYANCC_MATH_BINARY(remainder);
__NYANCC_MATH_BINARY(copysign);
__NYANCC_MATH_BINARY(nextafter);
__NYANCC_MATH_BINARY(fdim);
__NYANCC_MATH_BINARY(fmax);
__NYANCC_MATH_BINARY(fmin);
__NYANCC_MATH_BINARY(fmaximum);
__NYANCC_MATH_BINARY(fminimum);
__NYANCC_MATH_BINARY(fmaximum_mag);
__NYANCC_MATH_BINARY(fminimum_mag);
__NYANCC_MATH_BINARY(fmaximum_num);
__NYANCC_MATH_BINARY(fminimum_num);
__NYANCC_MATH_BINARY(fmaximum_mag_num);
__NYANCC_MATH_BINARY(fminimum_mag_num);
#undef __NYANCC_MATH_UNARY
#undef __NYANCC_MATH_BINARY
#define __NYANCC_MATH_OTHER(name, result, argsd, argsf, argsl) \
 result name argsd; result name##f argsf; result name##l argsl
__NYANCC_MATH_OTHER(ilogb, int, (double), (float), (long double));
__NYANCC_MATH_OTHER(llogb, long, (double), (float), (long double));
__NYANCC_MATH_OTHER(lrint, long, (double), (float), (long double));
__NYANCC_MATH_OTHER(llrint, long long, (double), (float), (long double));
__NYANCC_MATH_OTHER(lround, long, (double), (float), (long double));
__NYANCC_MATH_OTHER(llround, long long, (double), (float), (long double));
__NYANCC_MATH_OTHER(canonicalize, int, (double *, const double *), (float *, const float *), (long double *, const long double *));
__NYANCC_MATH_OTHER(totalorder, int, (const double *, const double *), (const float *, const float *), (const long double *, const long double *));
__NYANCC_MATH_OTHER(totalordermag, int, (const double *, const double *), (const float *, const float *), (const long double *, const long double *));
double getpayload(const double *); float getpayloadf(const float *); long double getpayloadl(const long double *);
__NYANCC_MATH_OTHER(setpayload, int, (double *, double), (float *, float), (long double *, long double));
__NYANCC_MATH_OTHER(setpayloadsig, int, (double *, double), (float *, float), (long double *, long double));
#undef __NYANCC_MATH_OTHER
#define __NYANCC_MATH_TYPED(name, suffix, type) \
 type name##suffix(type, int, unsigned int)
#define __NYANCC_MATH_CONVERSIONS(name) \
 __NYANCC_MATH_TYPED(name, , double); __NYANCC_MATH_TYPED(name, f, float); __NYANCC_MATH_TYPED(name, l, long double)
__NYANCC_MATH_CONVERSIONS(fromfp);
__NYANCC_MATH_CONVERSIONS(ufromfp);
__NYANCC_MATH_CONVERSIONS(fromfpx);
__NYANCC_MATH_CONVERSIONS(ufromfpx);
#undef __NYANCC_MATH_CONVERSIONS
#undef __NYANCC_MATH_TYPED
#define __NYANCC_MATH_TERNARY(name) \
 double name(double, double, double); float name##f(float, float, float); long double name##l(long double, long double, long double)
__NYANCC_MATH_TERNARY(fma);
#undef __NYANCC_MATH_TERNARY
#define __NYANCC_MATH_VARIANTS(name, arg) \
 double name(double, arg); float name##f(float, arg); long double name##l(long double, arg)
__NYANCC_MATH_VARIANTS(frexp, int *);
__NYANCC_MATH_VARIANTS(ldexp, int);
__NYANCC_MATH_VARIANTS(scalbn, int);
__NYANCC_MATH_VARIANTS(scalbln, long);
__NYANCC_MATH_VARIANTS(compoundn, long long);
__NYANCC_MATH_VARIANTS(pown, long long);
__NYANCC_MATH_VARIANTS(rootn, long long);
__NYANCC_MATH_VARIANTS(nexttoward, long double);
#undef __NYANCC_MATH_VARIANTS
double modf(double, double *); float modff(float, float *); long double modfl(long double, long double *);
double remquo(double, double, int *); float remquof(float, float, int *); long double remquol(long double, long double, int *);
double nan(const char *); float nanf(const char *); long double nanl(const char *);
#define __NYANCC_NARROW_BINARY(name) \
 float f##name(double, double); float f##name##l(long double, long double); double d##name##l(long double, long double)
__NYANCC_NARROW_BINARY(add);
__NYANCC_NARROW_BINARY(sub);
__NYANCC_NARROW_BINARY(mul);
__NYANCC_NARROW_BINARY(div);
#undef __NYANCC_NARROW_BINARY
float ffma(double, double, double); float ffmal(long double, long double, long double); double dfmal(long double, long double, long double);
float fsqrt(double); float fsqrtl(long double); double dsqrtl(long double);

/* These functions are exported by glibc with the classification values above. */
#define __NYANCC_MATH_HELPERS(name) \
 int name(double); int name##f(float); int name##l(long double)
__NYANCC_MATH_HELPERS(__fpclassify);
__NYANCC_MATH_HELPERS(__signbit);
__NYANCC_MATH_HELPERS(__issignaling);
#undef __NYANCC_MATH_HELPERS
int __iseqsig(double, double); int __iseqsigf(float, float); int __iseqsigl(long double, long double);
#define __NYANCC_MATH_SELECT(x, name) _Generic((x), float: name##f, long double: name##l, default: name)
#define fpclassify(x) (__NYANCC_MATH_SELECT((x), __fpclassify)(x))
#define signbit(x) (__NYANCC_MATH_SELECT((x), __signbit)(x))
#define issignaling(x) (__NYANCC_MATH_SELECT((x), __issignaling)(x))
#define isfinite(x) (fpclassify(x) > FP_INFINITE)
#define isinf(x) (fpclassify(x) == FP_INFINITE)
#define isnan(x) (fpclassify(x) == FP_NAN)
#define isnormal(x) (fpclassify(x) == FP_NORMAL)
#define issubnormal(x) (fpclassify(x) == FP_SUBNORMAL)
#define iszero(x) (fpclassify(x) == FP_ZERO)
#if defined(__NYANCC_LONG_DOUBLE_X87__)
static inline int __nyancc_iscanonicall(long double __nyancc_x) {
 union { long double __nyancc_f; unsigned long long __nyancc_words[2]; } __nyancc_u;
 __nyancc_u.__nyancc_f = __nyancc_x;
 return ((__nyancc_u.__nyancc_words[1] & 0x7fffULL) == 0) == ((__nyancc_u.__nyancc_words[0] >> 63) == 0);
}
static inline int __nyancc_iscanonicalf(float __nyancc_x) { (void)__nyancc_x; return 1; }
static inline int __nyancc_iscanonical(double __nyancc_x) { (void)__nyancc_x; return 1; }
#define iscanonical(x) _Generic((x), float: __nyancc_iscanonicalf, long double: __nyancc_iscanonicall, default: __nyancc_iscanonical)(x)
#else
#define iscanonical(x) ((void)(x), 1)
#endif
#define iseqsig(x, y) (__NYANCC_MATH_SELECT((x) + (y), __iseqsig)((x), (y)))
static inline int __nyancc_isgreaterf(float __nyancc_x, float __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x > __nyancc_y; }
static inline int __nyancc_isgreaterequalf(float __nyancc_x, float __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x >= __nyancc_y; }
static inline int __nyancc_islessf(float __nyancc_x, float __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x < __nyancc_y; }
static inline int __nyancc_islessequalf(float __nyancc_x, float __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x <= __nyancc_y; }
static inline int __nyancc_islessgreaterf(float __nyancc_x, float __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x != __nyancc_y; }
static inline int __nyancc_isunorderedf(float __nyancc_x, float __nyancc_y) { return isnan(__nyancc_x) || isnan(__nyancc_y); }
static inline int __nyancc_isgreater(double __nyancc_x, double __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x > __nyancc_y; }
static inline int __nyancc_isgreaterequal(double __nyancc_x, double __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x >= __nyancc_y; }
static inline int __nyancc_isless(double __nyancc_x, double __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x < __nyancc_y; }
static inline int __nyancc_islessequal(double __nyancc_x, double __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x <= __nyancc_y; }
static inline int __nyancc_islessgreater(double __nyancc_x, double __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x != __nyancc_y; }
static inline int __nyancc_isunordered(double __nyancc_x, double __nyancc_y) { return isnan(__nyancc_x) || isnan(__nyancc_y); }
static inline int __nyancc_isgreaterl(long double __nyancc_x, long double __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x > __nyancc_y; }
static inline int __nyancc_isgreaterequall(long double __nyancc_x, long double __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x >= __nyancc_y; }
static inline int __nyancc_islessl(long double __nyancc_x, long double __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x < __nyancc_y; }
static inline int __nyancc_islessequall(long double __nyancc_x, long double __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x <= __nyancc_y; }
static inline int __nyancc_islessgreaterl(long double __nyancc_x, long double __nyancc_y) { return !isnan(__nyancc_x) && !isnan(__nyancc_y) && __nyancc_x != __nyancc_y; }
static inline int __nyancc_isunorderedl(long double __nyancc_x, long double __nyancc_y) { return isnan(__nyancc_x) || isnan(__nyancc_y); }
#define isgreater(x, y) (__NYANCC_MATH_SELECT((x) + (y), __nyancc_isgreater)((x), (y)))
#define isgreaterequal(x, y) (__NYANCC_MATH_SELECT((x) + (y), __nyancc_isgreaterequal)((x), (y)))
#define isless(x, y) (__NYANCC_MATH_SELECT((x) + (y), __nyancc_isless)((x), (y)))
#define islessequal(x, y) (__NYANCC_MATH_SELECT((x) + (y), __nyancc_islessequal)((x), (y)))
#define islessgreater(x, y) (__NYANCC_MATH_SELECT((x) + (y), __nyancc_islessgreater)((x), (y)))
#define isunordered(x, y) (__NYANCC_MATH_SELECT((x) + (y), __nyancc_isunordered)((x), (y)))
#endif
