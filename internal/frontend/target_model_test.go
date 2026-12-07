package frontend

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

// parseFor preprocesses and parses src for one architecture (no headers).
func parseFor(arch, src string) (*IntTranslationUnit, error) {
	target := TargetFor(arch)
	tokens, err := PreprocessSourceForTarget(src, SourceOptions{Hosted: false, GNU: true}, target)
	if err != nil {
		return nil, err
	}
	return ParseIntTranslationUnitWarn(tokens, target, false, true, func(string) {})
}

// scalarValues evaluates each C expression (of integer type) of exprs on arch
// through an initializer of a file-scope object.
func scalarValues(t *testing.T, arch string, exprs []string) []uint64 {
	t.Helper()
	var b strings.Builder
	for i, e := range exprs {
		fmt.Fprintf(&b, "unsigned long long v%d = (%s);\n", i, e)
	}
	unit, err := parseFor(arch, b.String())
	if err != nil {
		t.Fatalf("%s: %v\n%s", arch, err, b.String())
	}
	out := make([]uint64, len(exprs))
	for _, o := range unit.Objects {
		var i int
		fmt.Sscanf(o.Name, "v%d", &i)
		if o.Initializer == nil || o.Initializer.Op != "literal" {
			t.Fatalf("%s: %s is not a constant: %+v", arch, exprs[i], o.Initializer)
		}
		out[i] = o.Initializer.Literal
	}
	return out
}

var lp64Sizes = map[string][2]uint64{
	"_Bool": {1, 1}, "char": {1, 1}, "signed char": {1, 1}, "unsigned char": {1, 1},
	"short": {2, 2}, "unsigned short": {2, 2}, "int": {4, 4}, "unsigned": {4, 4},
	"long": {8, 8}, "unsigned long": {8, 8}, "long long": {8, 8}, "unsigned long long": {8, 8},
	"float": {4, 4}, "double": {8, 8}, "void *": {8, 8}, "void (*)(void)": {8, 8},
	"__SIZE_TYPE__": {8, 8}, "__PTRDIFF_TYPE__": {8, 8}, "__INTMAX_TYPE__": {8, 8}, "__INTPTR_TYPE__": {8, 8},
	"__WCHAR_TYPE__": {4, 4}, "float _Complex": {8, 4}, "double _Complex": {16, 8},
	"_BitInt(7)": {1, 1}, "_BitInt(17)": {4, 4},
}

// i386Sizes are the System V i386 psABI sizes and alignments (gcc -m32):
// long and pointers are 32 bits; long long and double have size 8 but are
// 4-byte aligned; long double is the 12-byte x87 type with 4-byte alignment.
var i386Overrides = map[string][2]uint64{
	"long": {4, 4}, "unsigned long": {4, 4}, "void *": {4, 4}, "void (*)(void)": {4, 4},
	"long long": {8, 4}, "unsigned long long": {8, 4}, "double": {8, 4},
	"__SIZE_TYPE__": {4, 4}, "__PTRDIFF_TYPE__": {4, 4}, "__INTMAX_TYPE__": {8, 4}, "__INTPTR_TYPE__": {4, 4},
	"double _Complex": {16, 4},
	"long double":     {12, 4}, "long double _Complex": {24, 4},
}

func TestScalarSizesPerTarget(t *testing.T) {
	for _, arch := range allTargets {
		t.Run(arch, func(t *testing.T) {
			want := map[string][2]uint64{}
			for k, v := range lp64Sizes {
				want[k] = v
			}
			switch arch {
			case "386":
				for k, v := range i386Overrides {
					want[k] = v
				}
			case "amd64", "arm64":
				want["long double"] = [2]uint64{16, 16}
				want["long double _Complex"] = [2]uint64{32, 16}
			}
			var names []string
			for k := range want {
				names = append(names, k)
			}
			sort.Strings(names)
			var exprs []string
			for _, n := range names {
				exprs = append(exprs, "sizeof(%s)", "_Alignof(%s)")
				i := len(exprs)
				exprs[i-2] = strings.Replace(exprs[i-2], "%s", n, 1)
				exprs[i-1] = strings.Replace(exprs[i-1], "%s", n, 1)
			}
			values := scalarValues(t, arch, exprs)
			for i, n := range names {
				got := [2]uint64{values[2*i], values[2*i+1]}
				if got != want[n] {
					t.Errorf("%s: sizeof, alignof %s = %v, want %v", arch, n, got, want[n])
				}
			}
		})
	}
}

