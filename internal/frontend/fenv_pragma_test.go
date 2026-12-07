package frontend

import (
	"strings"
	"testing"
)

func TestFenvAccessPragmaScope(t *testing.T) {
	source := `
#pragma STDC FENV_ACCESS ON
int f(void) {
 double x = 1.0 / 3.0;
 for (double y = 1.0 / 3.0; y < 1.0; y = y + 1.0) { _Pragma("STDC FENV_ACCESS OFF") y = 0.0; }
 { _Pragma("STDC FENV_ACCESS OFF") x = 2.0 / 3.0; }
 x = 3.0 / 4.0;
 return 0;
}
_Pragma("STDC FENV_ACCESS DEFAULT")
int g(void) { return 0; }
#define ACCESS(x) _Pragma(#x)
ACCESS(STDC FENV_ACCESS ON)
int h(void) { return 0; }
`
	tokens, err := PreprocessSource(source)
	if err != nil {
		t.Fatal(err)
	}
	unit, err := ParseIntTranslationUnit(tokens)
	if err != nil {
		t.Fatal(err)
	}
	if !unit.Declarations[0].Definition.FenvAccess || unit.Declarations[1].Definition.FenvAccess || !unit.Declarations[2].Definition.FenvAccess {
		t.Fatal("function entry mode not applied")
	}
	stmts := unit.Declarations[0].Definition.Statements
	if len(stmts) != 5 || !stmts[0].FenvAccess || !stmts[1].FenvAccess || !stmts[1].Statements[0].FenvAccess || stmts[1].ThenBranch.Statements[0].FenvAccess || !stmts[2].FenvAccess || stmts[2].Statements[0].FenvAccess || !stmts[3].FenvAccess || !stmts[4].FenvAccess {
		t.Fatalf("incorrect nested modes: %#v", stmts)
	}
	if unit.Declarations[1].Definition.Statements[0].FenvAccess || !unit.Declarations[2].Definition.Statements[0].FenvAccess {
		t.Fatal("file scope or _Pragma mode not applied")
	}
}

func TestFenvAccessPragmaPlacementAndValidation(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{"int f(void) { int x;\n#pragma STDC FENV_ACCESS ON\n return 0; }", "must precede"},
		{"#pragma STDC FENV_ACCESS MAYBE\n", "invalid STDC pragma"},
	} {
		tokens, err := PreprocessSource(tc.source + "\n")
		if err == nil {
			_, err = ParseIntTranslationUnit(tokens)
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: got %v, want %q", tc.source, err, tc.want)
		}
	}
}

func TestFenvRoundPragmaScope(t *testing.T) {
	source := `
#pragma STDC FENV_ROUND FE_DOWNWARD
int f(void) {
 double x = 1.0;
 for (double y = 0.0; y < 1.0; y++) { _Pragma("STDC FENV_ROUND FE_UPWARD") y = 1.0; }
 { _Pragma("STDC FENV_ROUND FE_TOWARDZERO") x = 2.0; }
 x = 3.0;
 return 0;
}
_Pragma("STDC FENV_ROUND FE_DYNAMIC")
int g(void) { return 0; }
#define ROUND(x) _Pragma(#x)
ROUND(STDC FENV_ROUND FE_TONEAREST)
int h(void) { return 0; }
`
	tokens, err := PreprocessSource(source)
	if err != nil {
		t.Fatal(err)
	}
	unit, err := ParseIntTranslationUnit(tokens)
	if err != nil {
		t.Fatal(err)
	}
	if unit.Declarations[0].Definition.FenvRound != FenvDown || unit.Declarations[1].Definition.FenvRound != FenvDynamic || unit.Declarations[2].Definition.FenvRound != fenvNearest {
		t.Fatal("incorrect function entry rounding")
	}
	stmts := unit.Declarations[0].Definition.Statements
	if len(stmts) != 5 || stmts[0].FenvRound != FenvDown || stmts[1].FenvRound != FenvDown || stmts[1].Statements[0].FenvRound != FenvDown || stmts[1].ThenBranch.Statements[0].FenvRound != FenvUp || stmts[2].FenvRound != FenvDown || stmts[2].Statements[0].FenvRound != FenvTowardZero || stmts[3].FenvRound != FenvDown || stmts[4].FenvRound != FenvDown {
		t.Fatalf("incorrect nested rounding modes: %#v", stmts)
	}
}

func TestFenvRoundPragmaValidation(t *testing.T) {
	for _, tc := range []struct{ source, want string }{
		{"int f(void) { int x;\n#pragma STDC FENV_ROUND FE_UPWARD\n return 0; }", "must precede"},
		{"#pragma STDC FENV_ROUND ON\n", "invalid STDC pragma"},
		{"#pragma STDC FENV_ROUND FE_TONEARESTFROMZERO\n", "unsupported STDC pragma"},
		{"#pragma STDC FENV_DEC_ROUND FE_UP\n", "invalid STDC pragma"},
	} {
		tokens, err := PreprocessSource(tc.source + "\n")
		if err == nil {
			_, err = ParseIntTranslationUnit(tokens)
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: got %v, want %q", tc.source, err, tc.want)
		}
	}
}

func TestFenvRoundInitializerMetadata(t *testing.T) {
	source := `
#pragma STDC FENV_ROUND FE_UPWARD
float scalar = 1.0 / 3.0;
float vector[] = { 1.0 / 3.0, 2.0 / 3.0 };
`
	tokens, err := PreprocessSource(source)
	if err != nil {
		t.Fatal(err)
	}
	unit, err := ParseIntTranslationUnit(tokens)
	if err != nil {
		t.Fatal(err)
	}
	if unit.Objects[0].Initializer.fenvRound != FenvUp {
		t.Fatal("scalar initializer rounding lost")
	}
	for _, element := range unit.Objects[1].ArrayInit {
		if element.Expr != nil && element.Expr.fenvRound != FenvUp {
			t.Fatal("aggregate initializer rounding lost")
		}
	}
}
