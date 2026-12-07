package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestBitFieldReadsAndUpdates(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	source := `
 struct S { unsigned a:3; signed b:5; unsigned c:9; unsigned char tail; };
 struct S data[2];
 struct W { unsigned long pad:7; unsigned long value:57; _Bool flag:1; unsigned char tail; };
 struct W wide;
 int entry(void) {
   int i = 0, x;
   data[0].tail = 42;
   data[0].a = 7;
   x = (data[i++].b = 31);
   if (i != 1 || x != -1 || data[0].a != 7 || data[0].tail != 42) return 1;
   x = data[0].b++;
   if (x != -1 || data[0].b != 0) return 2;
   x = (data[0].a += 3);
   if (x != 2 || data[0].a != 2) return 3;
   x = ++data[0].b;
   if (x != 1 || data[0].b != 1) return 4;
   data[0].c = 511;
   if (data[0].c != 511 || data[0].tail != 42 || data[0].a != 2) return 5;
   wide.pad = 99;
   wide.value = 0x1ffffffffffffffUL;
   wide.flag = 8; wide.tail = 42;
   if (wide.pad != 99 || wide.value != 0x1ffffffffffffffUL || wide.flag != 1 || wide.tail != 42) return 6;
   if ((wide.value += 1) != 0 || wide.value != 0 || wide.pad != 99 || wide.tail != 42) return 7;
   return 42;
 }
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		prog, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, prog, "entry", 42)
		prog.Close()
	}
}