func TestTargetData(t *testing.T) {
	type row struct {
		ld                      LongDoubleFormat
		ldSize, ldAlign         int
		charUnsigned, wcharUns  bool
		pointer, long, longlong int
		size, ptrdiff, intmax   ScalarKind
		va                      VaListLayout
		int128, bitfields       bool
		unnamedAligns           bool
	}
	rows := map[string]row{
		"amd64":   {LongDoubleX87, 16, 16, false, false, 8, 8, 8, ScalarLong, ScalarLong, ScalarLong, VaListSysVAMD64, true, true, false},
		"arm64":   {LongDoubleBinary128, 16, 16, true, true, 8, 8, 8, ScalarLong, ScalarLong, ScalarLong, VaListAAPCS64, true, true, true},
		"386":     {LongDoubleX87, 12, 4, false, false, 4, 4, 8, ScalarInt, ScalarInt, ScalarLongLong, VaListPointer, false, true, false},
		"riscv64": {LongDoubleNone, 0, 0, true, false, 8, 8, 8, ScalarLong, ScalarLong, ScalarLong, VaListNone, false, false, false},
		"loong64": {LongDoubleNone, 0, 0, false, false, 8, 8, 8, ScalarLong, ScalarLong, ScalarLong, VaListNone, false, false, false},
		"ppc64le": {LongDoubleNone, 0, 0, true, false, 8, 8, 8, ScalarLong, ScalarLong, ScalarLong, VaListNone, false, false, false},
	}
	for _, arch := range allTargets {
		w, tg := rows[arch], TargetFor(arch)
		got := row{tg.LongDouble, tg.Sizeof(ScalarLongDouble), tg.Alignof(ScalarLongDouble), tg.PlainCharUnsigned, tg.WCharUnsigned,
			tg.Sizeof(ScalarPointer), tg.Sizeof(ScalarLong), tg.Sizeof(ScalarLongLong), tg.SizeKind, tg.PtrdiffKind, tg.IntMaxKind,
			tg.VaList, tg.Int128, tg.BitFields, tg.UnnamedBitFieldAligns}
		if got != w {
			t.Errorf("%s: %+v, want %+v", arch, got, w)
		}
		if tg.Endian != LittleEndian || tg.MaxAlign != 16 || tg.AtomicLockFree != 8 {
			t.Errorf("%s: endian %d, max align %d, lock-free %d", arch, tg.Endian, tg.MaxAlign, tg.AtomicLockFree)
		}
		if tg.ILP32() != (arch == "386") {
			t.Errorf("%s: ILP32() = %v", arch, tg.ILP32())
		}
		// The data and the types built from it agree.
		for _, c := range []struct {
			typ  CType
			kind ScalarKind
		}{{tg.Long(), ScalarLong}, {tg.LongLong(), ScalarLongLong}, {tg.Double(), ScalarDouble}, {tg.PointerTo(TargetVoid), ScalarPointer}, {tg.SizeType(), tg.SizeKind}} {
			if c.typ.Size() != tg.Sizeof(c.kind) || c.typ.Align() != tg.Alignof(c.kind) {
				t.Errorf("%s: %s is %d/%d, the table says %d/%d", arch, c.typ.Name, c.typ.Size(), c.typ.Align(), tg.Sizeof(c.kind), tg.Alignof(c.kind))
			}
		}
		if tg.HasLongDouble() {
			ld := LongDoubleType(tg)
			if ld.Size() != w.ldSize || ld.Align() != w.ldAlign {
				t.Errorf("%s: long double is %d/%d", arch, ld.Size(), ld.Align())
			}
		}
	}
}

