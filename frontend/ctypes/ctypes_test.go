package ctypes_test

import (
	"context"
	"testing"

	"github.com/nyanjit/nyancc/frontend/cparse"
	"github.com/nyanjit/nyancc/frontend/ctypes"
)

func unit(t *testing.T, arch, src string) *cparse.Unit {
	t.Helper()
	target, err := ctypes.TargetFor(arch)
	if err != nil {
		t.Fatal(err)
	}
	u, err := cparse.Parse(context.Background(), "t.c", []byte(src), cparse.Config{Target: target, NoStandardHeaders: true, Standard: cparse.GNU23})
	if err != nil {
		t.Fatal(err)
	}
	if u.HasErrors() {
		t.Fatalf("%v\n%s", u.Diagnostics, src)
	}
	return u
}

func TestSpellingAndKinds(t *testing.T) {
	u := unit(t, "amd64", `
struct S; union U { int a; };
enum E { E0 };
char c; signed char sc; unsigned char uc; short s; unsigned short us; int i; unsigned u; long l; unsigned long ul;
long long ll; unsigned long long ull; bool b; float f; double d; long double ld;
float _Complex cf; double _Complex cd;
_BitInt(12) bi; unsigned _BitInt(40) ubi;
const int *p1; int *const p2; const volatile int *restrict p3;
int arr[3]; int (*pa)[3]; int *ap[3]; int (*fp)(int, char *); void (*fv)(void); int (*vf)(const char *, ...);
int **pp; const char *names[2][4];
struct S *sp; union U uv; enum E ev; _Atomic int at; _Atomic(int *) atp;
void *vp; typeof(nullptr) np;
int vla_user(int n) { int v[n]; return sizeof v; }
`)
	want := []struct {
		name, spelling string
		kind           ctypes.Kind
	}{
		{"c", "char", ctypes.Char}, {"sc", "signed char", ctypes.SChar}, {"uc", "unsigned char", ctypes.UChar},
		{"s", "short", ctypes.Short}, {"us", "unsigned short", ctypes.UShort}, {"i", "int", ctypes.Int}, {"u", "unsigned int", ctypes.UInt},
		{"l", "long", ctypes.Long}, {"ul", "unsigned long", ctypes.ULong}, {"ll", "long long", ctypes.LongLong}, {"ull", "unsigned long long", ctypes.ULongLong},
		{"b", "bool", ctypes.Bool}, {"f", "float", ctypes.Float}, {"d", "double", ctypes.Double}, {"ld", "long double", ctypes.LongDouble},
		{"cf", "float _Complex", ctypes.Complex}, {"cd", "double _Complex", ctypes.Complex},
		{"bi", "_BitInt(12)", ctypes.BitInt}, {"ubi", "unsigned _BitInt(40)", ctypes.BitInt},
		{"p1", "const int *", ctypes.Pointer}, {"p2", "int *const", ctypes.Pointer}, {"p3", "const volatile int *restrict", ctypes.Pointer},
		{"arr", "int [3]", ctypes.Array}, {"pa", "int (*)[3]", ctypes.Pointer}, {"ap", "int *[3]", ctypes.Array},
		{"fp", "int (*)(int, char *)", ctypes.Pointer}, {"fv", "void (*)(void)", ctypes.Pointer}, {"vf", "int (*)(const char *, ...)", ctypes.Pointer},
		{"pp", "int **", ctypes.Pointer}, {"names", "const char *[2][4]", ctypes.Array},
		{"sp", "struct S *", ctypes.Pointer}, {"uv", "union U", ctypes.Union}, {"ev", "enum E", ctypes.Enum},
		{"at", "_Atomic int", ctypes.Int}, {"vp", "void *", ctypes.Pointer}, {"np", "nullptr_t", ctypes.Nullptr},
	}
	for _, w := range want {
		s, ok := u.Lookup(w.name)
		if !ok {
			t.Errorf("%s missing", w.name)
			continue
		}
		if got := s.Type.String(); got != w.spelling {
			t.Errorf("%s: spelled %q, want %q", w.name, got, w.spelling)
		}
		if s.Type.Kind() != w.kind {
			t.Errorf("%s: kind %v, want %v", w.name, s.Type.Kind(), w.kind)
		}
	}
	get := func(name string) ctypes.Type { s, _ := u.Lookup(name); return s.Type }
	if got := get("fp").Declare("callback"); got != "int (*callback)(int, char *)" {
		t.Errorf("Declare: %q", got)
	}
	if q := get("p3").Qualifiers(); q != ctypes.Restrict {
		t.Errorf("p3 qualifiers %v", q)
	}
	if q := get("p3").Elem().Qualifiers(); q != ctypes.Const|ctypes.Volatile {
		t.Errorf("*p3 qualifiers %v", q)
	}
	if q := get("at").Qualifiers(); q&ctypes.Atomic == 0 {
		t.Errorf("atomic: %v", q)
	}
	if n, ok := get("names").Len(); !ok || n != 2 || get("names").Elem().String() != "const char *[4]" {
		t.Errorf("names: %d %v", n, get("names").Elem())
	}
	if get("bi").Bits() != 12 || !get("bi").Signed() || get("ubi").Signed() || get("ubi").Bits() != 40 {
		t.Errorf("bit-precise: %d %d", get("bi").Bits(), get("ubi").Bits())
	}
	if get("cd").Elem().Kind() != ctypes.Double || get("cd").Size() != 16 {
		t.Errorf("complex: %v %d", get("cd").Elem(), get("cd").Size())
	}
	fn, _ := u.Lookup("vla_user")
	if fn.Type.Result().Kind() != ctypes.Int || fn.Type.Params()[0].Name != "n" || fn.Type.Variadic() {
		t.Errorf("vla_user: %v", fn.Type)
	}
	sp := get("sp").Elem()
	if sp.Kind() != ctypes.Struct || sp.Complete() || sp.Tag() != "S" || sp.Size() != 0 || sp.Members() != nil {
		t.Errorf("struct S: %v complete=%v", sp, sp.Complete())
	}
	e := get("ev")
	if e.Underlying().Kind() != ctypes.UInt && e.Underlying().Kind() != ctypes.Int || len(e.Constants()) != 1 {
		t.Errorf("enum: %v", e.Underlying())
	}
	if !ctypes.Compatible(get("i"), get("i")) || ctypes.Compatible(get("i"), get("l")) {
		t.Error("Compatible")
	}
	if (ctypes.Type{}).IsValid() || (ctypes.Type{}).Kind() != ctypes.Invalid || (ctypes.Type{}).String() != "<invalid>" {
		t.Error("zero Type")
	}
}

