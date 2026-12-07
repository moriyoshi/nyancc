//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestLongDoubleComplexProductNearOverflow(t *testing.T) {
	const source = `
#include <complex.h>
static long double complex product(long double complex a, long double complex b) { return a * b; }
int check_product(void) {
    volatile long double a = 1e3000L, b = 1e2999L, c = 1.2e1932L, d = 3e1931L;
    long double complex z = product(CMPLXL(a,b), CMPLXL(c,d));
    long double r = creall(z), i = cimagl(z);
    return r > 1.169999999999999L * 1e4932L && r < 1.170000000000001L * 1e4932L &&
           i > 4.19999999999999L * 1e4931L && i < 4.20000000000001L * 1e4931L;
}

`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "check_product", 1)
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLongDoubleComplexProductSubnormalSum(t *testing.T) {
	const source = `
#include <complex.h>
#include <float.h>
static long double complex product(long double complex a, long double complex b) { return a * b; }
int check_product(void) {
    volatile long double a = 0x1p-8200L;
#if LDBL_MANT_DIG == 64
    volatile long double b = 0x1p-8246L;
    long double least = 0x1p-16445L;
#else
    volatile long double b = 0x1p-8295L;
    long double least = 0x1p-16494L;
#endif
    long double complex z = product(CMPLXL(a,a), CMPLXL(b,b));
    return creall(z) == 0 && cimagl(z) == least;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "check_product", 1)
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
