//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestComplexMathAutomaticResolution(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <complex.h>
static double complex (*root)(double complex) = csqrt;
int math_values(void) {
    if (cabsf(CMPLXF(3, 4)) != 5.0f) return 1;
    if (cabsl(CMPLXL(3, 4)) != 5.0L) return 2;
    if (csqrt(CMPLX(3, 4)) != CMPLX(2, 1)) return 3;
    if (root(CMPLX(3, 4)) != CMPLX(2, 1)) return 4;
    if (csqrtl(CMPLXL(3, 4)) != CMPLXL(2, 1)) return 5;
    double complex power = cpow(CMPLX(1, 1), CMPLX(2, 0));
    if (creal(power) < -0.000001 || creal(power) > 0.000001 ||
        cimag(power) < 1.999999 || cimag(power) > 2.000001) return 6;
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
			assertProgramResult(t, p, "math_values", 42)
		})
	}
}
