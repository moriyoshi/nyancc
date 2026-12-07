package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestUnnamedDefinitionParameters(t *testing.T) {
	requireJITHost(t)
	const source = `
int f(int, int value, int) { return value; }
int g(int, int, int) { return 5; }
int entry(void) { return f(1, 37, 3) + g(4, 5, 6); }
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "entry", 42)
		p.Close()
	}
}

func TestFunctionDefinitionRequiresFunctionDeclarator(t *testing.T) {
	if _, err := parseUnitTest(t, `typedef int F(void); F f; int f(void) { return 1; } F *factory(void) { return 0; }`); err != nil {
		t.Fatalf("rejected valid declarations: %v", err)
	}
	if _, err := parseUnitTest(t, `typedef int F(void); F f { return 1; }`); err == nil {
		t.Fatal("accepted function definition with function type supplied only by a typedef")
	}
}

func TestFunctionDefinitionsRequireSeparateDeclarations(t *testing.T) {
	if _, err := parseUnitTest(t, `int value, f(void), g(void); int f(void) { return value; }`); err != nil {
		t.Fatalf("rejected declaration of an object and two prototypes: %v", err)
	}
	for _, source := range []string{
		`int value, f(void) { return 42; }`,
		`int first(void), f(void) { return 42; }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}
