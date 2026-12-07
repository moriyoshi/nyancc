package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestGenericSelectionConstraints(t *testing.T) {
	for _, src := range []string{
		"int f(void) { return _Generic(1, int: 1, signed int: 2); }",
		"int f(void) { return _Generic(1, default: 1, default: 2); }",
		"int f(void) { return _Generic(1, long: 2); }",
		"int f(void) { return _Generic(1, void: 1); }",
		"int f(void) { return _Generic(1, int: 1, long: missing); }",
		"int f(void) { return _Generic(1, int x: 1); }",
	} {
		if _, err := parseFunctionTest(t, src); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

func TestGenericSelectionConversionsAndEvaluation(t *testing.T) {
	requireJITHost(t)
	source := `
 int forty(void) { return 40; }
 static_assert(_Generic(1, int: 1, default: 0));
 static_assert(_Generic(1, int: 2, default: 1/0) == 2);
 int f(void) {
   const int a = 3; int n = 0; int arr[2];
   _Generic(a, int: n, default: n) = 1;
   return _Generic(n++, int: forty, default: forty)()
     + _Generic(arr, int *: 1, default: 9)
     + _Generic(forty, int (*)(void): 0, default: 9) + n;
 }
 `
	program, err := CompileProgram([]TranslationUnit{{Source: source + "\n"}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer program.Close()
	assertProgramResult(t, program, "f", 42)
}
