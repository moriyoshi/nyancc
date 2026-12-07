//go:build linux && (amd64 || arm64)

package nyancc

import (
	"fmt"
	"math/big"
	"math/bits"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// GNU compiler built-ins (docs/IMPLEMENTATION_DEFINED.md, "GNU built-ins").
// No test assumes the signedness of plain char: the results are ints and the
// operands have explicit types.

func gnuBuiltinSymbols(t *testing.T) NativeSymbols {
	t.Helper()
	return NativeSymbols{Functions: libcSymbols(t, "memset", "memcpy", "memcmp", "strlen", "strcmp", "abort", "free", "malloc", "abs")}
}

func compileGNU(t *testing.T, source string, flavor abi.Flavor) *Program {
	t.Helper()
	p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders(), GNU: true, Hosted: true}}}, compile.TargetSpec{}, flavor, gnuBuiltinSymbols(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

var gnuFlavors = []struct {
	name   string
	flavor abi.Flavor
}{{"C", abi.C}, {"Go", abi.Go}}

func foldBits(op string, v uint64, width int) int {
	v &= 1<<width - 1
	switch op {
	case "clz":
		return width - bits.Len64(v)
	case "ctz":
		if v == 0 {
			return width
		}
		return bits.TrailingZeros64(v)
	case "popcount":
		return bits.OnesCount64(v)
	case "parity":
		return bits.OnesCount64(v) & 1
	case "ffs":
		if v == 0 {
			return 0
		}
		return bits.TrailingZeros64(v) + 1
	}
	// clrsb
	if v>>(width-1)&1 != 0 {
		v = ^v & (1<<width - 1)
	}
	return width - bits.Len64(v) - 1
}

func TestGNUBuiltinBitOperations(t *testing.T) {
	requireJITHost(t)
	var source strings.Builder
	type form struct {
		suffix string
		width  int
		sType  string
		uType  string
	}
	forms := []form{{"", 32, "int", "unsigned"}, {"l", 64, "long", "unsigned long"}, {"ll", 64, "long long", "unsigned long long"}}
	ops := []string{"clz", "ctz", "popcount", "parity", "ffs", "clrsb"}
	for _, f := range forms {
		for _, op := range ops {
			typ := f.uType
			if op == "ffs" || op == "clrsb" {
				typ = f.sType
			}
			fmt.Fprintf(&source, "int %s_%d%s(%s x) { return __builtin_%s%s(x); }\n", op, f.width, f.suffix, typ, op, f.suffix)
		}
	}
	source.WriteString(`
int bswap16(unsigned long x) { return __builtin_bswap16(x); }
int bswap32_hi(unsigned long x) { return (int)(__builtin_bswap32(x) >> 16); }
int bswap32_lo(unsigned long x) { return (int)(__builtin_bswap32(x) & 0xffff); }
int bswap64_w(unsigned long x, unsigned long w) { return (int)((__builtin_bswap64(x) >> (w * 16)) & 0xffff); }
int once(unsigned long x) { unsigned n = 0; int r = __builtin_popcount(n++ + x); return r * 10 + (int)n; }
`)
	inputs := []uint64{0, 1, 2, 3, 0x80, 0xff, 0x8000, 0x7fffffff, 0x80000000, 0xffffffff, 0x12345678, 0xdeadbeef,
		0x100000000, 0x7fffffffffffffff, 0x8000000000000000, 0xffffffffffffffff, 0x0123456789abcdef, 0xffffffffffffff80}
	for _, fl := range gnuFlavors {
		t.Run(fl.name, func(t *testing.T) {
			p := compileGNU(t, source.String(), fl.flavor)
			for _, f := range forms {
				for _, op := range ops {
					name := fmt.Sprintf("%s_%d%s", op, f.width, f.suffix)
					for _, x := range inputs {
						v := x & (1<<f.width - 1)
						if f.width == 64 {
							v = x
						}
						want := foldBits(op, v, f.width)
						assertProgramResult(t, p, name, int32(want), uintptr(x))
					}
				}
			}
			for _, x := range inputs {
				v16 := uint16(x)
				assertProgramResult(t, p, "bswap16", int32(bits.ReverseBytes16(v16)), uintptr(x))
				v32 := bits.ReverseBytes32(uint32(x))
				assertProgramResult(t, p, "bswap32_hi", int32(v32>>16), uintptr(x))
				assertProgramResult(t, p, "bswap32_lo", int32(v32&0xffff), uintptr(x))
				v64 := bits.ReverseBytes64(x)
				for w := uint64(0); w < 4; w++ {
					assertProgramResult(t, p, "bswap64_w", int32(v64>>(w*16)&0xffff), uintptr(x), uintptr(w))
				}
			}
			// The argument is evaluated once.
			assertProgramResult(t, p, "once", int32(bits.OnesCount32(5)*10+1), 5)
		})
	}
}

// checkedCases lists (a type, b type, result type) of the generic overflow
// built-ins.
func TestGNUBuiltinOverflow(t *testing.T) {
	requireJITHost(t)
	type kind struct {
		name   string
		width  int
		signed bool
	}
	i8 := kind{"signed char", 8, true}
	u8 := kind{"unsigned char", 8, false}
	i16 := kind{"short", 16, true}
	i32 := kind{"int", 32, true}
	u32 := kind{"unsigned int", 32, false}
	i64 := kind{"long", 64, true}
	u64 := kind{"unsigned long", 64, false}
	u16 := kind{"unsigned short", 16, false}
	cases := [][3]kind{
		{i32, i32, i32}, {u32, u32, u32}, {i64, i64, i64}, {u64, u64, u64}, {i64, u64, i64}, {u64, i64, u64},
		{i32, i32, i8}, {u32, i32, u8}, {i16, u8, i16}, {u64, u64, i64}, {i8, i8, u16}, {i32, u32, i64},
	}
	var source strings.Builder
	for i, c := range cases {
		for _, op := range []string{"add", "sub", "mul"} {
			fmt.Fprintf(&source, `
unsigned long long r_%[1]s_%[2]d(%[3]s a, %[4]s b) { %[5]s r; __builtin_%[1]s_overflow(a, b, &r); return (unsigned long long)r; }
int o_%[1]s_%[2]d(%[3]s a, %[4]s b) { %[5]s r; return __builtin_%[1]s_overflow(a, b, &r); }
`, op, i, c[0].name, c[1].name, c[2].name)
			fmt.Fprintf(&source, "int p_%[1]s_%[2]d(%[3]s a, %[4]s b) { return __builtin_%[1]s_overflow_p(a, b, (%[5]s)0); }\n", op, i, c[0].name, c[1].name, c[2].name)
		}
	}
	source.WriteString(`
int typed(long a, long b) {
    int i; unsigned u; long l; unsigned long ul; long long ll; unsigned long long ull;
    int r = __builtin_sadd_overflow((int)a, (int)b, &i) * 1 + __builtin_uadd_overflow((unsigned)a, (unsigned)b, &u) * 2 +
        __builtin_saddl_overflow(a, b, &l) * 4 + __builtin_usubl_overflow(a, b, &ul) * 8 +
        __builtin_smulll_overflow(a, b, &ll) * 16 + __builtin_umulll_overflow(a, b, &ull) * 32;
    return r;
}
int once(int n) { int calls = 0; int r; int o = __builtin_add_overflow(calls++, n, &r); return o * 100 + calls * 10 + r; }
`)
	values := []int64{0, 1, -1, 2, 127, 128, 255, 256, -128, -129, 32767, 65535, 1 << 31, -(1 << 31), 1<<31 - 1, 1<<32 - 1, 1 << 32,
		1<<63 - 1, -1 << 63, 1 << 62}
	norm := func(k kind, v *big.Int) *big.Int {
		m := new(big.Int).Lsh(big.NewInt(1), uint(k.width))
		r := new(big.Int).Mod(v, m)
		if k.signed && r.Cmp(new(big.Int).Rsh(m, 1)) >= 0 {
			r.Sub(r, m)
		}
		return r
	}
	word := func(v *big.Int) uintptr {
		if v.IsInt64() {
			return uintptr(uint64(v.Int64()))
		}
		return uintptr(v.Uint64())
	}
	two64 := new(big.Int).Lsh(big.NewInt(1), 64)
	for _, fl := range gnuFlavors {
		t.Run(fl.name, func(t *testing.T) {
			p := compileGNU(t, source.String(), fl.flavor)
			for i, c := range cases {
				for _, op := range []string{"add", "sub", "mul"} {
					for _, x := range values {
						for _, y := range values {
							a, b := norm(c[0], big.NewInt(x)), norm(c[1], big.NewInt(y))
							exact := new(big.Int)
							switch op {
							case "add":
								exact.Add(a, b)
							case "sub":
								exact.Sub(a, b)
							default:
								exact.Mul(a, b)
							}
							stored := norm(c[2], exact)
							over := int32(0)
							if stored.Cmp(exact) != 0 {
								over = 1
							}
							want := new(big.Int).Mod(stored, two64).Uint64()
							name := fmt.Sprintf("%s_%d", op, i)
							args := []uintptr{word(a), word(b)}
							assertProgramResult(t, p, "o_"+name, over, args...)
							assertProgramResult(t, p, "p_"+name, over, args...)
							got, err := p.Call("r_"+name, args...)
							if err != nil {
								t.Fatal(err)
							}
							if uint64(got) != want {
								t.Fatalf("r_%s(%v, %v) = %#x, want %#x (%s %s %s)", name, a, b, uint64(got), want, c[0].name, op, c[1].name)
							}
						}
					}
				}
			}
			assertProgramResult(t, p, "typed", 0, 2, 1)
			// 1<<62 added to itself overflows the int and unsigned forms but
			// not the 64-bit ones; the product overflows everything.
			assertProgramResult(t, p, "typed", 16|32, 1<<62, 4)
			assertProgramResult(t, p, "once", 10+5, 5)
		})
	}
}