func TestCharSignednessPerTarget(t *testing.T) {
	for _, arch := range allTargets {
		src := `
#if '\xff' < 0
unsigned long csigned = 1;
#else
unsigned long csigned = 0;
#endif
#if L'\xffffffff' < 0
unsigned long wsigned = 1;
#else
unsigned long wsigned = 0;
#endif
`
		unit, err := parseFor(arch, src)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]uint64{}
		for _, o := range unit.Objects {
			got[o.Name] = o.Initializer.Literal
		}
		tg := TargetFor(arch)
		if (got["csigned"] == 0) != tg.PlainCharUnsigned || (got["wsigned"] == 0) != tg.WCharUnsigned {
			t.Errorf("%s: char signed %d, wchar signed %d, target %+v", arch, got["csigned"], got["wsigned"], tg)
		}
	}
}

// layoutProbe is the same record set for every target that has bit-fields.
const layoutProbe = `
struct A { char c; long long x; };
struct B { char c; double d; };
struct C { char c; long double l; };
struct D { char a; int b : 3; int c : 30; };
struct E { char a; short b : 9; short c : 9; };
struct F { unsigned a : 3; unsigned : 0; unsigned b : 3; };
struct G { char a; void *p; };
struct H { char a; _Complex double z; };
#pragma pack(push, 1)
struct P1 { char a; int b; long long c; };
#pragma pack(pop)
#pragma pack(push, 2)
struct P2 { char a; int b; double c; void *p; };
#pragma pack(pop)
union U { char c; long long x; double d; void *p; };
struct V { char a; _Alignas(16) char b; };
struct W { int a; char flex[]; };
struct X { _Bool a : 1; _Bool b : 1; char c; };
struct Y { unsigned long long a : 33; char c; };
`

// layoutWant: size, align and "name@offset:shift" of every member. 386 is
// hand-derived from the i386 psABI; the others come from the x86-64 and
// AAPCS64 layouts that the gcc comparison fuzzers already pin down.
var layoutWant = map[string]map[string]string{
	"amd64": {
		"A": "16/8 c@0 x@8", "B": "16/8 c@0 d@8", "C": "32/16 c@0 l@16", "D": "8/4 a@0 b@1:0 c@4:0",
		"E": "6/2 a@0 b@2:0 c@4:0", "F": "8/4 a@0:0 @0:0 b@4:0", "G": "16/8 a@0 p@8", "H": "24/8 a@0 z@8",
		"P1": "13/1 a@0 b@1 c@5", "P2": "22/2 a@0 b@2 c@6 p@14", "U": "8/8 c@0 x@0 d@0 p@0", "V": "32/16 a@0 b@16",
		"W": "4/4 a@0 flex@4", "X": "2/1 a@0:0 b@0:1 c@1", "Y": "8/8 a@0:0 c@5",
	},
	"386": {
		"A": "12/4 c@0 x@4", "B": "12/4 c@0 d@4", "C": "16/4 c@0 l@4", "D": "8/4 a@0 b@1:0 c@4:0",
		"E": "6/2 a@0 b@2:0 c@4:0", "F": "8/4 a@0:0 @0:0 b@4:0", "G": "8/4 a@0 p@4", "H": "20/4 a@0 z@4",
		"P1": "13/1 a@0 b@1 c@5", "P2": "18/2 a@0 b@2 c@6 p@14", "U": "8/4 c@0 x@0 d@0 p@0", "V": "32/16 a@0 b@16",
		"W": "4/4 a@0 flex@4", "X": "2/1 a@0:0 b@0:1 c@1", "Y": "8/4 a@0:0 c@5",
	},
}

func describeRecords(unit *IntTranslationUnit) map[string]string {
	out := map[string]string{}
	for name, rec := range unit.FileTags {
		s := fmt.Sprintf("%d/%d", rec.Bytes, rec.Alignment)
		for _, f := range rec.Fields {
			if f.Shift != 0 || f.BitField {
				s += fmt.Sprintf(" %s@%d:%d", f.Name, f.Offset, f.Shift)
			} else {
				s += fmt.Sprintf(" %s@%d", f.Name, f.Offset)
			}
		}
		out[name] = s
	}
	return out
}

