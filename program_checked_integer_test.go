package nyancc

import (
	"encoding/binary"
	"fmt"
	"math/big"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

type checkedTestType struct {
	name   string
	width  int
	signed bool
}

func (typ checkedTestType) integer(bits uint64) *big.Int {
	bits &= frontend.IntMask(typ.width)
	n := new(big.Int).SetUint64(bits)
	if typ.signed && bits>>(typ.width-1) != 0 {
		n.Sub(n, new(big.Int).Lsh(big.NewInt(1), uint(typ.width)))
	}
	return n
}

func TestCompileCheckedIntegerArithmetic(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	i8 := checkedTestType{"signed char", 8, true}
	u8 := checkedTestType{"unsigned char", 8, false}
	i16 := checkedTestType{"short", 16, true}
	u16 := checkedTestType{"unsigned short", 16, false}
	i32 := checkedTestType{"int", 32, true}
	u32 := checkedTestType{"unsigned int", 32, false}
	i64 := checkedTestType{"long long", 64, true}
	u64 := checkedTestType{"unsigned long long", 64, false}
	cases := [][3]checkedTestType{
		{i64, i64, i64}, {u64, u64, u64}, {i64, u64, i64}, {u64, i64, u64},
		{u64, u64, i64}, {i64, i64, u64}, {i64, u64, i8}, {u64, i32, u8},
		{i32, u32, i16}, {u16, i8, u16}, {i32, i32, i64}, {i16, u8, i32},
	}
	var source strings.Builder
	source.WriteString(`
#include <stdckdint.h>
#include <limits.h>
static_assert(__STDC_VERSION_STDCKDINT_H__ == 202311L);
struct Result { unsigned long long bits; unsigned long long overflow; };

int once(void) {
    volatile int out[2] = {0, 0};
    volatile int *next = out;
    int a = INT_MAX, b = 1;
    bool of = ckd_add(next++, a, b++);
    static_assert(_Generic(ckd_add(next, a, b), bool: 1, default: 0));
    return of && next == out + 1 && b == 2 && out[0] == INT_MIN && out[1] == 0;
}
`)
	for i, types := range cases {
		fmt.Fprintf(&source, `
struct Result check_%d(%s a, %s b, int op) {
    %s result;
    bool overflow;
    if (op == 0) overflow = ckd_add(&result, a, b);
    else if (op == 1) overflow = ckd_sub(&result, a, b);
    else overflow = ckd_mul(&result, a, b);
    return (struct Result) {(unsigned long long)result, overflow};
}
`, i, types[0].name, types[1].name, types[2].name)
	}
	tests := []struct{ a, b uint64 }{
		{0, 0}, {1, 1}, {0, 1}, {1, 0}, {1, ^uint64(0)}, {^uint64(0), 1}, {1 << 63, 1},
		{1 << 63, ^uint64(0)}, {^uint64(0), 1 << 63}, {^uint64(0), ^uint64(0)},
		{1<<63 - 1, 1}, {1<<63 - 1, 1<<63 - 1}, {1 << 63, 1 << 63}, {1 << 32, 1 << 32},
		{127, 1}, {128, 1}, {255, 1}, {32767, 1}, {65535, 1},
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 12 {
		tests = append(tests, struct{ a, b uint64 }{rng.Uint64(), rng.Uint64()})
	}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source.String(), Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "once", 1)
			for i, types := range cases {
				name := fmt.Sprintf("check_%d", i)
				for _, sample := range tests {
					x, y := types[0].integer(sample.a), types[1].integer(sample.b)
					for op, math := range []*big.Int{new(big.Int).Add(x, y), new(big.Int).Sub(x, y), new(big.Int).Mul(x, y)} {
						bits := new(big.Int).Mod(math, new(big.Int).Lsh(big.NewInt(1), uint(types[2].width)))
						wrapped := types[2].integer(bits.Uint64())
						wantBits := new(big.Int).Mod(wrapped, new(big.Int).Lsh(big.NewInt(1), 64)).Uint64()
						wantOverflow := uint64(0)
						if math.Cmp(wrapped) != 0 {
							wantOverflow = 1
						}
						var output [16]byte
						_, err := p.CallWithRecords(name, output[:], []RecordCallArgument{{Word: uintptr(sample.a)}, {Word: uintptr(sample.b)}, {Word: uintptr(op)}})
						if err != nil {
							t.Fatal(err)
						}
						gotBits, gotOverflow := binary.LittleEndian.Uint64(output[:]), binary.LittleEndian.Uint64(output[8:])
						if gotBits != wantBits || gotOverflow != wantOverflow {
							t.Fatalf("%s(%s, %s, op %d) = (%#x, %d), want (%#x, %d)", name, x, y, op, gotBits, gotOverflow, wantBits, wantOverflow)
						}
					}
				}
			}
		})
	}
}

func TestCheckedIntegerArithmeticConstraints(t *testing.T) {
	for _, stmt := range []string{
		`char out; ckd_add(&out, 1, 2);`,
		`int out; char operand = 1; ckd_add(&out, operand, 2);`,
		`int out; ckd_sub(&out, true, 0);`,
		`int out; ckd_mul(&out, (unsigned _BitInt(8))1, 2);`,
		`int out; enum E { a = 1 } operand = a; ckd_add(&out, operand, 2);`,
		`const int out = 0; ckd_mul(&out, 1, 2);`,
		`float out; ckd_mul(&out, 1, 2);`,
		`int out; ckd_add(out, 1, 2);`,
	} {
		unit := TranslationUnit{Source: "#include <stdckdint.h>\nvoid f(void) { " + stmt + " }\n", Options: SourceOptions{IncludeFS: StandardHeaders()}}
		if _, err := translateIntUnit(unit); err == nil || !strings.Contains(err.Error(), "checked arithmetic") {
			t.Errorf("%s: got %v, want checked arithmetic diagnostic", stmt, err)
		}
	}
}

func TestCheckedIntegerAtomicDestination(t *testing.T) {
	const source = `
#include <stdckdint.h>
bool add(_Atomic(int) *result, int a, int b) { return ckd_add(result, a, b); }
`
	for _, arch := range []string{"arm64", "amd64"} {
		t.Run(arch, func(t *testing.T) {
			lowered, err := lowerIntProgram(source, SourceOptions{IncludeFS: StandardHeaders()}, arch)
			if err != nil {
				t.Fatal(err)
			}
			for _, instruction := range lowered.program.Clone().Instructions {
				if instruction.Op == ir.OpAtomicStore && instruction.Bits == 32 {
					return
				}
			}
			t.Fatal("checked arithmetic did not store atomically")
		})
	}
}
