package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramSwitch(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	source := "int pick(int n) { int v=0; switch(n) { " +
		"case -1: v=40; case 3: v+=2; break; default: v=4; } return v; }\n" +
		"int loops(void) { int v=10; for(int i=0;i<4;i++) { " +
		"switch(i) { case 1: continue; case 2: break; default: v+=i; } v+=9; } return v+2; }\n" +
		"int no_default(int n) { switch(n) { case 1: return 9; } return 42; }\n" +
		"int all_return(int n) { switch(n) { case 7: return 42; default: return 9; } }\n" +
		"int sparse(unsigned long n) { switch(n++) { case 0x100000000UL: break; default: return 0; } " +
		"return n == 0x100000001UL ? 42 : 1; }\n"
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			assertProgramResult(t, prog, "pick", 42, 0xffffffff)
			assertProgramResult(t, prog, "pick", 2, 3)
			assertProgramResult(t, prog, "pick", 4, 8)
			assertProgramResult(t, prog, "loops", 42)
			assertProgramResult(t, prog, "no_default", 42, 2)
			assertProgramResult(t, prog, "all_return", 42, 7)
			big := uint64(1) << 32
			assertProgramResult(t, prog, "sparse", 42, uintptr(big))
		})
	}
}
