//go:build linux

package nyancc

import (
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileAllocatedVariableLengthArrays(t *testing.T) {
	requireJITHost(t)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	symbols := NativeSymbols{Functions: make(map[string]uintptr)}
	for _, name := range []string{"malloc", "free"} {
		addr, err := purego.Dlsym(libc, name)
		if err != nil {
			t.Fatal(err)
		}
		symbols.Functions[name] = addr
	}
	const source = `
void *malloc(unsigned long);
void free(void *);
int entry(int length) {
    typedef int Row[length];
    Row *rows = malloc(2 * sizeof(Row));
    if (rows == nullptr) return -1;
    rows[0][length-1] = 13;
    rows[1][0] = 29;
    int result = rows[0][length-1] + rows[1][0];
    free(rows);
    return result;
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi, symbols)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, length := range []uintptr{1, 4, 17} {
				assertProgramResult(t, p, "entry", 42, length)
			}
		})
	}
}
