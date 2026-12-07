package frontend

import (
	"strings"
	"testing"
)

func parseFunctionTest(t *testing.T, source string) (*IntFunction, error) {
	t.Helper()
	tokens, err := LexSource(source + "\n")
	if err != nil {
		t.Fatal(err)
	}
	return ParseIntFunction(tokens)
}

func TestIntFunctionTypesAndPrecedence(t *testing.T) {
	f, err := parseFunctionTest(t, "unsigned long f(unsigned char x, long y) { return ~x + y * 3U; }")
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "f" || f.Result != TargetULong || len(f.Params) != 2 {
		t.Fatalf("unexpected function: %#v", f)
	}
	e := f.Body
	if e.Op != "+" || e.Typ != TargetLong || e.Left.Op != "~" || e.Left.Typ != TargetIntType ||
		e.Left.Left.Op != "parameter" || e.Left.Left.Parameter != 0 ||
		e.Right.Op != "*" || e.Right.Typ != TargetLong || e.Right.Left.Parameter != 1 ||
		e.Right.Right.Op != "literal" || e.Right.Right.Literal != 3 || e.Right.Right.Typ != TargetUInt {
		t.Fatalf("unexpected expression tree: %#v", e)
	}
}

func TestIntFunctionParenthesesAndAssociativity(t *testing.T) {
	f, err := parseFunctionTest(t, "int f(void) { return (8 - 3 - 1) * 2; }")
	if err != nil {
		t.Fatal(err)
	}
	e := f.Body
	if e.Op != "*" || e.Left.Op != "-" || e.Left.Left.Op != "-" {
		t.Fatalf("unexpected associativity: %#v", e)
	}
}

func TestIntFunctionCharAndDiagnostics(t *testing.T) {
	f, err := parseFunctionTest(t, "char f(char x, signed char y) { return x + y; }")
	if err != nil {
		t.Fatal(err)
	}
	plainChar := TargetPlainChar(HostTarget())
	if f.Result != plainChar || f.Params[0].Typ != plainChar || f.Params[1].Typ != targetSChar ||
		f.Body.Typ != TargetIntType {
		t.Fatalf("unexpected char types: %#v", f)
	}
	_, err = parseFunctionTest(t, "int f(void) {\n return missing;\n}")
	if err == nil || !strings.HasPrefix(err.Error(), "2:9:") {
		t.Fatalf("expected identifier position, got %v", err)
	}
	_, err = parseFunctionTest(t, "int _BitInt(void) { return 0; }")
	if err == nil {
		t.Fatal("accepted C23 keyword as function name")
	}
}
