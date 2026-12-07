package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestDiscardedInternalReferencesRequireDefinition(t *testing.T) {
	skipOnILP32Host(t)
	for _, tc := range []struct{ name, source string }{
		{"overridden file initializer", `static int missing(void);
static int (*f[1])(void) = {[0] = missing, [0] = 0};`},
		{"overridden block initializer", `static int missing(void);
int f(void) { int a[1] = {[0] = missing(), [0] = 42}; return a[0]; }`},
		{"prototype array bound", `static int missing(void); void f(int a[missing()]);`},
		{"selected association", `static int missing(void);
static int (*f[1])(void) = {[0] = _Generic(0, default: 0, int: missing), [0] = 0};`},
		{"selected default association", `static int missing(void);
static int (*f[1])(void) = {[0] = _Generic(0, default: missing, long: 0), [0] = 0};`},
		{"runtime sizeof operand", `static void *missing(void);
unsigned long f(int n) { typedef int Row[n]; return sizeof *(Row *)missing(); }`},
		{"variably modified typeof operand", `static void *missing(void);
unsigned long f(int n) { typedef int Row[n]; typeof((Row *)missing()) p = 0; return sizeof *p; }`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sources := []TranslationUnit{
				{Source: tc.source + "\n"},
				{Source: "int missing(void) { return 42; }\n"},
			}
			if _, err := EmitObjectUnits(sources, compile.TargetSpec{Architecture: "arm64"}, abi.C); err == nil || !strings.Contains(err.Error(), `undefined function "missing"`) {
				t.Fatalf("got %v, want undefined internal function", err)
			}
		})
	}
}

func TestInternalReferenceExemptions(t *testing.T) {
	requireJITHost(t)
	const source = `
static int missing(void);
static void *missing_pointer(void);
static int defined_later(void);
static int (*table[2])(void) = {[0] = defined_later, [0] = 0, [1] = _Generic(0, default: missing, int: 0)};

int entry(int n) {
    typedef int Row[n];
    typedef typeof(_Generic(0, int: 0, default: (Row *)missing_pointer())) ordinary;
    typeof(missing()) value = 42;
    alignas(int[missing()]) char aligned = 0;
    static_assert(sizeof(missing()) == sizeof(int));
    static_assert(sizeof((int (*)[missing()])0) == sizeof(void *));
    static_assert(alignof(int[missing()]) == alignof(int));
    static_assert(_Generic(missing(), int: 1, default: 0));
    return table[0] == 0 && table[1] == 0 && !aligned && sizeof(ordinary) == sizeof(int) ? value : 0;
}

static int defined_later(void) { return 1; }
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
			assertProgramResult(t, p, "entry", 42, 3)
		})
	}
}
