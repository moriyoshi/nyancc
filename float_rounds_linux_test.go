//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestFloatRoundsReflectsEnvironment(t *testing.T) {
	const source = `
#include <float.h>
#include <fenv.h>
#pragma STDC FENV_ACCESS ON
int check_rounds(void) {
    fenv_t saved;
    if (fegetenv(&saved) != 0) return 0;
    int ok = 1;
    if (fesetround(FE_TONEAREST) != 0 || FLT_ROUNDS != 1) ok = 0;
    if (fesetround(FE_TOWARDZERO) != 0 || FLT_ROUNDS != 0) ok = 0;
    if (fesetround(FE_UPWARD) != 0 || FLT_ROUNDS != 2) ok = 0;
    if (fesetround(FE_DOWNWARD) != 0 || FLT_ROUNDS != 3) ok = 0;
    if (fesetround(FE_TONEAREST) != 0 || FLT_ROUNDS != 1) ok = 0;
    return fesetenv(&saved) == 0 && ok;
}
`
	for _, entry := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(entry.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, entry.flavor)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := program.Close(); err != nil {
					t.Error(err)
				}
			})
			assertProgramResult(t, program, "check_rounds", 1)
		})
	}
}
