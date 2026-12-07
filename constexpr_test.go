package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestConstexprNonfiniteFloatingValues(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	const source = `
#include <complex.h>
#include <float.h>
#include <math.h>

constexpr double infinity = -INFINITY;
constexpr long double wide_infinity = infinity;
constexpr float narrow_infinity = wide_infinity;
constexpr double quiet = NAN;
constexpr float signal_float = FLT_SNAN;
constexpr double signal_double = DBL_SNAN;
constexpr long double signal_long_double = LDBL_SNAN;
constexpr float _Complex pair = CMPLXF(INFINITY, NAN);
constexpr double _Complex wide_pair = pair;

int entry(void) {
    const unsigned char *sf = (const unsigned char *)&signal_float;
    const unsigned char *sd = (const unsigned char *)&signal_double;
    const unsigned char *sl = (const unsigned char *)&signal_long_double;
#ifdef __NYANCC_LONG_DOUBLE_X87__
    if (sl[0] != 1 || sl[7] != 0x80 || sl[8] != 0xff || sl[9] != 0x7f) return 0;
#else
    if (sl[0] != 1 || sl[13] != 0 || sl[14] != 0xff || sl[15] != 0x7f) return 0;
#endif
    return sf[0] == 1 && sf[2] == 0x80 && sf[3] == 0x7f &&
        sd[0] == 1 && sd[6] == 0xf0 && sd[7] == 0x7f &&
        infinity == -HUGE_VAL && narrow_infinity == -INFINITY &&
        quiet != quiet && creal(wide_pair) == HUGE_VAL && isnan(cimag(wide_pair));
}
`
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 1)
		})
	}
}

func TestConstexprRejectsSignalingNaNTypeChanges(t *testing.T) {
	for _, src := range []string{
		"constexpr double x = FLT_SNAN;",
		"constexpr long double x = DBL_SNAN;",
		"constexpr float x = LDBL_SNAN;",
		"constexpr double _Complex x = FLT_SNAN;",
	} {
		_, err := translateIntUnit(TranslationUnit{
			Source:  "#include <float.h>\n" + src + "\n",
			Options: SourceOptions{IncludeFS: StandardHeaders()},
		})
		if err == nil || !strings.Contains(err.Error(), "initializer changes value") {
			t.Errorf("%s got %v, want a diagnostic for changing signaling NaN type", src, err)
		}
	}
}

func TestConstexprObjects(t *testing.T) {
	requireJITHost(t)
	const source = `
constexpr int width = 3;
constexpr double fp = 2.0;
constexpr auto derived = width + (int)fp;
constexpr char text[] = "ok";
constexpr int table[] = {width, 4, [7] = 9};
static_assert(derived == 5 && sizeof(table) == 8 * sizeof(int));
static_assert(sizeof(text) == 3 && (constexpr int){2} == 2);

struct Inner { int a, b; };
union Choice { int a; long b; };
struct Outer { struct Inner inner; union Choice choice; signed int bits : 3; };
constexpr struct Outer outer = {.inner.b = 4, .choice.b = 21, .bits = -2};
const constexpr struct Inner copied = outer.inner;
constexpr struct Outer overridden = {.choice.b = 41, .choice = {.a = 5}};
static_assert(copied.a == 0 && copied.b == 4 && outer.choice.b == 21 && outer.bits == -2);
static_assert(overridden.choice.a == 5);
static struct Outer runtime_copy = outer;
static struct { struct Inner inner; } nested = {.inner = copied};
static auto auto_copy = copied;

constexpr int *nil = nullptr;
static int *nil_again = nil;
static const int *literal_address = &(static constexpr int){6};

int entry(void) {
    constexpr auto n = width;
    register constexpr unsigned fast = 3;
    static constexpr int *ptr = nil;
    constexpr int same = n;
    constexpr int zero = {};
    constexpr struct Inner automatic = {4, n};
    int values[n] = {3, 6, 9};
    const int *address = &n;
    return address != &same && *address == same && ptr == nil_again &&
        zero == 0 && values[fast - 1] == 9 && automatic.b == 3 &&
        runtime_copy.choice.b == 21 && runtime_copy.bits == -2 &&
        nested.inner.b == 4 && auto_copy.b == 4 && table[7] == 9 &&
        text[1] == 'k' && *literal_address == 6 && (register int){5} == 5;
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
			assertProgramResult(t, p, "entry", 1)
		})
	}
}

func TestConstexprConstraints(t *testing.T) {
	for _, source := range []string{
		`constexpr int x;`,
		`int x; constexpr int y = x;`,
		`const int x = 1; constexpr int y = x;`,
		`constexpr unsigned x = -1;`,
		`constexpr float x = 16777217;`,
		`constexpr int x = 1.0;`,
		`constexpr bool x = 2;`,
		`constexpr volatile int x = 1;`,
		`struct S {volatile int v;}; constexpr struct S s = {1};`,
		`static int x; constexpr int *ptr = &x;`,
		`extern constexpr int x = 1;`,
		`int f(int x) { constexpr int y = x; return y; }`,
		`constexpr int x = 1; int f(void) { constexpr int x = x; return x; }`,
		`int f(void) { constexpr int x = 1; x++; return x; }`,
		`int f(void) { register constexpr int x = 1; return *(&x); }`,
		`union U { int a; unsigned b; }; constexpr union U u = {.b=1}; static_assert(u.a == 1);`,
		`struct S { signed int x : 3; }; constexpr struct S s = {4};`,
	} {
		if _, err := translateIntUnit(TranslationUnit{Source: source + "\n"}); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}

func TestConstexprIntegerInitializerWithLongDouble(t *testing.T) {
	valid := `
constexpr long double wide = 20.5L;
constexpr int from_name = (int)wide;
constexpr int from_literal = (int)22.5L;
constexpr int from_compound = (int)(constexpr long double){42.5L};
constexpr double from_arithmetic = (int)(20.5L + 21.5L);
static_assert(from_name + from_literal == 42 && from_compound == 42);
int entry(void) { return from_arithmetic == from_compound ? from_name + from_literal : 0; }
`
	if _, err := translateIntUnit(TranslationUnit{Source: valid}); err != nil {
		t.Fatalf("valid initializers: %v", err)
	}
	for _, initializer := range []string{
		"(int)(20.5L + 21.5L)",
		"(bool)(20.5L < 21.5L)",
		"1 ? 42 : (int)(20.5L + 21.5L)",
	} {
		source := "constexpr int value = " + initializer + ";\n"
		_, err := translateIntUnit(TranslationUnit{Source: source})
		if err == nil || !strings.Contains(err.Error(), "integer constant expression") {
			t.Errorf("%s got %v, want integer constant expression diagnostic", initializer, err)
		}
	}
	requireJITHost(t)
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: valid}}, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		assertProgramResult(t, p, "entry", 42)
	}
}