func TestRecordLayoutPerTarget(t *testing.T) {
	// arm64 differs from amd64 where its ABI does (long double alignment is
	// the same here; unnamed bit-fields raise the alignment, covered below).
	for _, arch := range []string{"amd64", "arm64", "386"} {
		t.Run(arch, func(t *testing.T) {
			unit, err := parseFor(arch, layoutProbe)
			if err != nil {
				t.Fatal(err)
			}
			got := describeRecords(unit)
			want := layoutWant[arch]
			if arch == "arm64" {
				want = layoutWant["amd64"]
			}
			for name, w := range want {
				if got[name] != w {
					t.Errorf("%s struct/union %s = %q, want %q", arch, name, got[name], w)
				}
			}
		})
	}
}

// The three targets without bit-fields and long double reject them with the
// same errors as before the model became data.
func TestUnsupportedFeaturesPerTarget(t *testing.T) {
	for _, arch := range []string{"riscv64", "loong64", "ppc64le"} {
		if _, err := parseFor(arch, "struct S { int a : 3; };"); err == nil || !strings.Contains(err.Error(), "bit-fields are unsupported") {
			t.Errorf("%s: bit-field: %v", arch, err)
		}
		if _, err := parseFor(arch, "long double x;"); err == nil || !strings.Contains(err.Error(), "long double is unsupported") {
			t.Errorf("%s: long double: %v", arch, err)
		}
		if _, err := parseFor(arch, "unsigned long a = sizeof(long) + sizeof(void *);"); err != nil {
			t.Errorf("%s: %v", arch, err)
		}
	}
}

func TestVaListPerTarget(t *testing.T) {
	src := "unsigned long v0 = sizeof(__builtin_va_list), v1 = _Alignof(__builtin_va_list);"
	want := map[string][2]uint64{"amd64": {24, 8}, "arm64": {32, 8}, "386": {4, 4}}
	for arch, w := range want {
		got := scalarValues(t, arch, []string{"sizeof(__builtin_va_list)", "_Alignof(__builtin_va_list)"})
		if got[0] != w[0] || got[1] != w[1] {
			t.Errorf("%s: va_list is %d/%d, want %d/%d", arch, got[0], got[1], w[0], w[1])
		}
	}
	for _, arch := range []string{"riscv64", "loong64", "ppc64le"} {
		if _, err := parseFor(arch, src); err == nil || !strings.Contains(err.Error(), "va_list is unsupported") {
			t.Errorf("%s: %v", arch, err)
		}
	}
}

// 386 is ILP32 in expressions too: constants take the types of 6.4.4.1 with
// 32-bit long, size_t is unsigned int, and the usual arithmetic conversions
// work on the 32-bit rank-4 long.
func TestILP32Expressions(t *testing.T) {
	exprs := []string{
		"sizeof(2147483648)", // too big for int and long: long long
		"sizeof(2147483647)",
		"sizeof(4294967295U)",
		"sizeof(4294967296)",
		"sizeof(0x80000000)",    // unsigned int
		"sizeof(0xFFFFFFFFFFL)", // long long
		"sizeof(sizeof(int))",
		"sizeof((char *)0 - (char *)0)",
		"sizeof(1L + 1U)", // long (32) holds every unsigned int? no: unsigned long
		"sizeof(char[(unsigned long long)(-1L) == 0xFFFFFFFFFFFFFFFFULL ? 1 : 2])",
		"sizeof(char[(unsigned long)0xffffffff + 1 == 0 ? 1 : 2])",
		"sizeof(__builtin_expect(1L, 0))",
		"_Alignof(long long)",
		"sizeof(1 ? 1.0 : 2)",
	}
	got := scalarValues(t, "386", exprs)
	want := []uint64{8, 4, 4, 8, 4, 8, 4, 4, 4, 1, 1, 4, 4, 8}
	for i, e := range exprs {
		if got[i] != want[i] {
			t.Errorf("386: %s = %d, want %d", e, got[i], want[i])
		}
	}
}
