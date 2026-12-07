package frontend

import (
	"strings"
	"testing"
)

func TestPragmaOperatorExpandedOperandValidation(t *testing.T) {
	for _, source := range []string{
		"#define ARG 42\n_Pragma(ARG)\n",
		"#define ARG \"STDC FP_CONTRACT MAYBE\"\n_Pragma(ARG)\n",
		// Standard pragmas themselves must not expand macro names.
		"#define MODE ON\n#pragma STDC FP_CONTRACT MODE\n",
	} {
		if _, err := PreprocessSource(source); err == nil || !(strings.Contains(err.Error(), "_Pragma requires") || strings.Contains(err.Error(), "invalid STDC pragma")) {
			t.Errorf("%q: got %v", source, err)
		}
	}
}

func TestExpandedPragmaOperatorPreservesScope(t *testing.T) {
	tokens, err := PreprocessSource(`
#define MODE "STDC FENV_ACCESS ON"
#define OP _Pragma
OP(MODE)
int f(void) { return 0; }
`)
	if err != nil {
		t.Fatal(err)
	}
	unit, err := ParseIntTranslationUnit(tokens)
	if err != nil {
		t.Fatal(err)
	}
	if !unit.Declarations[0].Definition.FenvAccess {
		t.Fatal("expanded pragma did not set the function's floating environment mode")
	}
}
