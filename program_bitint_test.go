package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileBitPreciseIntegers(t *testing.T) {
	requireJITHost(t)
	sources := []TranslationUnit{
		{Source: `
#include <limits.h>
typedef unsigned _BitInt(1) Flag;
typedef unsigned _BitInt(7) U7;
typedef signed _BitInt(9) S9;
typedef unsigned _BitInt(13) U13;
typedef unsigned _BitInt(33) U33;
typedef unsigned _BitInt(BITINT_MAXWIDTH) U64;

static_assert(sizeof(Flag) == 1 && sizeof(S9) == 2 && alignof(U33) == 8);
static_assert((U7)127 + (U7)2 == 1);
static_assert(~(U7)0 == 127 && (S9)-29 / (S9)6 == -4);
static_assert(_Generic(3wb, _BitInt(3): 1, default: 0));
static_assert(_Generic((U33)1 + 2u, U33: 1, default: 0));
static_assert(_Generic((_BitInt(32))0 + 0, int: 1, default: 0));
static_assert(_Generic(+(U7)0, U7: 1, default: 0));
constexpr S9 limit = (S9)-256;
enum Code : unsigned short { code = 4000 };
static_assert((int)limit == -256 && (U13)code == 4000);

struct Fields { unsigned _BitInt(11) first:7; S9 second:4; unsigned char guard; };
static struct Fields fields = {.first=125, .second=-5, .guard=47};
static_assert(_Generic(+fields.first, unsigned _BitInt(11): 1, default: 0));
static S9 negative = -37;
static U7 modular = (U7)126 + 5uwb;

S9 difference(S9, U7);
struct Payload { S9 x; U33 y; };
struct Payload step(struct Payload);

static int arithmetic(S9 left, S9 right, U7 low, U33 wide) {
    U7 update = low;
    U7 old = update++;
    update += 3uwb;
    S9 part[2] = {left, right};
    S9 *p = part;
    *p -= right;
    S9 quotient = left / right;
    S9 remainder = left % right;
    S9 resolve = left < right ? left : right;
    double converted = (double)left;
    S9 narrowed = (S9)(converted + 2.0);
    return old == 127 && update == 3 && low + 2uwb == 1 &&
        low * (U7)3 == 125 && (low << 1) == 126 && ((U7)1 << (U7)4) == 16 &&
        (left >> 1) == -15 && quotient == -4 && remainder == -5 &&
        *p == -35 && resolve == -29 && narrowed == -27 &&
        wide + (U33)3 == 1 && (wide ^ (U33)1) == wide + 1 &&
        (U64)18446744073709551615uwb + (U64)1 == 0 && !(Flag)2 && (Flag)3;
}

static int match(S9 s) {
    switch (s) {
    case -5: return 1;
    case 5: return -1;
    default: return 0;
    }
}

int entry(void) {
    S9 (*call)(S9, U7) = difference;
    struct Payload p = {.x=-19, .y=(U33)8589934590uwb};
    struct Payload out = step(p);
    fields.first += 1;
    fields.second -= 1;
    return arithmetic(-29, 6, 127, 8589934590uwb) &&
        match(-5) == 1 && fields.first == 126 && fields.second == -6 && fields.guard == 47 &&
        call(-200, 17) == -217 && negative == -37 && modular == 3 && out.x == -21 && out.y == 1;
}

int padding(unsigned short bits, S9 input) {
    union {unsigned short raw; S9 value;} slot = {.raw=bits};
    return slot.value == -255 && input == -255;
}
`, Options: SourceOptions{IncludeFS: StandardHeaders()}},
		{Source: `
typedef _BitInt(9) S9;
typedef unsigned _BitInt(7) U7;
typedef unsigned _BitInt(33) U33;
S9 difference(S9 a, U7 b) { return a - b; }
struct Payload { S9 x; U33 y; };
struct Payload step(struct Payload p) { p.x -= 2; p.y += 3; return p; }
`},
	}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram(sources, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 1)
			assertProgramResult(t, p, "padding", 1, 0xa501, 0x0101)
		})
	}
}
