package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramBlockStorage(t *testing.T) {
	requireJITHost(t)
	sources := []TranslationUnit{
		{Source: `
static int private = 13;
int counter(void) { static int n = 39; return ++n; }
int other(void) { static int n = 41; return ++n; }
int local_state(void) {
    static int n = 7;
    static int *address = &n;
    static int values[] = {[3] = 21};
    {
        static int n = 0;
        ++n;
        if (n != 1) return 0;
    }
    return *address + values[3] + 14;
}
int block_extern(void) {
    int shared = 100;
    {
        extern int shared;
        extern int private;
        int helper(int);
        return private + helper(shared);
    }
}
int composite(void) {
    extern int ext_array[];
    extern int ext_array[4];
    static_assert(sizeof(ext_array) == 4 * sizeof(int));
    return ext_array[3] + sizeof(ext_array);
}
int inferred_later(void) {
    extern int inferred;
    return inferred;
}
auto inferred = 42;
`},
		{Source: `
int shared = 27;
int helper(int x) { return x + 2; }
int ext_array[] = {0, 0, 0, 26};
`},
	}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram(sources, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "counter", 40)
			assertProgramResult(t, p, "counter", 41)
			assertProgramResult(t, p, "other", 42)
			assertProgramResult(t, p, "local_state", 42)
			assertProgramResult(t, p, "local_state", 0)
			assertProgramResult(t, p, "block_extern", 42)
			assertProgramResult(t, p, "composite", 42)
			assertProgramResult(t, p, "inferred_later", 42)
		})
	}
}

func TestBlockStorageConstraints(t *testing.T) {
	for _, source := range []string{
		`int f(void) { static int n; extern int n; return n; }`,
		`int f(void) { extern int n; extern int n = 1; return n; }`,
		`int f(void) { int n(void); return n(); } int n;`,
		`int f(void) { extern int n; return n; } int n(void);`,
		`int f(void) { int n(void); return n(); } auto n = 1;`,
	} {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
