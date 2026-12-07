package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramStandardHeaders(t *testing.T) {
	requireJITHost(t)
	source := "#include <stddef.h>\n#include <stdint.h>\n#include <stdbool.h>\n#include <iso646.h>\n" +
		"typedef struct Record { char flag; int values[3]; } Record;\n" +
		"static_assert(offsetof(Record,values[1])==8, \"record layout\");\n" +
		"static_assert(sizeof(uint64_t)==8 and INT32_MAX==2147483647);\n" +
		"int entry(void) { size_t off=offsetof(Record,values[1]); uint8_t n=34; " +
		"bool good=NULL==(void *)0; return good ? n+off : 0; }\n"
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{
				IncludeFS: StandardHeaders(),
			}}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			assertProgramResult(t, prog, "entry", 42)
		})
	}
}
