package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompatibleAnonymousMembersAcrossScopes(t *testing.T) {
	const source = `
struct S { struct { int x; }; union { int y; long z; }; };
static struct S value = { .x = 40, .y = 2 };
struct S *p = &value;
int entry(void) {
    struct S { struct { int x; }; union { int y; long z; }; };
    extern struct S *p;
    return p->x + p->y;
}
`
	requireJITHost(t)
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		program, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, program, "entry", 42)
		program.Close()
	}
}

func TestIncompatibleAnonymousMembersAcrossScopes(t *testing.T) {
	for _, member := range []string{`struct { long x; };`, `union { int x; };`} {
		_, err := parseUnitTest(t, `
struct S { struct { int x; }; };
extern struct S *p;
int f(void) {
    struct S { `+member+` };
    extern struct S *p;
    return 0;
}`)
		if err == nil {
			t.Errorf("accepted incompatible member %s", member)
		}
	}
}
