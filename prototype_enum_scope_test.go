package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestPrototypeEnumeratorScope(t *testing.T) {
	for _, source := range []string{
		`typedef int A; void f(enum E { A } x); A y;`,
		`int A; void f(enum E { A } x);`,
		`void f(void) { int A; void g(enum E { A } x); }`,
	} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("rejected %q: %v", source, err)
		}
	}
	for _, source := range []string{
		`void f(int A, enum E { A } x);`,
		`void f(enum E { A } A);`,
		`void f(enum E { A } x, int A);`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}

func TestFunctionDefinitionParameterScope(t *testing.T) {
	requireJITHost(t)
	const source = `
typedef int Amount;
enum { Step = 1 };

static int Scope(enum Number : int { Amount = 40, Step = 2 } input) {
    enum Number step = Step;
    static_assert(Amount == 40);
    { int Amount = 3; step += Amount - 3; }
    return input + step;
}

static int Complete(struct Payload *p) {
    struct Payload { int value; };
    struct Payload value = {42};
    p = &value;
    return p->value;
}

static int (*Select(enum Choice { Selected = 42 } choice))(enum Callback { Nested = 1 }) {
    typedef int Nested;
    static_assert(Selected == 42 && sizeof(Nested) == sizeof(int));
    return nullptr;
}

typedef int Selected;
struct Payload { long different; };
extern "Go" int Entry(void) {
    Amount a = 39 + Step;
    Selected s = 42;
    return Scope(a) == s && Complete(nullptr) == s && Select(s) == nullptr ? s : 0;
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "Entry", 42)
		})
	}
}

func TestFunctionDefinitionParameterScopeConflicts(t *testing.T) {
	for _, source := range []string{
		`void f(enum E { A } value) { int A; }`,
		`void f(enum E { A } value) { typedef int A; }`,
		`void f(struct S *value) { union S { int x; }; }`,
		`int f(int (*callback)(enum Inner { Hidden })) { return Hidden; }`,
		`int f(enum E { A } value); int g(void) { return A; }`,
		`int f(enum E { A } value) { return A; } int g(void) { return A; }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}
