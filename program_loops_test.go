package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramLoopsAndUpdates(t *testing.T) {
	requireJITHost(t)
	source := "#define ADD(base, ...) ((base) __VA_OPT__(+ (__VA_ARGS__)))\n" +
		"#define EMPTY\n" +
		"int macro_empty(void) { return ADD(42, EMPTY); }\n" +
		"int macro_some(void) { return ADD(19, 23); }\n" +
		"int for_loop(void) { int total=0; for (int i=0; i<5; ++i) { " +
		"if (i==2) continue; total += i+8; } return total+2; }\n" +
		"int do_loop(void) { int i=0, total=0; do { if (++i<2) continue; total += 20; } " +
		"while (i<3); return total+2; }\n" +
		"int for_return(void) { for (;;) return 42; }\n" +
		"int do_return(void) { do { return 42; } while (0); }\n" +
		"int do_break(void) { do { break; } while (1); return 42; }\n" +
		"int once(void) { int a[2]={39,100}; int i=0; int old=a[i++]++; int *p=a; " +
		"++p; p-=1; return old + (*p-39) + i + (a[1]==100); }\n" +
		"int narrow_update(void) { unsigned char c=255; c+=42; c^=1; c>>=2; return c+32; }\n" +
		"int signed_post(void) { signed char c=-1; return c++==-1 && c==0 ? 42 : 8; }\n"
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
			for _, name := range []string{"for_loop", "do_loop", "for_return", "do_return", "do_break", "once", "narrow_update", "signed_post", "macro_empty", "macro_some"} {
				assertProgramResult(t, prog, name, 42)
			}
		})
	}
}