func TestVLAAndIncomplete(t *testing.T) {
	u := unit(t, "arm64", `
extern int unknown[];
struct F { int n; char tail[]; };
void f(int n) { }
typedef int Vec[];
`)
	s, _ := u.Lookup("unknown")
	if !s.Type.IsIncompleteArray() || s.Type.Size() != 0 {
		t.Errorf("unknown: %v", s.Type)
	}
	if _, ok := s.Type.Len(); ok {
		t.Error("an incomplete array has no length")
	}
	f, _ := u.LookupTag("F")
	if !f.Type.HasFlexibleArray() || f.Type.Members()[1].Type.String() != "char []" || !f.Type.Members()[1].Flexible {
		t.Errorf("F: %v", f.Type.Members())
	}
}

func TestTargetData(t *testing.T) {
	for _, arch := range ctypes.Targets() {
		tg, err := ctypes.TargetFor(arch)
		if err != nil || tg.Arch() != arch || !tg.IsValid() {
			t.Fatalf("%s: %v", arch, err)
		}
		wantPtr := 8
		if arch == "386" {
			wantPtr = 4
		}
		if tg.PointerSize() != wantPtr || tg.Sizeof(ctypes.ScalarInt) != 4 || tg.Alignof(ctypes.ScalarInt) != 4 {
			t.Errorf("%s: pointer %d", arch, tg.PointerSize())
		}
		if tg.BigEndian() || tg.MaxAlign() != 16 || tg.AtomicLockFree() != 8 {
			t.Errorf("%s: endian/maxalign/atomic", arch)
		}
	}
	if _, err := ctypes.TargetFor("mips"); err == nil {
		t.Error("mips accepted")
	}
	if ctypes.Host().Arch() == "" || !ctypes.Host().IsValid() {
		t.Error("Host")
	}
	arm, _ := ctypes.TargetFor("arm64")
	x86, _ := ctypes.TargetFor("amd64")
	i386, _ := ctypes.TargetFor("386")
	if arm.PlainCharSigned() || !x86.PlainCharSigned() || arm.WCharSigned() || !x86.WCharSigned() {
		t.Error("char signedness")
	}
	// psABI defaults: unsigned on arm64, riscv64, ppc64le; signed elsewhere.
	for arch, unsigned := range map[string]bool{"arm64": true, "riscv64": true, "ppc64le": true, "amd64": false, "386": false, "loong64": false} {
		tg, _ := ctypes.TargetFor(arch)
		if tg.PlainCharSigned() == unsigned {
			t.Errorf("%s: PlainCharSigned() = %v", arch, tg.PlainCharSigned())
		}
		if !tg.WithPlainChar(ctypes.CharSigned).PlainCharSigned() || tg.WithPlainChar(ctypes.CharUnsigned).PlainCharSigned() ||
			tg.WithPlainChar(ctypes.CharDefault).PlainCharSigned() == unsigned {
			t.Errorf("%s: WithPlainChar override", arch)
		}
	}
	if arm.LongDouble() != ctypes.LongDoubleBinary128 || x86.LongDouble() != ctypes.LongDoubleX87 || i386.Sizeof(ctypes.ScalarLongDouble) != 12 || i386.Alignof(ctypes.ScalarLongLong) != 4 {
		t.Error("long double and 386 alignments")
	}
	if !x86.HasInt128() || i386.HasInt128() {
		t.Error("int128")
	}
}
