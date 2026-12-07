//go:build linux && (amd64 || arm64)

package nyancc

import (
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"testing"
)

func TestFenvAutomaticResolution(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <fenv.h>
int run_fenv(void) {
 fenv_t saved;
 fexcept_t flags;
 femode_t mode;
 int result = 0;
 if (fegetenv(&saved)) return 1;
 int old_round = fegetround();
 int old_flags = fetestexcept(FE_ALL_EXCEPT);
 if (fegetmode(&mode)) result = 2;
 if (!result && fesetround(FE_DOWNWARD)) result = 3;
 if (!result && fegetround() != FE_DOWNWARD) result = 4;
 if (!result && feclearexcept(FE_ALL_EXCEPT)) result = 5;
 if (!result && feraiseexcept(FE_INVALID | FE_INEXACT)) result = 6;
 if (!result && (fetestexcept(FE_INVALID | FE_INEXACT) != (FE_INVALID | FE_INEXACT))) result = 7;
 if (!result && fegetexceptflag(&flags, FE_ALL_EXCEPT)) result = 8;
 if (!result && fetestexceptflag(&flags, FE_INVALID) != FE_INVALID) result = 9;
 if (!result && feclearexcept(FE_ALL_EXCEPT)) result = 10;
 if (!result && fesetexceptflag(&flags, FE_INVALID)) result = 11;
 if (!result && fetestexcept(FE_INVALID) != FE_INVALID) result = 12;
 if (!result && fesetmode(&mode)) result = 13;
 if (fesetenv(&saved)) return 14;
 if (fegetround() != old_round || fetestexcept(FE_ALL_EXCEPT) != old_flags) return 15;
 return result;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "run_fenv", 0)
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
