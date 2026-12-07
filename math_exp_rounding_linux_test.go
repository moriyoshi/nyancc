//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestC23ExpM1LargeNegativeRounding(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <math.h>
#include <fenv.h>
#include <errno.h>
#pragma STDC FENV_ACCESS ON
#define CHECK(S, T, NEXT, CODE) do { \
    volatile T x = (T)inputs[j]; \
    T expected = (mode == FE_UPWARD || mode == FE_TOWARDZERO) ? NEXT((T)-1, (T)0) : (T)-1; \
    feclearexcept(FE_ALL_EXCEPT); \
    feraiseexcept(FE_INVALID); errno = EDOM; \
    if (exp2m1##S(x) != expected || (fetestexcept(FE_INEXACT | FE_INVALID) != (FE_INEXACT | FE_INVALID)) || errno != EDOM) { result = CODE + i * 10; goto done; } \
    feclearexcept(FE_ALL_EXCEPT); \
    feraiseexcept(FE_INVALID); errno = EDOM; \
    if (exp10m1##S(x) != expected || (fetestexcept(FE_INEXACT | FE_INVALID) != (FE_INEXACT | FE_INVALID)) || errno != EDOM) { result = CODE + 1 + i * 10; goto done; } \
} while (0)
int entry(void) {
    int original = fegetround(), result = 0;
    int modes[] = { FE_TONEAREST, FE_DOWNWARD, FE_UPWARD, FE_TOWARDZERO };
    int inputs[] = { -200, -20000 };
    for (int i = 0; i < 4; ++i) {
        int mode = modes[i];
        if (fesetround(mode)) { result = 3; break; }
        for (int j = 0; j < 2; ++j) {
        CHECK(f, float, nextafterf, 10);
        CHECK(, double, nextafter, 12);
        CHECK(l, long double, nextafterl, 14);
        }
        if (result) break;
    }
done: fesetround(original);
    return result;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		units := []TranslationUnit{
			{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}},
			{Source: mathExpImplementation, Options: SourceOptions{IncludeFS: StandardHeaders()}},
		}
		p, err := CompileProgram(units, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		assertProgramResult(t, p, "entry", 0)
	}
}
