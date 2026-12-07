//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestTypeGenericMath(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <tgmath.h>
#include <tgmath.h>
static_assert(__STDC_VERSION_TGMATH_H__ == 202311L);
#define IS(x, T) _Generic((x), T: 1, default: 0)
static_assert(IS(sin(0.0f), float));
static_assert(IS(sin(0), double));
static_assert(IS(sin(0.0L), long double));
static_assert(IS(sin((float complex)0), float complex));
static_assert(IS(fabs((double complex)0), double));
static_assert(IS(pow((float complex)0, 1), double complex));
static_assert(IS(pow(1.0f, (long double complex)0), long double complex));
static_assert(IS(remainder(1.0f, 1), double));
static_assert(IS(fma(1.0f, 2.0f, 3.0L), long double));
static_assert(IS(nexttoward(1.0f, 2.0L), float));
static_assert(IS(creal(1.0f), float));
static_assert(IS(cproj(1), double complex));
static_assert(IS(atan2pi(1.0f, 2.0f), float));
static_assert(IS(fmaximum_mag_num(1.0f, 2), double));
static_assert(IS(pown(1.0f, 2), float));
static_assert(IS(fadd(1.0L, 2.0f), float));
static_assert(IS(dadd(1.0f, 2.0f), double));
static_assert(IS(ffma(1.0f, 2.0f, 3.0L), float));
static_assert(IS(dsqrt(1.0f), double));
/* The narrow variants have the same result type, so inspect the selected
   function's parameter types to distinguish the double and long variants. */
static_assert(IS(__NYANCC_TG_NARROW(fadd, __NYANCC_TG_TYPE(1.0f) + __NYANCC_TG_TYPE(2.0f)), float (*)(double, double)));
static_assert(IS(__NYANCC_TG_NARROW(fadd, __NYANCC_TG_TYPE(1) + __NYANCC_TG_TYPE(2)), float (*)(double, double)));
static_assert(IS(__NYANCC_TG_NARROW(fadd, __NYANCC_TG_TYPE(1) + __NYANCC_TG_TYPE(2.0L)), float (*)(long double, long double)));
static_assert(IS(pow((float complex)0, (float)0), float complex));
static_assert(IS(pow((float complex)0, (double)0), double complex));
static_assert(IS(pow((float complex)0, (long double)0), long double complex));
static_assert(IS(remainder((unsigned _BitInt(37))1, 1.0f), double));
int entry(void) {
    float x = 0.0f;
    int n = 0;
    if (sin(x++) != 0 || x != 1) return 1;
    if (pow(2.0f, ++n) != 2 || n != 1) return 2;
    if (fabs(CMPLXF(3, 4)) != 5.0f) return 3;
    if (creal(pow(CMPLX(1, 1), 2)) > 0.00001) return 4;
    if (fma(2.0, 3.0, 4.0) != 10.0) return 5;
    return 42;
}
`
	if _, err := translateIntUnit(TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}); err != nil {
		t.Fatal(err)
	}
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
