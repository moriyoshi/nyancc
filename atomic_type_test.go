package nyancc

import (
	"fmt"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestAtomicAggregateTypeLayout(t *testing.T) {
	skipOnILP32Host(t)
	for _, tc := range []struct{ size, align int }{{1, 1}, {2, 2}, {3, 1}, {4, 4}, {5, 1}, {8, 8}, {12, 1}, {16, 16}} {
		src := fmt.Sprintf(`
struct S { char bytes[%d]; };
typedef struct S S;
typedef _Atomic(S) A;
static_assert(sizeof(A) == %d);
static_assert(alignof(A) == %d);
static_assert(sizeof(struct { char a; A b; }) %% alignof(A) == 0);
void f(A *p, _Atomic struct S v) { (void)p; (void)v; }
`, tc.size, tc.size, tc.align)
		if _, err := translateIntUnit(TranslationUnit{Source: src}); err != nil {
			t.Errorf("size %d: %v", tc.size, err)
		}
	}
	src := `union U { char a[8]; int b; }; static_assert(alignof(_Atomic(union U)) == 8); static_assert(sizeof(_Atomic(long double)) == 16); static_assert(alignof(_Atomic(long double)) == 16);
`
	if _, err := translateIntUnit(TranslationUnit{Source: src}); err != nil {
		t.Fatal(err)
	}
}

func TestAtomicRecordMemberUnevaluated(t *testing.T) {
	const source = `
struct S { int x; };
_Atomic(struct S) s;
static_assert(sizeof(s.x) == sizeof(int));
int f(_Atomic(struct S) *p) {
    typeof(p->x) value;
    static_assert(_Generic(&value, int *: 1, default: 0));
    return sizeof(p->x);
}
`
	if _, err := translateIntUnit(TranslationUnit{Source: source}); err != nil {
		t.Fatal(err)
	}
}

func TestArrayOfAtomicElementQualification(t *testing.T) {
	requireJITHost(t)
	const source = `
typedef const _Atomic(int) Qualified[2][3];
typedef _Atomic(int) AtomicArray[2][3];
static_assert(_Generic((typeof_unqual(Qualified) *)0, AtomicArray *: 1, default: 0));

int entry(void) {
    AtomicArray data = {};
    AtomicArray *p = &data;
    Qualified *readonly = p;
    static_assert(_Generic(1 ? p : readonly, Qualified *: 1, default: 0));
    void *opaque = p;
    static_assert(_Generic(1 ? p : opaque, void *: 1, default: 0));
    AtomicArray *other = opaque;
    AtomicArray *selected = 1 ? p : other;
    (*selected)[1][2] = 42;
    return (*readonly)[1][2];
}
`
	for _, tc := range []struct {
		name       string
		convention abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.convention)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 42)
		})
	}
}

func TestArrayOfAtomicElementPointerConstraints(t *testing.T) {
	for _, tc := range []struct{ source, diagnostic string }{
		{`int f(int (*a)[2], _Atomic(int) (*b)[2]) { return a == b; }`, "incompatible pointer comparison"},
		{`int f(int c, int (*a)[2], _Atomic(int) (*b)[2]) { return (c ? a : b) != 0; }`, "incompatible conditional operands"},
		{`int f(int (*a)[2], _Atomic(int) (*b)[2]) { b = a; return 0; }`, "incompatible value types"},
	} {
		if _, err := parseUnitTest(t, tc.source); err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
			t.Errorf("%s: got %v, want %q", tc.source, err, tc.diagnostic)
		}
	}
}

func TestAtomicObjectPointerConversions(t *testing.T) {
	requireJITHost(t)
	const source = `
int entry(void) {
    _Atomic(int) value = 41;
    _Atomic(int) *p = &value;
    const _Atomic(int) *cp = p;
    void *raw = p;
    const void *readonly = cp;
    _Atomic(int) *other = raw;
    const _Atomic(int) *readback = readonly;
    static_assert(_Generic(1 ? p : raw, void *: 1, default: 0));
    static_assert(_Generic(1 ? cp : raw, const void *: 1, default: 0));
    static_assert(_Generic(1 ? cp : p, const _Atomic(int) *: 1, default: 0));
    *other = 42;
    return readback == (1 ? p : raw) ? *readback : 0;
}
`
	for _, tc := range []struct {
		name       string
		convention abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.convention)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 42)
		})
	}
}

func TestAtomicObjectPointerConstraints(t *testing.T) {
	for _, source := range []string{
		`void f(const _Atomic(int) *p) { void *q = p; }`,
		`void f(const void *p) { _Atomic(int) *q = p; }`,
		`void f(_Atomic(int) *p) { int *q = p; }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil || !strings.Contains(err.Error(), "incompatible value types") {
			t.Errorf("%s: got %v, want incompatible value types", source, err)
		}
	}
}
