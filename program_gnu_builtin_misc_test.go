//go:build linux && (amd64 || arm64)

package nyancc

import (
	"math"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

const gnuMiscSource = `
struct S { char c; int a; short arr[4]; };
typedef __builtin_va_list my_va;

static double d_inf = __builtin_inf();
static float f_huge = __builtin_huge_valf();
static const double d_nan = __builtin_nan("");
static const float f_nans = __builtin_nansf("");
static long off = __builtin_offsetof(struct S, arr[2]);
static int cl = __builtin_clz(8), ct = __builtin_ctzll(1ull << 40), pc = __builtin_popcountl(0xff00ff), fs = __builtin_ffs(0x50), pa = __builtin_parity(7), cr = __builtin_clrsb(-1);
static unsigned bs32 = __builtin_bswap32(0x11223344), bs16 = __builtin_bswap16(0x1122);
static unsigned long bs64 = __builtin_bswap64(0x1122334455667788ul);
static int expected = __builtin_expect(3, 1) + (int)__builtin_expect_with_probability(4, 4, 0.5);
static int cp0 = __builtin_constant_p(5), cp1 = __builtin_constant_p(sizeof(int) * 2), cp2 = __builtin_constant_p(1.5 + 2);
static int tc1 = __builtin_types_compatible_p(int, const int), tc2 = __builtin_types_compatible_p(int, long), tc3 = __builtin_types_compatible_p(int[3], int[]), tc4 = __builtin_types_compatible_p(char *, const char *);
static int choice = __builtin_choose_expr(sizeof(int) == 4, 11, 22);
static unsigned long osz = __builtin_object_size(&off, 0), osz2 = __builtin_object_size(&off, 2);
_Static_assert(__builtin_clz(8) == 28 && __builtin_offsetof(struct S, a) == 4 && __builtin_constant_p(1), "constant");
_Static_assert(__builtin_choose_expr(1, 1, 0) == 1 && __builtin_types_compatible_p(long, long long) == 0, "constant");
_Static_assert(__builtin_bswap16(0x0102) == 0x0201 && __builtin_popcount(0xff) == 8 && __builtin_expect(7, 0) == 7, "constant");
int arr_by_clz[__builtin_clz(1 << 20)];
_Static_assert(sizeof(arr_by_clz) == 11 * sizeof(int), "array bound");
_Static_assert(_Generic(__builtin_choose_expr(0, 1, 2.0), double: 1, default: 0), "choose type");

int statics(int w) {
    switch (w) {
    case 0: return d_inf == __builtin_huge_val() && d_inf > 1e308 && f_huge == __builtin_inff() && f_huge > 1e38f;
    case 1: return d_nan != d_nan && f_nans != f_nans;
    case 2: return (int)off;
    case 3: return cl + ct * 100 + pc * 10000;
    case 4: return fs + pa * 10 + cr * 100;
    case 5: return bs32 == 0x44332211 && bs16 == 0x2211 && bs64 == 0x8877665544332211ul;
    case 6: return expected;
    case 7: return cp0 + cp1 * 10 + cp2 * 100;
    case 8: return tc1 + tc2 * 10 + tc3 * 100 + tc4 * 1000;
    case 9: return choice;
    case 10: return osz == (unsigned long)-1 && osz2 == 0;
    }
    return -1;
}

int expect_value(long x) { return __builtin_expect(x > 3, 1) * 10 + (__builtin_expect(x, 0) == x); }
int expect_once(int n) { int c = 0; long r = __builtin_expect(c++ + n, 1); return (int)r * 10 + c; }
int constant_p_runtime(int n) { return __builtin_constant_p(n) * 10 + __builtin_constant_p(n * 0 + 3); }
int choose_unevaluated(int n) { int c = 0; int r = __builtin_choose_expr(1, n, c++); return r * 10 + c; }
int sum(int n, ...) {
    my_va ap, ap2;
    __builtin_va_start(ap, n);
    __builtin_va_copy(ap2, ap);
    int s = 0;
    for (int i = 0; i < n; i++) s += __builtin_va_arg(ap, int);
    for (int i = 0; i < n; i++) s += 100 * __builtin_va_arg(ap2, int);
    __builtin_va_end(ap2);
    __builtin_va_end(ap);
    return s;
}
int variadic(int n) { return sum(3, n, n + 1, n + 2); }
int switch_unreachable(int x) {
    switch (x) {
    case 1: return 10;
    case 2: return 20;
    default: __builtin_unreachable();
    }
}
int hints(int *p) {
    int *q = __builtin_assume_aligned(p, 16);
    __builtin_prefetch(q);
    __builtin_prefetch(q, 1, 3);
    return q == p;
}
int prefetch_once(int n) { int *p = &n; int i = 0; __builtin_prefetch(p + i++); return i; }
int classify(double x, int w) {
    switch (w) {
    case 0: return __builtin_isnan(x);
    case 1: return __builtin_isinf(x);
    case 2: return __builtin_isfinite(x);
    case 3: return __builtin_isnormal(x);
    case 4: return __builtin_signbit(x);
    case 5: return __builtin_isinf_sign(x);
    case 6: return __builtin_fpclassify(0, 1, 4, 3, 2, x);
    }
    return -9;
}
int classify_f(float x, int w) {
    switch (w) {
    case 0: return __builtin_isnan(x);
    case 1: return __builtin_isinf(x);
    case 2: return __builtin_isfinite(x);
    case 3: return __builtin_isnormal(x);
    case 4: return __builtin_signbitf(x);
    case 6: return __builtin_fpclassify(0, 1, 4, 3, 2, x);
    }
    return -9;
}
int compare(double a, double b, int w) {
    switch (w) {
    case 0: return __builtin_isgreater(a, b);
    case 1: return __builtin_isgreaterequal(a, b);
    case 2: return __builtin_isless(a, b);
    case 3: return __builtin_islessequal(a, b);
    case 4: return __builtin_islessgreater(a, b);
    case 5: return __builtin_isunordered(a, b);
    }
    return -9;
}
int classify_once(double x) { int n = 0; return __builtin_isnan(x + n++) * 10 + n; }
int library(int n) {
    char buf[16];
    __builtin_memset(buf, 'a' + n, 8);
    buf[8] = 0;
    char copy[16];
    __builtin_memcpy(copy, buf, 9);
    return (int)__builtin_strlen(copy) * 100 + (__builtin_memcmp(buf, copy, 9) == 0) * 10 + (__builtin_strcmp(buf, "aaaaaaaa") != 0);
}
int math_library(int n) { return __builtin_abs(-n); }
int classify_bits(unsigned long b, int w) { union { unsigned long u; double d; } x = { b }; return classify(x.d, w); }
int classify_f_bits(unsigned int b, int w) { union { unsigned int u; float d; } x = { b }; return classify_f(x.d, w); }
int compare_bits(unsigned long a, unsigned long b, int w) { union { unsigned long u; double d; } x = { a }, y = { b }; return compare(x.d, y.d, w); }
int classify_once_bits(unsigned long b) { union { unsigned long u; double d; } x = { b }; return classify_once(x.d); }
`

// The frame queries need a C-ABI function: a goroutine stack moves.
func TestGNUBuiltinFrames(t *testing.T) {
	requireJITHost(t)
	p := compileGNU(t, `int frames(int n) {
    void *a = __builtin_frame_address(0), *r = __builtin_return_address(0);
    return a != 0 && r != 0 && __builtin_frame_address(1) == 0;
}
`, abi.C)
	assertProgramResult(t, p, "frames", 1, 0)
	_, err := CompileProgramWithSymbols([]TranslationUnit{{Source: "void *f(void) { return __builtin_frame_address(0); }", Options: SourceOptions{IncludeFS: StandardHeaders(), GNU: true}}}, compile.TargetSpec{}, abi.Go, NativeSymbols{})
	if err == nil || !strings.Contains(err.Error(), "FrameAddress") {
		t.Fatalf("Go ABI: err = %v", err)
	}
}

func TestGNUBuiltinMisc(t *testing.T) {
	requireJITHost(t)
	for _, fl := range gnuFlavors {
		t.Run(fl.name, func(t *testing.T) {
			p := compileGNU(t, gnuMiscSource, fl.flavor)
			want := []int32{1, 1, 12, 28 + 40*100 + 16*10000, 5 + 1*10 + 31*100, 1, 3 + 4, 1 + 10 + 100, 1 + 0 + 100 + 0, 11, 1}
			for w, v := range want {
				assertProgramResult(t, p, "statics", v, uintptr(w))
			}
			assertProgramResult(t, p, "expect_value", 11, 5)
			assertProgramResult(t, p, "expect_value", 1, 2)
			assertProgramResult(t, p, "expect_once", 3*10+1, 3)
			assertProgramResult(t, p, "constant_p_runtime", 0, 7)
			assertProgramResult(t, p, "choose_unevaluated", 70, 7)
			assertProgramResult(t, p, "variadic", (4+5+6)+100*(4+5+6), 4)
			assertProgramResult(t, p, "switch_unreachable", 20, 2)
			assertProgramResult(t, p, "prefetch_once", 1, 0)
			assertProgramResult(t, p, "classify_once_bits", 1, 0)
			assertProgramResult(t, p, "library", 8*100+10, 0)
			assertProgramResult(t, p, "library", 8*100+10+1, 1)
			assertProgramResult(t, p, "math_library", 5, 5)
			values := []float64{0, math.Copysign(0, -1), 1.5, -2.25, 1e-310, -1e-310, 1e308, math.Inf(1), math.Inf(-1), math.NaN()}
			for _, v := range values {
				bitsOf := math.Float64bits(v)
				isnan, isinf := math.IsNaN(v), math.IsInf(v, 0)
				sub := v != 0 && math.Abs(v) < 2.2250738585072014e-308 && !isnan
				b2i := func(b bool) int32 {
					if b {
						return 1
					}
					return 0
				}
				class := int32(4)
				switch {
				case isnan:
					class = 0
				case isinf:
					class = 1
				case v == 0:
					class = 2
				case sub:
					class = 3
				}
				sign := int32(0)
				if bitsOf>>63 != 0 {
					sign = 1
				}
				infSign := int32(0)
				if math.IsInf(v, 1) {
					infSign = 1
				} else if math.IsInf(v, -1) {
					infSign = -1
				}
				// compare: ordered pairs against 1.5.
				wants := []int32{b2i(isnan), b2i(isinf), b2i(!isnan && !isinf), b2i(!isnan && !isinf && !sub && v != 0), sign, infSign, class}
				for w, x := range wants {
					got, err := callFloat(p, "classify", bitsOf, w)
					if err != nil {
						t.Fatal(err)
					}
					if int32(got) != x {
						t.Fatalf("classify(%v, %d) = %d, want %d", v, w, int32(got), x)
					}
				}
			}
		})
	}
}

// callFloat calls a function taking a double and an int through a wrapper
// that rebuilds the double from its bits.
func callFloat(p *Program, name string, bitsOf uint64, w int) (uintptr, error) {
	return p.Call(name+"_bits", uintptr(bitsOf), uintptr(w))
}

func TestGNUBuiltinFloatForms(t *testing.T) {
	requireJITHost(t)
	nan := math.Float64bits(math.NaN())
	for _, fl := range gnuFlavors {
		t.Run(fl.name, func(t *testing.T) {
			p := compileGNU(t, gnuMiscSource, fl.flavor)
			one, two := math.Float64bits(1), math.Float64bits(2)
			for _, tc := range []struct {
				a, b uint64
				w    int
				want int32
			}{
				{two, one, 0, 1}, {one, one, 0, 0}, {one, one, 1, 1}, {one, two, 1, 0}, {one, two, 2, 1}, {two, two, 2, 0},
				{two, two, 3, 1}, {two, one, 3, 0}, {one, two, 4, 1}, {one, one, 4, 0}, {one, one, 5, 0}, {nan, one, 5, 1},
				{nan, one, 0, 0}, {one, nan, 2, 0}, {nan, nan, 4, 0}, {nan, one, 1, 0}, {nan, one, 3, 0}, {one, nan, 5, 1},
			} {
				assertProgramResult(t, p, "compare_bits", tc.want, uintptr(tc.a), uintptr(tc.b), uintptr(tc.w))
			}
			for _, v := range []float32{0, float32(math.Copysign(0, -1)), 1.5, -2.25, 1e-40, -1e-40, 3e38, float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN())} {
				b := math.Float32bits(v)
				isnan, isinf := v != v, math.IsInf(float64(v), 0)
				sub := v != 0 && math.Abs(float64(v)) < 1.17549435e-38 && !isnan
				class := int32(4)
				switch {
				case isnan:
					class = 0
				case isinf:
					class = 1
				case v == 0:
					class = 2
				case sub:
					class = 3
				}
				sign := int32(b >> 31)
				finite := int32(0)
				if !isnan && !isinf {
					finite = 1
				}
				normal := int32(0)
				if finite == 1 && !sub && v != 0 {
					normal = 1
				}
				b2i := func(b bool) int32 {
					if b {
						return 1
					}
					return 0
				}
				for w, want := range map[int]int32{0: b2i(isnan), 1: b2i(isinf), 2: finite, 3: normal, 4: sign, 6: class} {
					assertProgramResult(t, p, "classify_f_bits", want, uintptr(b), uintptr(w))
				}
			}
		})
	}
}

