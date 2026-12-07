/* Hosted 386 differential: libm through glibc's i386 libm (results in st(0)). */
#include <stdio.h>
#include <math.h>
#include <float.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#define M_E 2.7182818284590452354
#define M_SQRT2 1.41421356237309504880
#endif

static volatile double x = 2.0, y = 0.5, big = 1e10, neg = -3.75;
static volatile float fx = 2.0f, fy = 0.75f;

int main(void) {
	printf("sqrt %.17g %.17g\n", sqrt(x), sqrt(big));
	printf("pow %.17g %.17g %.17g\n", pow(x, y), pow(x, 10), pow(neg, 3));
	printf("trig %.17g %.17g %.17g %.17g\n", sin(x), cos(x), tan(y), atan2(x, y));
	printf("inv %.17g %.17g %.17g\n", asin(y), acos(y), atan(x));
	printf("hyp %.17g %.17g %.17g %.17g\n", sinh(y), cosh(y), tanh(y), hypot(x, neg));
	printf("exp %.17g %.17g %.17g %.17g\n", exp(x), log(x), log10(big), exp2(y));
	printf("round %g %g %g %g %g %g\n", floor(neg), ceil(neg), round(neg), trunc(neg), fabs(neg), fmod(big, 7.0));
	printf("lround %ld %lld %ld\n", lround(neg), llround(neg * 1e9), lrint(x));
	printf("modf");
	{ double ip; double fp = modf(neg, &ip); printf(" %g %g\n", fp, ip); }
	{ int e; double m = frexp(big, &e); printf("frexp %.17g %d ldexp %g\n", m, e, ldexp(m, e)); }
	printf("cbrt %.17g fmax %g fmin %g copysign %g\n", cbrt(big), fmax(x, y), fmin(x, y), copysign(x, neg));
	printf("float %.9g %.9g %.9g %.9g\n", (double)sqrtf(fx), (double)powf(fx, fy), (double)sinf(fx), (double)floorf(fx * fy));
	printf("classify %d %d %d %d\n", isnan(x / (x - 2.0) * 0), isinf(1.0 / (x - 2.0)), isfinite(x), signbit(neg) != 0);
	printf("nan %d %d\n", isnan(nan("")), fpclassify(0.0));
	printf("consts %.17g %.17g %.17g\n", M_PI, M_E, M_SQRT2);
	printf("float.h %d %d %g %g %d\n", FLT_EVAL_METHOD, DBL_DIG, DBL_EPSILON, DBL_MAX, FLT_MANT_DIG);
	printf("ldbl %d %d %d\n", LDBL_DIG, LDBL_MANT_DIG, (int)sizeof(long double));
	printf("erf %.17g gamma %.17g\n", erf(y), tgamma(x + 1.5));
	double acc = 0;
	for (int i = 1; i <= 1000; i++) acc += sin(i * 0.001) / i;
	printf("series %.17g\n", acc);
	return 0;
}
