package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestConstexprComplexIntegerCasts(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	const source = `
constexpr double _Complex z = (double _Complex)7.5;
constexpr long double _Complex wide = (long double _Complex)-3.5L;
constexpr double _Complex imaginary = __nyancc_cmplx(0.0, 3.0);
struct S { double _Complex z; };
constexpr struct S s = {(double _Complex)4.5};
static_assert((int)z == 7);
static_assert((int)(constexpr double _Complex){2.0} == 2);
static_assert((int)wide == -3 && (int)s.z == 4);
static_assert((bool)imaginary && !(bool)(constexpr double _Complex){0.0});
int entry(void) { return (int)z; }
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
			assertProgramResult(t, p, "entry", 7)
		})
	}
}

func TestConstexprComplexIntegerCastRequiresImmediateConstant(t *testing.T) {
	for _, expression := range []string{
		"(int)(z + z)",
		"(int)(-z)",
		"(int)(double _Complex)1.0",
	} {
		source := "constexpr double _Complex z = (double _Complex)1.0; static_assert(" + expression + ");\n"
		if _, err := translateIntUnit(TranslationUnit{Source: source}); err == nil || !strings.Contains(err.Error(), "integer constant expression") {
			t.Errorf("%s got %v, want integer constant expression diagnostic", expression, err)
		}
	}
}
