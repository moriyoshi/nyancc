package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func fz5Run(t *testing.T, source string, want int32) {
	t.Helper()
	requireJITHost(t)
	prog, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer prog.Close()
	assertProgramResult(t, prog, "f", want)
}

// Found by the round-5 complex fuzzer. A complex product or quotient with an
// infinite or NaN component, or a zero divisor, in a static initializer was
// rejected ("non-finite floating constant", "division by zero in complex
// constant expression"); Annex G.5.1 defines the results (gcc folds them the
// same way libgcc computes them at run time).
func TestAuditFuzzR5ComplexConstantNonfinite(t *testing.T) {
	skipOnILP32Host(t)
	fz5Run(t, `#include <complex.h>
#include <math.h>
static const double _Complex a = CMPLX(1.0, 2.0) * CMPLX(3.0, (double)-INFINITY);
static const double _Complex b = CMPLX(0.1, INFINITY) * CMPLXF(-0.0f, 7.0f);
static const double _Complex c = CMPLX(2, 3) / CMPLX(0, 0);
static const double _Complex d = 2.5 / CMPLX(0, -0.0);
static const float _Complex e = CMPLXF(1, 2) / CMPLXF(INFINITY, 0);
static const double _Complex g = CMPLX(INFINITY, 1) / CMPLX(2, 3);
static const double _Complex n = CMPLX(INFINITY, NAN) * CMPLX(1, 2);
int f(void) {
  int bad = 0;
  if (!(creal(a) > 0 && isinf(creal(a)) && cimag(a) < 0 && isinf(cimag(a)))) bad |= 1;
  if (!(creal(b) < 0 && isinf(creal(b)) && isnan(cimag(b)))) bad |= 2;
  if (!(creal(c) > 0 && isinf(creal(c)) && isinf(cimag(c)))) bad |= 4;
  if (!(isinf(creal(d)) && isnan(cimag(d)))) bad |= 8;
  if (!(crealf(e) == 0 && cimagf(e) == 0)) bad |= 16;
  if (!(isinf(creal(g)) && isinf(cimag(g)))) bad |= 32;
  if (!(isinf(creal(n)) && isinf(cimag(n)))) bad |= 64;
  return bad;
}
`, 0)
}

// A real operand that contains a complex subexpression, as in
// 3.0 + (float)CMPLX(0.5, 0), was folded as if it were complex: the sum
// silently gave 0, the product panicked and the quotient was rejected.
func TestAuditFuzzR5RealOperationsOverComplexConstants(t *testing.T) {
	fz5Run(t, `#include <complex.h>
static const double k1 = 3.0 + (float)CMPLX(0.5, -0.0);
static const double k2 = 1.0 / (float)CMPLX(0.5, -0.0);
static const double k3 = 3.0 * (float)CMPLX(0.5, 0);
static const float k4 = -(float)CMPLXL(1.0L, 3.0L);
static const int k5 = ~(int)CMPLX(5.0, 2);
static const int k6 = (int)CMPLX(5.0, 2) < 6.5;
static const double k7 = (!I) ? 1.0 : 2.0;
static const long double k8 = 1.5L - (long double)CMPLXL(5.0, 2);
int f(void) {
  int bad = 0;
  if (k1 != 3.5) bad |= 1;
  if (k2 != 2.0) bad |= 2;
  if (k3 != 1.5) bad |= 4;
  if (k4 != -1.0f) bad |= 8;
  if (k5 != -6) bad |= 16;
  if (k6 != 1) bad |= 32;
  if (k7 != 2.0) bad |= 64;
  if (k8 != -3.5L) bad |= 128;
  return bad;
}
`, 0)
}
