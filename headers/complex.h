#ifndef __NYANCC_COMPLEX_H
#define __NYANCC_COMPLEX_H
#define __STDC_VERSION_COMPLEX_H__ 202311L
#define complex _Complex
#define _Complex_I (__nyancc_cmplxf(0.0F, 1.0F))
#define I _Complex_I
#define CMPLX(x, y) __nyancc_cmplx((x), (y))
#define CMPLXF(x, y) __nyancc_cmplxf((x), (y))
#define CMPLXL(x, y) __nyancc_cmplxl((x), (y))

double cabs(double complex);
float cabsf(float complex);
long double cabsl(long double complex);
double carg(double complex);
float cargf(float complex);
long double cargl(long double complex);
double creal(double complex);
float crealf(float complex);
long double creall(long double complex);
double cimag(double complex);
float cimagf(float complex);
long double cimagl(long double complex);
#define __NYANCC_COMPLEX_UNARY(name) \
 double complex name(double complex); \
 float complex name##f(float complex); \
 long double complex name##l(long double complex)
__NYANCC_COMPLEX_UNARY(cacos);
__NYANCC_COMPLEX_UNARY(casin);
__NYANCC_COMPLEX_UNARY(catan);
__NYANCC_COMPLEX_UNARY(ccos);
__NYANCC_COMPLEX_UNARY(csin);
__NYANCC_COMPLEX_UNARY(ctan);
__NYANCC_COMPLEX_UNARY(cacosh);
__NYANCC_COMPLEX_UNARY(casinh);
__NYANCC_COMPLEX_UNARY(catanh);
__NYANCC_COMPLEX_UNARY(ccosh);
__NYANCC_COMPLEX_UNARY(csinh);
__NYANCC_COMPLEX_UNARY(ctanh);
__NYANCC_COMPLEX_UNARY(cexp);
__NYANCC_COMPLEX_UNARY(clog);
__NYANCC_COMPLEX_UNARY(csqrt);
__NYANCC_COMPLEX_UNARY(conj);
__NYANCC_COMPLEX_UNARY(cproj);
#undef __NYANCC_COMPLEX_UNARY
double complex cpow(double complex, double complex);
float complex cpowf(float complex, float complex);
long double complex cpowl(long double complex, long double complex);
#endif
