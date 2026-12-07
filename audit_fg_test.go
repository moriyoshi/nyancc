package nyancc

import "testing"

// Annex F.1p3: an implementation defining __STDC_IEC_60559_BFP__ to 202311L
// shall also define __STDC_IEC_559__ to 1 and conform to F.3-F.10. Annex G
// (G.2) requires imaginary types, which are not provided, so neither
// complex macro may be defined.
func TestAuditFGConformanceMacros(t *testing.T) {
	audit7Run(t, false, `
#if __STDC_IEC_60559_BFP__ != 202311L
#error BFP
#endif
#if __STDC_IEC_559__ != 1
#error 559
#endif
#if defined(__STDC_IEC_60559_COMPLEX__) || defined(__STDC_IEC_559_COMPLEX__)
#error complex claimed without imaginary types
#endif
#if defined(__STDC_IEC_60559_DFP__) || defined(__STDC_IEC_60559_TYPES__)
#error unsupported claim
#endif
#ifdef __STDC_IEC_60559_BFP__
int f(void) { return __STDC_IEC_60559_BFP__ == 202311L && __STDC_IEC_559__ == 1; }
#endif
`, 1)
}

// F.2.2p1: all real numbers lie within the range of representable values, so
// a constant that overflows converts to an infinity (F.8.6 example:
// "static float v = 1.1e75" raises no exception). F.8.3p2 recommends a
// diagnostic only.
func TestAuditFGOverflowingConstantsAreInfinity(t *testing.T) {
	audit7Run(t, false, `#include <math.h>
float a = 3.4028236e38f; double b = 1e999; long double c = 1e5000L;
static float v = 1.1e75; float neg = -1e39f; constexpr double k = 1e400;
static float m = 3.4e38f * 10;
int f(void) {
  float x = 1e39f; double y = 1e400;
  return isinf(a) && a > 0 && isinf(b) && isinf(c) && isinf(v) && isinf(neg) && neg < 0 &&
         isinf(k) && isinf(m) && isinf(x) && isinf(y);
}
`, 1)
}

// F.8.5/F.8.6: static and constexpr initializers are evaluated at translation
// time and raise no execution-time exception; automatic ones are evaluated at
// execution time (FENV_ACCESS on).
func TestAuditFGInitializerExceptions(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <fenv.h>
#pragma STDC FENV_ACCESS ON
int f(void) {
  int r = 0;
  feclearexcept(FE_ALL_EXCEPT);
  constexpr double v = 0.0/0.0; static float x = 0.0/0.0; static float s = 1.1e75;
  if (fetestexcept(FE_ALL_EXCEPT)) r |= 1;
  float y = 0.0/0.0;
  if (!(fetestexcept(FE_INVALID))) r |= 2;
  feclearexcept(FE_ALL_EXCEPT);
  float w = 1.1e75;
  if (!(fetestexcept(FE_OVERFLOW))) r |= 4;
  feclearexcept(FE_ALL_EXCEPT);
  double d = 1.0/3.0;
  if (!(fetestexcept(FE_INEXACT))) r |= 8;
  (void)v; (void)x; (void)s; (void)y; (void)w; (void)d;
  return r;
}
`, 0)
}

// F.10.12-F.10.13: totalorder, totalordermag, getpayload, setpayload and
// setpayloadsig.
func TestAuditFGTotalOrderAndPayload(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <math.h>
int f(void) {
  double a = -0.0, b = 0.0, n = NAN, r; float fa = 1, fn = NAN; long double la = 1, lb = 2, lr;
  int s = 0;
  if (totalorder(&a, &b) != 1 || totalorder(&b, &a) != 0) s |= 1;
  if (totalordermag(&a, &b) != 1 || totalorder(&n, &b) != 0 || totalorder(&b, &n) != 1) s |= 2;
  if (totalorderf(&fa, &fn) != 1 || totalorderl(&la, &lb) != 1) s |= 4;
  if (setpayload(&r, 5) != 0 || getpayload(&r) != 5 || !isnan(r) || issignaling(r)) s |= 8;
  if (setpayloadsig(&r, 7) != 0 || getpayload(&r) != 7 || !issignaling(r)) s |= 16;
  if (setpayload(&r, -1) == 0 || r != 0) s |= 32;
  if (setpayloadsigl(&lr, 9) != 0 || getpayloadl(&lr) != 9 || !issignaling(lr)) s |= 64;
  double one = 1;
  if (getpayload(&one) != -1) s |= 128;
  return s;
}
`, 0)
}

