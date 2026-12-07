//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestHostedMathConstantsAndLibm(t *testing.T) {
	skipOnILP32Host(t)
	const source = `
#include <float.h>
#include <math.h>
#include <errno.h>
#include <fenv.h>

static_assert(_Generic(INFINITY, float: 1, default: 0));
static_assert(_Generic(NAN, float: 1, default: 0));
static_assert(_Generic(HUGE_VAL, double: 1, default: 0));
static_assert(_Generic(HUGE_VALL, long double: 1, default: 0));
static float inf_f = HUGE_VALF;
static double inf_d = INFINITY;
static long double inf_l = -HUGE_VALL;
static double narrowed = (double)HUGE_VALL;
static long double promoted_nan = NAN;
static float nan_f = NAN + 1.0F;
static long double nan_l = HUGE_VALL * 0.0L;
static int compare_wide = HUGE_VALL > 0x1p16000L && !((long double)NAN == 0.0L);
static float snan_f = FLT_SNAN;
static double snan_d = DBL_SNAN;
static long double snan_l = LDBL_SNAN;
static double (*root)(double) = sqrt;

int entry(void) {
    if (!isinf(inf_f) || !isinf(inf_d) || !isinf(inf_l) || !signbit(inf_l) || !isinf(narrowed)) return 1;
    if (!isnan(promoted_nan) || !isnan(nan_f) || !isnan(nan_l) || !compare_wide) return 2;
    if (!issignaling(snan_f) || !issignaling(snan_d) || !issignaling(snan_l) || issignaling(nan_f)) return 3;
    if (!iscanonical(inf_l) || !isunordered(0.0, nan_f) || isless(0.L, promoted_nan)) return 4;
    if (root(144.0) != 12.0 || sqrtl(81.0L) != 9.0L || sqrtf(16.0F) != 4.0F) return 5;
    if (!iseqsig(fma(2.0, 3.0, -5.0), 1.0) || ffma(2.0, 3.0, -5.0) != 1.0F) return 6;
    fenv_t saved;
    if (feholdexcept(&saved)) return 7;
    errno = 0;
    int domain = isnan(root(-1.0)) && errno == EDOM && fetestexcept(FE_INVALID);
    if (fesetenv(&saved) || !domain) return 8;
    return 42;
}
`
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		assertProgramResult(t, p, "entry", 42)
	}
}

func TestHostedMathChecksDeclaration(t *testing.T) {
	unit := TranslationUnit{Source: "int sqrt(int); int entry(void) { return sqrt(5); }\n"}
	_, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, abi.C)
	if err == nil || !strings.Contains(err.Error(), `undefined function "sqrt"`) {
		t.Fatalf("got %v, want an undefined function diagnostic for sqrt", err)
	}
}
