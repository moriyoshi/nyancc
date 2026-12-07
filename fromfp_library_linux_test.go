//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestFromfpLibrary(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <math.h>
#include <fenv.h>
#include <errno.h>
#include <float.h>
#include <limits.h>

#define CHECK_VARIANTS(S) do { \
 if (fromfp##S(2.5, FP_INT_TONEAREST, 8) != 2 || \
     fromfp##S(3.5, FP_INT_TONEAREST, 8) != 4 || \
     fromfp##S(-2.5, FP_INT_TONEARESTFROMZERO, 8) != -3 || \
     fromfp##S(-2.1, FP_INT_UPWARD, 8) != -2 || \
     fromfp##S(-2.1, FP_INT_DOWNWARD, 8) != -3 || \
     fromfp##S(-2.9, FP_INT_TOWARDZERO, 8) != -2) return 1; \
 if (ufromfp##S(255, FP_INT_TOWARDZERO, 8) != 255 || \
     ufromfp##S(-0.5, FP_INT_UPWARD, 8) != 0 || \
     fromfpx##S(-128, FP_INT_TOWARDZERO, 8) != -128 || \
     ufromfpx##S(1.5, FP_INT_TONEAREST, 8) != 2) return 2; \
 if (!isnan(fromfp##S(128, FP_INT_TOWARDZERO, 8)) || \
     !isnan(fromfp##S(-129, FP_INT_TOWARDZERO, 8)) || \
     !isnan(ufromfp##S(256, FP_INT_TOWARDZERO, 8)) || \
     !isnan(ufromfpx##S(-1, FP_INT_TOWARDZERO, 8)) || \
     !isnan(fromfpx##S(0, FP_INT_TOWARDZERO, 0))) return 3; \
} while (0)

int check_fromfp(void) {
 fenv_t saved;
 if (feholdexcept(&saved)) return 90;
 CHECK_VARIANTS(f);
 CHECK_VARIANTS();
 CHECK_VARIANTS(l);
 if (fromfpl(-0x1p16383L, FP_INT_TOWARDZERO, 16384) != -0x1p16383L) return 4;
 if (!isnan(fromfpl(0x1p16383L, FP_INT_TOWARDZERO, 16384))) return 5;
 if (fromfpl(LDBL_MAX, FP_INT_TOWARDZERO, UINT_MAX) != LDBL_MAX) return 6;
 if (ufromfpl(LDBL_MAX, FP_INT_TOWARDZERO, 16384) != LDBL_MAX) return 7;
 if (!isnan(fromfp(INFINITY, FP_INT_TOWARDZERO, 8)) ||
     !isnan(fromfp(NAN, FP_INT_TOWARDZERO, 8))) return 8;
 feclearexcept(FE_ALL_EXCEPT);
 feraiseexcept(FE_DIVBYZERO);
 errno = 0;
 if (fromfp(1.2, FP_INT_UPWARD, 8) != 2 ||
     fetestexcept(FE_INEXACT | FE_INVALID) ||
     !fetestexcept(FE_DIVBYZERO) || errno) return 9;
 feclearexcept(FE_ALL_EXCEPT);
 if (fromfpx(1.2, FP_INT_UPWARD, 8) != 2 ||
     !fetestexcept(FE_INEXACT) || fetestexcept(FE_INVALID)) return 10;
 feclearexcept(FE_ALL_EXCEPT);
 errno = 0;
 if (!isnan(fromfpx(127.5, FP_INT_UPWARD, 8)) || errno != EDOM ||
     !fetestexcept(FE_INVALID) || fetestexcept(FE_INEXACT)) return 11;
 feclearexcept(FE_ALL_EXCEPT);
 if (fromfpx(2, FP_INT_UPWARD, 8) != 2 || fetestexcept(FE_INEXACT)) return 12;
 if (fesetenv(&saved)) return 13;
 return 0;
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
			assertProgramResult(t, p, "check_fromfp", 0)
		})
	}
}
