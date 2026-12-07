package nyancc

import (
	"testing"
)

func TestPragmaOperatorAfterMacroExpansion(t *testing.T) {
	checkPreprocessing(t, `
#define ARG "STDC FP_CONTRACT OFF"
#define OPEN (
#define CLOSE )
#define ID(x) x
#define OP _Pragma
before _Pragma(ARG) middle _Pragma OPEN ARG CLOSE
ID(_Pragma)(ARG) OP(ARG) after
#define STRINGIFY(x) #x
STRINGIFY(_Pragma(ARG))
`, []string{"before", "middle", "after", `"_Pragma(ARG)"`})
}
