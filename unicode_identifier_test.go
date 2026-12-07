package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestUnicodeIdentifiersRuntime(t *testing.T) {
	requireJITHost(t)
	source := "#define \\u03b1 17\nint entry(void) { int 变量 = α; int \\u00e9 = 25; return 变量 + é + (unsigned char)\"é\"[0] - 0xc3 + (U'字' == 0x5b57) - 1; }\n"
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "entry", 42)
		p.Close()
	}
}