// F.3, F.8: arithmetic honors the dynamic rounding direction and raises the
// ISO/IEC 60559 exceptions; conversions to and from integers round per mode.
func TestAuditFGRoundingModesAndExceptions(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <fenv.h>
#include <math.h>
#pragma STDC FENV_ACCESS ON
volatile double one = 1.0, three = 3.0, zero = 0.0;
volatile long long big = 9007199254740993LL;
int f(void) {
  int r = 0;
  fesetround(FE_UPWARD);
  if (one / three != 0x1.5555555555556p-2) r |= 1;
  if ((double)big != 9007199254740994.0) r |= 2;
  fesetround(FE_DOWNWARD);
  if (one / three != 0x1.5555555555555p-2 || -one / three != -0x1.5555555555556p-2) r |= 4;
  if ((double)big != 9007199254740992.0) r |= 8;
  fesetround(FE_TOWARDZERO);
  if (-one / three != -0x1.5555555555555p-2) r |= 16;
  fesetround(FE_TONEAREST);
  feclearexcept(FE_ALL_EXCEPT);
  double q = one / zero;
  if (fetestexcept(FE_ALL_EXCEPT) != FE_DIVBYZERO || !isinf(q)) r |= 32;
  feclearexcept(FE_ALL_EXCEPT);
  q = zero / zero;
  if (fetestexcept(FE_ALL_EXCEPT) != FE_INVALID || !isnan(q)) r |= 64;
  feclearexcept(FE_ALL_EXCEPT);
  volatile double nan = NAN;
  int i = (int)nan;
  (void)i;
  if (fetestexcept(FE_ALL_EXCEPT) != FE_INVALID) r |= 128;
  feclearexcept(FE_ALL_EXCEPT);
  volatile double lim = 1.7976931348623157e308;
  q = lim * 2;
  if ((fetestexcept(FE_ALL_EXCEPT) & (FE_OVERFLOW | FE_INEXACT)) != (FE_OVERFLOW | FE_INEXACT)) r |= 256;
  feclearexcept(FE_ALL_EXCEPT);
  if (nan < 1.0 || !(fetestexcept(FE_INVALID))) r |= 512;
  feclearexcept(FE_ALL_EXCEPT);
  if (nan == nan || fetestexcept(FE_INVALID)) r |= 1024;
  (void)q;
  return r;
}
`, 0)
}

// 7.6.2, F.8.3: a constant rounding direction set by FENV_ROUND applies to
// floating constants and to operations, whatever the dynamic mode.
func TestAuditFGConstantRoundingDirection(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <fenv.h>
volatile double one = 1.0, three = 3.0;
#pragma STDC FENV_ROUND FE_UPWARD
double up_lit = 0.1; static double up_static = 1.0 / 3;
double up_div(void) { return one / three; }
#pragma STDC FENV_ROUND FE_DOWNWARD
double dn_lit = 0.1; float dn_flit = 0.1;
double dn_div(void) { return one / three; }
#pragma STDC FENV_ROUND FE_DYNAMIC
double dyn_div(void) { return one / three; }
int f(void) {
  int r = 0;
  fesetround(FE_TOWARDZERO);
  if (up_lit != 0x1.999999999999ap-4) r |= 1;
  if (up_static != 0x1.5555555555556p-2 || up_div() != 0x1.5555555555556p-2) r |= 2;
  if (dn_lit != 0x1.9999999999999p-4 || dn_div() != 0x1.5555555555555p-2) r |= 4;
  if (dn_flit != 0x1.999998p-4f) r |= 8;
  fesetround(FE_UPWARD);
  if (dyn_div() != 0x1.5555555555556p-2 || dn_div() != 0x1.5555555555555p-2) r |= 16;
  fesetround(FE_TONEAREST);
  return r;
}
`, 0)
}

// G.5.2, G.6: infinity properties of complex multiplication and division, and
// CMPLX preserving the sign of zero and NaN parts.
func TestAuditFGComplexInfinityProperties(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <complex.h>
#include <math.h>
volatile double inf = INFINITY, nn = NAN, one = 1, zero = 0, big = 1e308, tiny = 1e-320;
int f(void) {
  int r = 0;
  double _Complex a;
  a = CMPLX(inf, nn) * CMPLX(one, zero);
  if (!isinf(creal(a)) && !isinf(cimag(a))) r |= 1;
  a = CMPLX(inf, inf) * CMPLX(inf, inf);
  if (!isinf(creal(a)) && !isinf(cimag(a))) r |= 2;
  a = CMPLX(big, big) * CMPLX(big, big);
  if (!isinf(creal(a)) && !isinf(cimag(a))) r |= 4;
  a = CMPLX(one, one) / CMPLX(zero, zero);
  if (!isinf(creal(a)) && !isinf(cimag(a))) r |= 8;
  a = CMPLX(one, one) / CMPLX(inf, inf);
  if (creal(a) != 0 || cimag(a) != 0) r |= 16;
  a = CMPLX(inf, one) / CMPLX(one, one);
  if (!isinf(creal(a)) && !isinf(cimag(a))) r |= 32;
  a = CMPLX(big, big) / CMPLX(big, big);
  if (creal(a) != 1 || cimag(a) != 0) r |= 64;
  a = CMPLX(-0.0, nn);
  if (!signbit(creal(a)) || !isnan(cimag(a))) r |= 128;
  a = conj(CMPLX(zero, zero));
  if (!signbit(cimag(a))) r |= 256;
  return r;
}
`, 0)
}
