package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestArithmeticInitializerUnevaluatedComma(t *testing.T) {
	requireJITHost(t)
	source := `#include <complex.h>
 static double a = 1.0 ? 42.0 : (2.0, 3.0);
 static long double b = 0.0L ? (2.0L, 3.0L) : 42.0L;
 static int c = 1.0 || (1.0, 0.0);
 static int d = 0.0 && (1.0, 0.0);
 static double e = 1.0 ? 42.0 : (0.0 ? 1.0 : (1.0 / 0.0, 3.0));
 static double g = CMPLX(0.0, 1.0) ? 42.0 : (2.0, 3.0);
 int f(void) { return a == 42.0 && b == 42.0L && c == 1 && d == 0 && e == 42.0 && g == 42.0; }
` + "\n"
	prog, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer prog.Close()
	assertProgramResult(t, prog, "f", 1)
}

func TestArithmeticInitializerCommaRestrictions(t *testing.T) {
	for _, expr := range []string{
		"1.0 ? (1.0, 2.0) : 3.0",
		"0.0 ? 1.0 : (2.0, 3.0)",
		"0.0 || (1.0, 2.0)",
		"1.0 && (1.0, 2.0)",
		"1.0 ? 1.0 : (x, 2.0)",
	} {
		source := "double x; static double a = " + expr + ";\n"
		prog, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, abi.C)
		if err == nil {
			prog.Close()
			t.Errorf("accepted %s", expr)
		}
	}
}
