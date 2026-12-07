package nyancc

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestConfigUnitFS(t *testing.T) {
	requireJITHost(t)
	fsys := fstest.MapFS{
		"proj/main.c": {Data: []byte("#include \"dep.h\"\n#include <stdint.h>\nint32_t entry(int x) { return x + OFFSET; }\n")},
		"proj/dep.h":  {Data: []byte("#define OFFSET 5\n")},
		"other/dep.h": {Data: []byte("#error wrong directory\n")},
		"proj/big.c":  {Data: []byte(strings.Repeat("int a;\n", 20))},
		"top.c":       {Data: []byte("#include \"top.h\"\nint top(void) { return TOP; }\n")},
		"top.h":       {Data: []byte("#define TOP 9\n")},
	}
	var c Config
	unit, err := c.UnitFS(fsys, "proj/main.c", nil)
	if err != nil {
		t.Fatal(err)
	}
	program, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer program.Close()
	assertProgramResult(t, program, "entry", 12, 7)

	top, err := c.UnitFS(fsys, "top.c", nil)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := CompileProgram([]TranslationUnit{top}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer p2.Close()
	if got, err := p2.Call("top"); err != nil || got != 9 {
		t.Fatalf("top() = %d, %v", got, err)
	}

	if _, err := c.UnitFS(fsys, "proj/none.c", nil); err == nil {
		t.Fatal("missing file: no error")
	}
	small := Config{}
	small.Limits.MaxSourceBytes = 10
	if _, err := small.UnitFS(fsys, "proj/big.c", nil); err == nil {
		t.Fatal("over-limit file: no error")
	}
	if _, err := c.UnitFS(nil, "x.c", nil); err == nil {
		t.Fatal("nil file system: no error")
	}
}
