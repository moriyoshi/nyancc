package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileVariablyModifiedTypes(t *testing.T) {
	requireJITHost(t)
	sources := []TranslationUnit{
		{Source: `
#ifdef __STDC_NO_VLA__
#error automatic VLA support not advertised
#endif
int from_text(const char *);
int missing(void);
static int columns(const int *p) { return *p; }
static int rows[3][4] = {{0}, {0}, {0, 0, 0, 42}};
static int unused(int a[missing()]);

static int row_value(int, int [*][*]);
static int row_value(int n, int a[static restrict 3][n]) {
    typedef int Row[n];
    Row *p = a;
    Row *end = p + 2;
    ++p;
    n = 99;
    return sizeof *p == 4 * sizeof(int) && end - p == 1 &&
        p[1][3] == 42 && (p += 1) == end && 0[p][3] == 42;
}

static int parameter_bounds(int n, int a[n++][from_text("4")],
                            int b[columns((int[]){4})]) {
    return n == 4 && sizeof *a == 4 * sizeof(int) && *b == 42;
}

static int reevaluate(void *buffer) {
    unsigned long total = 0;
    int n = 2;
again:
    ;
    typedef int Row[n++];
    Row *row = buffer;
    total += sizeof *row;
    if (n != 5) goto again;
    return total == 9 * sizeof(int);
}

static int type_operands(int n, int a[][n]) {
    int (*p)[n] = a;
    typeof(p++) copy = a;
    auto next = p;
    int m = 1;
    unsigned long bytes = sizeof(int[++m][2]);
    unsigned long align = alignof(int[m++]);
    unsigned long pointer_bytes = sizeof(int (*)[m++]);
    int (*cast)[m++] = (int (*)[2])a;
    static int (*persist)[m++] = 0;
    int k = 4;
    auto from_cast = (int (*)[k++])a;
    unsigned long composite_size = sizeof *(1 ? p++ : rows);
    return p - copy == 1 && next - a == 1 && sizeof *from_cast == 4 * sizeof(int) &&
        k == 5 && bytes == 4 * sizeof(int) && align == alignof(int) &&
        pointer_bytes == sizeof(void*) && sizeof *cast == 2 * sizeof(int) &&
        m == 4 && persist == 0 && composite_size == 4 * sizeof(int);
}

static int multidimensional(int n, int (*p)[2][n]) {
    return sizeof *p == 8 * sizeof(int) && (*p)[1][3] == 7;
}

int entry(void) {
    int (*read_row)(int, int [*][*]) = row_value;
    int group[2][4] = {{0}, {0, 0, 0, 7}};
    int result = 42;
    return read_row(4, rows) && parameter_bounds(3, rows, &result) &&
        reevaluate(rows) && type_operands(4, rows) && multidimensional(4, &group);
}
`},
		{Source: "int from_text(const char *s) { return *s - '0'; }\n"},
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
		})
	}
}

func TestVariablyModifiedTypeConstraints(t *testing.T) {
	for _, tc := range []struct{ source, errorText string }{
		{`int n; int (*p)[n];`, "requires block scope"},
		{`int n; typedef int A[n];`, "requires block scope"},
		{`int f(int n) { extern int (*p)[n]; return 0; }`, "cannot have linkage"},
		{`int f(int n) { struct S { int (*p)[n]; }; return 0; }`, "variably modified type"},
		{`int f(int n) { constexpr int (*p)[n] = 0; return 0; }`, "variably modified type"},
		{`int f(int n) { typedef int A[n]; typedef A A; return 0; }`, "conflicting declaration"},
		{`int f(int n) { return _Generic(0, int (*)[n]: 1, default: 0); }`, "no variable bounds"},
		{`int f(int n) { static int a[n]; return 0; }`, "static storage"},
		{`int f(int n) { int a[n] = {1}; return 0; }`, "requires an empty initializer"},
		{`int f(int n) { int a[2][n] = {{}}; return 0; }`, "requires an empty initializer"},
		{`int f(int n) { typedef int A[n]; A a = {0}; return 0; }`, "requires an empty initializer"},
		{`int f(int n) { int a[n] = 0; return 0; }`, "requires an empty initializer"},
		{`int f(int n) { alignas(16) register int a[n]; return 0; }`, "alignment specifier"},
		{`int f(int n) { return (int[n]){}[0]; }`, "variable length array type"},
		{`int bound(void); static_assert(sizeof((int (*)[bound()]){0}) == sizeof(void *));`, "variably modified"},
		{`int f(int a[*]) { return 0; }`, "star array bound"},
		{`int f(int a[2][static 3]);`, "outermost parameter"},
		{`int f(int n) { int (*p)[const n]; return 0; }`, "outermost parameter"},
		{`int f(int a[sizeof(int (*)[*])]);`, "star array bound"},
		{`void f(typeof(sizeof(int (*)[*])) value);`, "star array bound"},
		{`int f(void) { typedef int A[1 / 0]; return 0; }`, "invalid constant array bound"},
	} {
		_, err := translateIntUnit(TranslationUnit{Source: tc.source + "\n"})
		if err == nil || !strings.Contains(err.Error(), tc.errorText) {
			t.Errorf("%s returned %v, want %q", tc.source, err, tc.errorText)
		}
	}
}

func TestInferredThreadLocalPointerToVLA(t *testing.T) {
	requireJITHost(t)
	const source = `
int entry(int n) {
    typedef int Row[n];
    Row row;
    static thread_local auto pointer = (Row *)0;
    Row **other = &(static Row *){0};
    if (pointer != nullptr || *other != nullptr) return 0;
    pointer = &row;
    *other = pointer;
    (**other)[n - 1] = 42;
    int result = sizeof *pointer == n * sizeof(int) ? (*pointer)[n-1] : 0;
    pointer = nullptr;
    *other = nullptr;
    return result;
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
			assertProgramResult(t, p, "entry", 42, 3)
			assertProgramResult(t, p, "entry", 42, 7)
		})
	}
}
