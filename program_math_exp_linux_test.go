//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestC23ExpLogRuntime(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <math.h>
#include <fenv.h>
#include <errno.h>
#include <float.h>
#define CHECK_TYPE(S, T, EPS, SMALL) do { \
  T z = -(T)0; \
  if (!signbit(exp10m1##S(z)) || !signbit(exp2m1##S(z)) || \
      !signbit(log10p1##S(z)) || !signbit(log2p1##S(z)) || !signbit(logp1##S(z))) return 1; \
  if (fabsl(exp10m1##S((T)0.5) - 2.1622776601683793319989L) > EPS || \
      fabsl(exp2m1##S((T)0.5) - 0.4142135623730950488017L) > EPS || \
      fabsl(log10p1##S((T)0.5) - 0.1760912590556812420813L) > EPS || \
      fabsl(log2p1##S((T)0.5) - 0.5849625007211561814537L) > EPS) return 2; \
  if (fabsl(exp10m1##S(SMALL) / (SMALL) - 2.302585092994045684L) > EPS * 10 || \
      fabsl(exp2m1##S(SMALL) / (SMALL) - 0.693147180559945309L) > EPS * 10 || \
      fabsl(log10p1##S(SMALL) / (SMALL) - 0.434294481903251828L) > EPS * 10 || \
      fabsl(log2p1##S(SMALL) / (SMALL) - 1.442695040888963407L) > EPS * 10 || \
      logp1##S(SMALL) == 0) return 3; \
  if (exp10m1##S(-INFINITY) != -1 || exp2m1##S(-INFINITY) != -1 || \
      !isinf(exp10m1##S(INFINITY)) || !isinf(log2p1##S(INFINITY)) || \
      !isnan(exp2m1##S(NAN)) || !isnan(log10p1##S(NAN))) return 4; \
  errno = 0; feclearexcept(FE_ALL_EXCEPT); \
  if (!isnan(log10p1##S((T)-2)) || errno != EDOM || !fetestexcept(FE_INVALID)) return 5; \
  errno = 0; feclearexcept(FE_ALL_EXCEPT); \
  if (!isinf(log2p1##S((T)-1)) || errno != ERANGE || !fetestexcept(FE_DIVBYZERO)) return 6; \
} while (0)
int check_float(void) { CHECK_TYPE(f, float, 0.000001L, 0x1p-30f); return 0; }
int check_double(void) { CHECK_TYPE(, double, 0.000000000000001L, 0x1p-60); return 0; }
int check_long_double(void) { CHECK_TYPE(l, long double, 0.00000000000000001L, 0x1p-80L); return 0; }
int entry(void) {
  if (check_float() || check_double() || check_long_double()) return 10;
  errno = 0; feclearexcept(FE_ALL_EXCEPT);
  if (!isinf(exp2m1f(200)) || errno != ERANGE || !fetestexcept(FE_OVERFLOW)) return 7;
  errno = 0; feclearexcept(FE_ALL_EXCEPT);
  if (!isinf(exp10m1(10000)) || errno != ERANGE || !fetestexcept(FE_OVERFLOW)) return 8;
  errno = 0; feclearexcept(FE_ALL_EXCEPT);
  if (log10p1f(0x1p-149f) != 0 || errno != ERANGE || !fetestexcept(FE_UNDERFLOW)) return 9;
  return 42;
}
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 42)
		})
	}
}

func TestC23Exp2m1ExactIntegers(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <math.h>
#include <fenv.h>
#include <float.h>
#define CHECK(S, T, P) do { \
    volatile T one = 1, minus_one = -1, p = (P); \
    if (exp2m1##S(one) != 1 || exp2m1##S(minus_one) != (T)-0.5 || \
        exp2m1##S(p) != ldexp##S((T)1, (P)) - 1) { fesetround(FE_TONEAREST); return 1; } \
} while (0)
int entry(void) {
    int modes[] = { FE_TONEAREST, FE_DOWNWARD, FE_UPWARD, FE_TOWARDZERO };
    for (int i = 0; i < 4; ++i) {
        if (fesetround(modes[i])) return 2;
        CHECK(f, float, FLT_MANT_DIG);
        CHECK(, double, DBL_MANT_DIG);
        CHECK(l, long double, LDBL_MANT_DIG);
    }
    fesetround(FE_TONEAREST);
    return 42;
}
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 42)
		})
	}
}
