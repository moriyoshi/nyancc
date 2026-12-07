//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestPiScaledMathRuntime(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <math.h>
#include <fenv.h>
#include <errno.h>
int entry(void) {
    if (acospi(1) != 0 || acospi(-1) != 1 || acospi(0) != 0.5) return 1;
    if (asinpif(1) != 0.5f || asinpil(-1) != -0.5L || atanpi(1) != 0.25) return 2;
    if (atan2pi(0.0, -0.0) != 1 || atan2pi(-0.0, -0.0) != -1) return 3;
    if (atan2pif(INFINITY, -INFINITY) != 0.75f || atan2pil(-INFINITY, INFINITY) != -0.25L) return 4;
    if (!signbit(asinpi(-0.0)) || !signbit(atanpi(-0.0)) || !signbit(atan2pi(-0.0, 1))) return 5;
    if (sinpi(0.5) != 1 || sinpif(-1.5f) != 1 || sinpil(2.5L) != 1) return 6;
    if (cospi(1) != -1 || cospif(2) != 1 || cospil(1.5L) != 0 || signbit(cospi(-0.5))) return 7;
    if (!signbit(sinpi(-2)) || signbit(sinpi(1))) return 8;
    if (!signbit(tanpi(1)) || signbit(tanpi(-1)) || !signbit(tanpi(-2))) return 9;
    feclearexcept(FE_ALL_EXCEPT); errno = 0;
    if (!isinf(tanpi(0.5)) || signbit(tanpi(0.5)) || !(fetestexcept(FE_DIVBYZERO)) || errno != ERANGE) return 10;
    if (!signbit(tanpif(1.5f)) || !signbit(tanpil(-0.5L))) return 11;
    feclearexcept(FE_ALL_EXCEPT); errno = 0;
    if (!isnan(cospi(INFINITY)) || !(fetestexcept(FE_INVALID)) || errno != EDOM) return 12;
    feclearexcept(FE_ALL_EXCEPT); errno = 0;
    if (!isnan(acospi(2)) || !(fetestexcept(FE_INVALID)) || errno != EDOM) return 13;
    if (fabs(sinpi(1000000000000.25) - 0.7071067811865475244) > 1e-15) return 14;
    if (fabs(cospi(1000000000000.25) - 0.7071067811865475244) > 1e-15) return 15;
    if (fabs(tanpi(0.25) - 1) > 1e-15 || fabs(atan2pi(1, -1) - 0.75) > 1e-15) return 16;
    return 42;
}

`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			opts := SourceOptions{IncludeFS: StandardHeaders()}
			p, err := CompileProgram([]TranslationUnit{{Source: source, Options: opts}}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 42)
		})
	}
}

func TestPiScaledMathTinyRange(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <math.h>
#include <float.h>
#include <errno.h>
int entry(void) {
    volatile float xf = FLT_TRUE_MIN;
    volatile double xd = DBL_TRUE_MIN;
    volatile long double xl = LDBL_TRUE_MIN;
    errno = 0; if (sinpif(xf) == 0 || errno != ERANGE) return 1;
    errno = 0; if (tanpif(xf) == 0 || errno != ERANGE) return 2;
    errno = 0; if (sinpi(xd) == 0 || errno != ERANGE) return 3;
    errno = 0; if (tanpi(xd) == 0 || errno != ERANGE) return 4;
    errno = 0; if (sinpil(xl) == 0 || errno != ERANGE) return 5;
    errno = 0; if (tanpil(xl) == 0 || errno != ERANGE) return 6;
    errno = EDOM; if (sinpi(0.0) != 0 || errno != EDOM) return 7;
    errno = EDOM; if (tanpi(1.0) != 0 || errno != EDOM) return 8;
    errno = EDOM; if (sinpi(0.5) != 1 || errno != EDOM) return 9;
    errno = 0; if (!signbit(sinpif(-xf)) || errno != ERANGE) return 10;
    errno = 0; if (!signbit(tanpi(-xd)) || errno != ERANGE) return 11;
    errno = 0; if (asinpif(xf) != 0 || errno != ERANGE) return 12;
    errno = 0; if (asinpi(xd) != 0 || errno != ERANGE) return 13;
    errno = 0; if (asinpil(xl) != 0 || errno != ERANGE) return 14;
    errno = 0; if (atanpif(xf) != 0 || errno != ERANGE) return 15;
    errno = 0; if (atanpi(xd) != 0 || errno != ERANGE) return 16;
    errno = 0; if (atanpil(xl) != 0 || errno != ERANGE) return 17;
    errno = EDOM; if (!signbit(asinpi(-0.0)) || errno != EDOM) return 18;
    errno = EDOM; if (!signbit(atanpi(-0.0)) || errno != EDOM) return 19;
    xf = FLT_MIN; xd = DBL_MIN; xl = LDBL_MIN;
    errno = 0; if (asinpif(xf) == 0 || errno != ERANGE) return 20;
    errno = 0; if (asinpi(xd) == 0 || errno != ERANGE) return 21;
    errno = 0; if (asinpil(xl) == 0 || errno != ERANGE) return 22;
    errno = 0; if (atanpif(xf) == 0 || errno != ERANGE) return 23;
    errno = 0; if (atanpi(xd) == 0 || errno != ERANGE) return 24;
    errno = 0; if (atanpil(xl) == 0 || errno != ERANGE) return 25;
    return 42;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "entry", 42)
		p.Close()
	}
}
