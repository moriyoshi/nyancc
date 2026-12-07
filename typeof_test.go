package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestTypeofTypeSpecifier(t *testing.T) {
	source := `
typedef const int Matrix[2][3];
const int value = 7;
typeof(value) read_only = 9;
typeof_unqual(Matrix) matrix;
typeof(const unsigned long) count = 3;
enum Octet : unsigned char { ONE = 1 };
typeof(ONE) narrow = ONE;
static_assert(sizeof(matrix) == sizeof(int) * 6);
static_assert(_Generic(narrow, unsigned char: true, default: false));
static_assert(sizeof(typeof("nyancc")) == 7);
static_assert(sizeof(typeof((1, 2L))) == sizeof(long));
static_assert(sizeof(typeof(typeof(int))) == sizeof(int));
int increment(int);
typeof(increment) increment;
int increment(int x) { return x + 1; }
typeof(&increment) increment_pointer = increment;
int f(int a[2]) {
    typeof(a) p = a;
    typeof_unqual(value) writable = count;
    matrix[1][2] = ++writable;
    return increment_pointer(*p + matrix[1][2]);
}
`
	if _, err := parseUnitTest(t, source); err != nil {
		t.Fatal(err)
	}
	for _, source := range []string{
		`int f(void) { const int x = 0; typeof(x) y = 0; return ++y; }`,
		`typedef int T; int f(void) { typeof(T name) x = 0; return x; }`,
		`int typeof() x;`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}

func TestTypeofOperandsAreUnevaluated(t *testing.T) {
	requireJITHost(t)
	source := `
extern long unresolved(void);
int entry(void) {
    int state = 0;
    typeof(++state) a = 40;
    typeof(unresolved()) b = 2;
    return state + a + b;
}
`
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		assertProgramResult(t, p, "entry", 42)
	}
}