func TestGNUBuiltinStrictRejection(t *testing.T) {
	requireJITHost(t)
	cases := []struct{ name, source string }{
		{"__builtin_expect", "long f(long x) { return __builtin_expect(x, 1); }"},
		{"__builtin_clz", "int f(unsigned x) { return __builtin_clz(x); }"},
		{"__builtin_bswap32", "unsigned f(unsigned x) { return __builtin_bswap32(x); }"},
		{"__builtin_add_overflow", "int f(int a, int b) { int r; return __builtin_add_overflow(a, b, &r); }"},
		{"__builtin_constant_p", "int f(int a) { return __builtin_constant_p(a); }"},
		{"__builtin_offsetof", "struct S { int a; }; unsigned long f(void) { return __builtin_offsetof(struct S, a); }"},
		{"__builtin_va_list", "typedef __builtin_va_list v;"},
		{"__builtin_inf", "double f(void) { return __builtin_inf(); }"},
		{"__builtin_isnan", "int f(double a) { return __builtin_isnan(a); }"},
		{"__builtin_memcpy", "void f(char *a, char *b) { __builtin_memcpy(a, b, 1); }"},
		{"__atomic_load_n", "int f(int *p) { return __atomic_load_n(p, 5); }"},
		{"__atomic_fetch_add", "int f(int *p) { return __atomic_fetch_add(p, 1, 5); }"},
		{"__sync_fetch_and_add", "int f(int *p) { return __sync_fetch_and_add(p, 1); }"},
		{"__sync_synchronize", "void f(void) { __sync_synchronize(); }"},
		{"__ATOMIC_SEQ_CST", "int f(int *p) { return __ATOMIC_SEQ_CST; }"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CompileProgram([]TranslationUnit{{Source: tc.source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
			if err == nil || !strings.Contains(err.Error(), tc.name) && !strings.Contains(err.Error(), "expected") {
				t.Fatalf("strict C23: err = %v", err)
			}
		})
	}
	// __has_builtin answers by mode.
	const probe = `
#if __has_builtin(__builtin_expect) || __has_builtin(__atomic_load_n) || __has_builtin(__sync_synchronize) || __has_builtin(__builtin_alloca)
int has = 1;
#else
int has = 0;
#endif
int f(void) { return has; }
`
	for _, gnu := range []bool{false, true} {
		p, err := CompileProgram([]TranslationUnit{{Source: probe, Options: SourceOptions{IncludeFS: StandardHeaders(), GNU: gnu}}}, compile.TargetSpec{}, abi.C)
		if err != nil {
			t.Fatal(err)
		}
		want := int32(0)
		if gnu {
			want = 1
		}
		assertProgramResult(t, p, "f", want)
		p.Close()
	}
}

func TestGNUBuiltinHasBuiltin(t *testing.T) {
	requireJITHost(t)
	var source strings.Builder
	yes := []string{"__builtin_expect", "__builtin_clzll", "__builtin_popcountl", "__builtin_bswap64", "__builtin_add_overflow",
		"__builtin_smulll_overflow", "__builtin_va_start", "__builtin_isnan", "__builtin_memcpy", "__builtin_types_compatible_p",
		"__builtin_offsetof", "__atomic_compare_exchange_n", "__atomic_nand_fetch", "__sync_val_compare_and_swap", "__builtin_inf",
		"__builtin_unreachable", "__builtin_trap", "__builtin_constant_p"}
	no := []string{"__builtin_nosuch", "__builtin_ia32_pause", "__atomic_nosuch", "__sync_nosuch", "__builtin_clzg"}
	source.WriteString("int f(int w) { switch (w) {\n")
	for i, n := range yes {
		source.WriteString("#if __has_builtin(" + n + ")\ncase " + strconv.Itoa(i) + ": return 1;\n#endif\n")
	}
	source.WriteString("}\nreturn 0; }\nint g(int w) {\n")
	for _, n := range no {
		source.WriteString("#if __has_builtin(" + n + ")\nreturn 1;\n#endif\n")
	}
	source.WriteString("return 0; }\n")
	p := compileGNU(t, source.String(), abi.C)
	assertProgramResult(t, p, "g", 0, 0)
	// every positive case is present in the switch
	for i := range yes {
		assertProgramResult(t, p, "f", 1, uintptr(i))
	}
}

func TestGNUBuiltinAtomicOperations(t *testing.T) {
	requireJITHost(t)
	const source = `
#define CHECK(n, cond) if (!(cond)) return n
int widths(int dummy) {
    signed char c = 120; unsigned char uc = 250; short s = 1; unsigned short us = 65535; int i = 7; unsigned u = 0xfffffff0u; long l = 100; unsigned long ul = 5;
    CHECK(1, __atomic_fetch_add(&c, 10, __ATOMIC_SEQ_CST) == 120 && c == -126);
    CHECK(2, __atomic_add_fetch(&uc, 10, __ATOMIC_SEQ_CST) == 4 && uc == 4);
    CHECK(3, __atomic_sub_fetch(&s, 3, __ATOMIC_ACQ_REL) == -2 && s == -2);
    CHECK(4, __atomic_fetch_sub(&us, 1, __ATOMIC_RELAXED) == 65535 && us == 65534);
    CHECK(5, __atomic_and_fetch(&i, 3, __ATOMIC_SEQ_CST) == 3 && i == 3);
    CHECK(6, __atomic_or_fetch(&i, 12, __ATOMIC_SEQ_CST) == 15 && __atomic_xor_fetch(&i, 5, __ATOMIC_SEQ_CST) == 10);
    CHECK(7, __atomic_fetch_and(&i, 6, __ATOMIC_SEQ_CST) == 10 && i == 2);
    CHECK(8, __atomic_fetch_or(&i, 9, __ATOMIC_SEQ_CST) == 2 && __atomic_fetch_xor(&i, 3, __ATOMIC_SEQ_CST) == 11 && i == 8);
    CHECK(9, __atomic_nand_fetch(&i, 12, __ATOMIC_SEQ_CST) == -9 && i == -9);
    CHECK(10, __atomic_fetch_nand(&i, 6, __ATOMIC_SEQ_CST) == -9 && i == ~(-9 & 6));
    CHECK(11, __atomic_add_fetch(&u, 0x20, __ATOMIC_SEQ_CST) == 0x10 && u == 0x10);
    CHECK(12, __atomic_fetch_add(&l, -200, __ATOMIC_SEQ_CST) == 100 && l == -100);
    CHECK(13, __atomic_sub_fetch(&ul, 6, __ATOMIC_SEQ_CST) == (unsigned long)-1);
    CHECK(14, __atomic_exchange_n(&l, 55, __ATOMIC_SEQ_CST) == -100 && __atomic_load_n(&l, __ATOMIC_ACQUIRE) == 55);
    CHECK(15, __atomic_exchange_n(&c, 3, __ATOMIC_SEQ_CST) == -126 && __atomic_load_n(&c, __ATOMIC_SEQ_CST) == 3);
    __atomic_store_n(&us, 777, __ATOMIC_RELEASE);
    CHECK(16, us == 777 && __atomic_load_n(&us, __ATOMIC_RELAXED) == 777);
    __atomic_store_n(&s, -5, __ATOMIC_SEQ_CST);
    CHECK(17, __atomic_load_n(&s, __ATOMIC_SEQ_CST) == -5);
    return 0;
}
int compare(int dummy) {
    long l = 77; long expected = 77;
    CHECK(1, __atomic_compare_exchange_n(&l, &expected, 99, 0, __ATOMIC_SEQ_CST, __ATOMIC_SEQ_CST) && l == 99 && expected == 77);
    expected = 5;
    CHECK(2, !__atomic_compare_exchange_n(&l, &expected, 100, 1, __ATOMIC_SEQ_CST, __ATOMIC_RELAXED) && l == 99 && expected == 99);
    unsigned char b = 200; unsigned char be = 200;
    CHECK(3, __atomic_compare_exchange_n(&b, &be, 201, 1, 5, 5) && b == 201);
    short s = -3; short se = -4;
    CHECK(4, !__atomic_compare_exchange_n(&s, &se, 1, 0, 5, 5) && se == -3 && s == -3);
    struct { int a, b; } v = {1, 2}, w = {3, 4}, e = {1, 2};
    CHECK(5, __atomic_compare_exchange(&v, &e, &w, 0, 5, 5) && v.a == 3 && v.b == 4);
    e.a = 9;
    CHECK(6, !__atomic_compare_exchange(&v, &e, &w, 0, 5, 5) && e.a == 3 && e.b == 4);
    int n = 0; int x = 1; int xe = 1;
    CHECK(7, __atomic_compare_exchange_n(&x, &xe, (n++, 2), 0, 5, 5) && x == 2 && n == 1);
    return 0;
}
int pointers(int dummy) {
    int cells[4] = {1, 2, 3, 4};
    int *p = cells; int *q;
    char *cp = (char *)cells;
    __atomic_store_n(&p, cells + 2, __ATOMIC_SEQ_CST);
    CHECK(1, *p == 3 && __atomic_load_n(&p, __ATOMIC_SEQ_CST) == cells + 2);
    q = __atomic_exchange_n(&p, cells + 1, __ATOMIC_SEQ_CST);
    CHECK(2, q == cells + 2 && p == cells + 1);
    char *old = __atomic_fetch_add(&cp, 4, __ATOMIC_SEQ_CST);
    CHECK(3, old == (char *)cells && cp == (char *)(cells + 1));
    int *pe = cells + 1;
    CHECK(4, __atomic_compare_exchange_n(&p, &pe, cells, 0, 5, 5) && p == cells);
    CHECK(5, __sync_bool_compare_and_swap(&p, cells, cells + 3) && p == cells + 3);
    CHECK(6, __sync_val_compare_and_swap(&p, cells + 3, cells + 2) == cells + 3 && p == cells + 2);
    CHECK(7, __sync_lock_test_and_set(&p, cells) == cells + 2 && p == cells);
    return 0;
}
int generic(int dummy) {
    struct { int a, b; } x = {5, 6}, y = {7, 8}, z;
    __atomic_exchange(&x, &y, &z, __ATOMIC_SEQ_CST);
    CHECK(1, x.a == 7 && z.a == 5 && z.b == 6 && y.a == 7);
    __atomic_load(&x, &z, __ATOMIC_SEQ_CST);
    CHECK(2, z.a == 7 && z.b == 8);
    y.a = 1; y.b = 2;
    __atomic_store(&x, &y, __ATOMIC_SEQ_CST);
    CHECK(3, x.a == 1 && x.b == 2);
    float f = 1.5f, g = 2.5f, h;
    __atomic_exchange(&f, &g, &h, 5);
    CHECK(4, f == 2.5f && h == 1.5f);
    double d = 3.0, e;
    __atomic_load(&d, &e, 5);
    CHECK(5, e == 3.0);
    return 0;
}
int flags(int dummy) {
    _Bool f = 0; unsigned char byte = 0;
    CHECK(1, !__atomic_test_and_set(&f, __ATOMIC_SEQ_CST) && f);
    CHECK(2, __atomic_test_and_set(&f, __ATOMIC_ACQUIRE));
    __atomic_clear(&f, __ATOMIC_RELEASE);
    CHECK(3, !f);
    CHECK(4, !__atomic_test_and_set(&byte, 5) && byte == 1);
    __atomic_thread_fence(__ATOMIC_SEQ_CST); __atomic_thread_fence(__ATOMIC_ACQUIRE); __atomic_signal_fence(__ATOMIC_SEQ_CST);
    CHECK(5, __atomic_always_lock_free(1, 0) && __atomic_always_lock_free(sizeof(long), 0) && !__atomic_always_lock_free(16, 0) && !__atomic_is_lock_free(3, 0));
    static_assert(__atomic_always_lock_free(4, 0) == 1);
    return 0;
}
int sync_ops(int dummy) {
    int v = 10; unsigned char b = 255; long l = 1; short s = 5;
    CHECK(1, __sync_fetch_and_add(&v, 5) == 10 && __sync_add_and_fetch(&v, 5) == 20);
    CHECK(2, __sync_fetch_and_sub(&v, 2) == 20 && __sync_sub_and_fetch(&v, 2) == 16);
    CHECK(3, __sync_fetch_and_or(&v, 3) == 16 && __sync_or_and_fetch(&v, 4) == 23);
    CHECK(4, __sync_fetch_and_and(&v, 6) == 23 && __sync_and_and_fetch(&v, 3) == 2);
    CHECK(5, __sync_fetch_and_xor(&v, 7) == 2 && __sync_xor_and_fetch(&v, 1) == 4);
    CHECK(6, __sync_fetch_and_nand(&v, 6) == 4 && v == ~(4 & 6) && __sync_nand_and_fetch(&v, 3) == ~(~(4 & 6) & 3));
    CHECK(7, __sync_fetch_and_add(&b, 1) == 255 && b == 0);
    CHECK(8, __sync_bool_compare_and_swap(&l, 1, 2) && !__sync_bool_compare_and_swap(&l, 1, 3) && l == 2);
    CHECK(9, __sync_val_compare_and_swap(&s, 5, 6) == 5 && __sync_val_compare_and_swap(&s, 5, 7) == 6 && s == 6);
    CHECK(10, __sync_lock_test_and_set(&v, 9) == ~(~(4 & 6) & 3) && v == 9);
    __sync_lock_release(&v);
    CHECK(11, v == 0);
    __sync_synchronize();
    int n = 0, k = 1;
    __sync_fetch_and_add(&k, n++);
    CHECK(12, n == 1 && k == 1);
    return 0;
}
int once(int dummy) {
    int a[3] = {0, 0, 0}; int i = 0;
    __atomic_fetch_add(&a[i++], 5, __ATOMIC_SEQ_CST);
    __atomic_store_n(&a[i++], 6, __ATOMIC_SEQ_CST);
    __atomic_exchange_n(&a[i++], 7, __ATOMIC_SEQ_CST);
    return i * 1000 + a[0] * 100 + a[1] * 10 + a[2];
}
`
	for _, fl := range gnuFlavors {
		t.Run(fl.name, func(t *testing.T) {
			p := compileGNU(t, source, fl.flavor)
			for _, name := range []string{"widths", "compare", "pointers", "generic", "flags", "sync_ops"} {
				got, err := p.Call(name, 0)
				if err != nil || got != 0 {
					t.Fatalf("%s: failing check %d, %v", name, int32(got), err)
				}
			}
			assertProgramResult(t, p, "once", 3567, 0)
		})
	}
}

// TestGNUBuiltinAtomicThreads runs the read-modify-write forms from several
// goroutines: lost updates would change the totals.
func TestGNUBuiltinAtomicThreads(t *testing.T) {
	requireJITHost(t)
	const source = `
static int total32; static long total64; static short total16; static unsigned char total8;
static int cas_total; static long nand_flip;
void add_fetch(int n) { for (int i = 0; i < n; i++) { __atomic_fetch_add(&total32, 1, __ATOMIC_RELAXED); __atomic_add_fetch(&total64, 2, __ATOMIC_SEQ_CST); __sync_fetch_and_add(&total16, 3); __atomic_fetch_add(&total8, 1, 5); } }
void cas(int n) { for (int i = 0; i < n; i++) { int old = __atomic_load_n(&cas_total, 0); while (!__atomic_compare_exchange_n(&cas_total, &old, old + 1, 1, 5, 0)) ; } }
void sync_cas(int n) { for (int i = 0; i < n; i++) { int old; do old = cas_total; while (!__sync_bool_compare_and_swap(&cas_total, old, old + 1)); } }
void nand(int n) { for (int i = 0; i < n; i++) __atomic_fetch_nand(&nand_flip, -1, 5); }
int read32(void) { return total32; } long read64(void) { return total64; } int read16(void) { return total16; } int read8(void) { return total8; }
int read_cas(void) { return cas_total; } long read_nand(void) { return nand_flip; }
`
	const threads, steps = 4, 4000
	for _, fl := range gnuFlavors {
		t.Run(fl.name, func(t *testing.T) {
			p := compileGNU(t, source, fl.flavor)
			run := func(name string) {
				start := make(chan struct{})
				var wg sync.WaitGroup
				for i := 0; i < threads; i++ {
					wg.Go(func() {
						<-start
						if _, err := p.Call(name, steps); err != nil {
							t.Error(err)
						}
					})
				}
				close(start)
				wg.Wait()
			}
			run("add_fetch")
			run("cas")
			run("sync_cas")
			run("nand")
			get := func(name string) uintptr {
				v, err := p.Call(name)
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			const n = threads * steps
			if got := get("read32"); int32(got) != n {
				t.Fatalf("fetch_add 32: %d, want %d", int32(got), n)
			}
			if got := get("read64"); got != 2*n {
				t.Fatalf("add_fetch 64: %d, want %d", got, 2*n)
			}
			want16 := uint16(3 * n)
			if got := get("read16"); uint16(got) != want16 {
				t.Fatalf("sync fetch_and_add 16: %d, want %d", uint16(got), want16)
			}
			if got := get("read8"); uint8(got) != uint8(n&0xff) {
				t.Fatalf("fetch_add 8: %d, want %d", uint8(got), n&0xff)
			}
			if got := get("read_cas"); int32(got) != 2*n {
				t.Fatalf("compare_exchange: %d, want %d", int32(got), 2*n)
			}
			// Each nand with all ones flips every bit: an even number of
			// flips leaves the initial 0.
			if got := get("read_nand"); got != 0 {
				t.Fatalf("fetch_nand: %#x, want 0", got)
			}
		})
	}
}

// TestGNUBuiltinAmd64Objects compiles every built-in for the amd64 target
// (object output only; the amd64 run tests are exercised elsewhere).
func TestGNUBuiltinAmd64Objects(t *testing.T) {
	requireJITHost(t)
	sources := map[string]string{"misc": gnuMiscSource}
	for name, source := range sources {
		for _, arch := range []string{"amd64", "arm64"} {
			t.Run(name+"/"+arch, func(t *testing.T) {
				_, err := EmitObject(TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders(), GNU: true, Hosted: true}}, compile.TargetSpec{Architecture: arch}, abi.C)
				if err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}
