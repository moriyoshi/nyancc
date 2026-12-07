package nyancc

import "testing"

// Found by the round-9 complex fuzzer (TestFuzzComplex seed 10475,
// run on amd64). The folding of a complex product with a
// NaN component ran the Annex G.5.1 recovery on double arithmetic with
// finite wide components clamped to 2^500, so a product that overflows only in
// double was taken for an overflow: CMPLXL(1.5L, 1e500L) * CMPLXL(1e300L, NAN)
// folded to (inf, inf) although 1e500L is finite in the x87 and binary128
// formats and the product is (NaN, NaN), as gcc and nyancc at run time agree.
func TestAuditFuzzR9ComplexConstantOverflowIsPerFormat(t *testing.T) {
	skipOnILP32Host(t)
	fz5Run(t, `#include <complex.h>
#include <math.h>
static const long double _Complex p = CMPLXL(1.5L, 1e500L) * CMPLXL(1e300L, (long double)NAN);
static const long double _Complex q = CMPLXL(0.0L, 5e49L) / (CMPLXL(1.5L, 1e500L) * CMPLXL(1e300L, (long double)NAN));
static const long double _Complex r = CMPLXL(1.5L, 1e500L) * CMPLXL(1e300L, 2.0L);
int f(void) {
  int bad = 0;
  if (!(isnan(creall(p)) && isnan(cimagl(p)))) bad |= 1;
  if (!(isnan(creall(q)) && isnan(cimagl(q)))) bad |= 2;
  if (!(isfinite(cimagl(r)) && creall(r) < 0)) bad |= 4;
  volatile long double _Complex a = CMPLXL(1.5L, 1e500L), b = CMPLXL(1e300L, (long double)NAN);
  long double _Complex m = a * b;
  if (!(isnan(creall(m)) && isnan(cimagl(m)))) bad |= 8;
  return bad;
}
`, 0)
}
