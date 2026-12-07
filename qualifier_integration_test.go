package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestQualifiedObjectsAndArrayInitialization(t *testing.T) {
	requireJITHost(t)
	source := `
static const char prefix[3] = "ok";
int result(void) {
    struct Inner { int value; };
    struct Outer { struct Inner nested; };
    const struct Outer item = {.nested = {40}};
    const char suffix[2] = "!";
    const char *p = prefix;
    const int *v = &item.nested.value;
    return (p[0] == 'o' && p[1] == 'k') + (suffix[0] == '!') + *v;
}
`
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		program, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatal(err)
		}
		defer program.Close()
		assertProgramResult(t, program, "result", 42)
	}
}
