package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompositeTypeFromVisibleDeclarations(t *testing.T) {
	const source = `
union Data { int (*short_array)[2]; int (*long_array)[]; };
struct Node { struct Node *next; union Data data; };
struct Node root = { .next = &root };
int table[4];
int (*make(void))[];
int (*make(void))[5] { static int data[5]; return &data; }

extern "Go" int entry(void) {
    struct Node *outer = &root;
    union Data { int (*short_array)[]; int (*long_array)[3]; };
    struct Node { struct Node *next; union Data data; };
    extern struct Node root;
    extern int table[];
    int (*make(void))[];
    static_assert(sizeof *root.next->data.short_array == 2 * sizeof(int));
    static_assert(sizeof *root.next->data.long_array == 3 * sizeof(int));
    static_assert(sizeof *(1 ? outer : &root)->data.long_array == 3 * sizeof(int));
    static_assert(sizeof table == 4 * sizeof(int));
    static_assert(sizeof *make() == 5 * sizeof(int));
    return sizeof *root.next->data.short_array + sizeof *root.next->data.long_array
        + sizeof table + sizeof *make() - 14;
}

extern int incomplete[];
int inside(void) {
    extern int incomplete[4];
    int (*unsized(void))[6];
    int (*unsized(void))[];
    static_assert(sizeof *unsized() == 6 * sizeof(int));
    return sizeof incomplete;
}
`
	if _, err := parseUnitTest(t, source); err != nil {
		t.Fatal(err)
	}
	requireJITHost(t)
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		program, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { program.Close() })
		assertProgramResult(t, program, "entry", 42)
	}
}

func TestCompositeTypeRespectsDeclarationScope(t *testing.T) {
	for _, source := range []string{
		`extern int a[];
		int f(void) { extern int a[4]; return sizeof a; }
		int g(void) { return sizeof a; }`,
		`int f(void) { extern int a[4]; return sizeof a; }
		extern int a[];
		int g(void) { return sizeof a; }`,
		`extern int a[4];
		int f(void) { int a; { extern int a[]; return sizeof a; } }`,
		`int (*f(void))[];
		int g(void) { int (*f(void))[5]; return sizeof *f(); }
		int h(void) { return sizeof *f(); }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted an incomplete operand of sizeof: %s", source)
		}
	}
}

func TestCompositeUnionMatchesAllMembers(t *testing.T) {
	requireJITHost(t)
	const first = `
typedef enum First : unsigned int { FirstZero } First;
typedef enum Second : unsigned int { SecondZero } Second;
union Data { First : 2; Second : 2; int payload; };
extern union Data data;
union Data adjust(union Data);
extern "Go" int Read(void) { return adjust(data).payload; }
`
	const second = `
typedef enum First : unsigned int { FirstZero } First;
union Data { unsigned int : 2; First : 2; int payload; };
union Data data = {.payload = 40};
union Data adjust(union Data value) { value.payload += 2; return value; }
`
	sources := []TranslationUnit{{Source: first}, {Source: second}}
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
			assertProgramResult(t, p, "Read", 42)
		})
	}
}

func TestCompositeUnionRejectsUnmatchedMembers(t *testing.T) {
	skipOnILP32Host(t)
	sources := []TranslationUnit{
		{Source: `
typedef enum A : unsigned int { A0 } A;
typedef enum B : unsigned int { B0 } B;
typedef enum C : unsigned int { C0 } C;
union Data { A : 2; B : 2; C : 2; int payload; };
extern union Data data;
int read(void) { return data.payload; }
`},
		{Source: `
typedef enum D : unsigned int { D0 } D;
union Data { unsigned int : 2; D : 2; unsigned int : 2; int payload; };
union Data data;
`},
	}
	_, err := EmitObjectUnits(sources, compile.TargetSpec{Architecture: "arm64"}, abi.C)
	if err == nil || !strings.Contains(err.Error(), `conflicting types for object "data"`) {
		t.Fatalf("got %v, want conflicting types for data", err)
	}
}
