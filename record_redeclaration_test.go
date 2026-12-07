package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestC23TagRedeclarations(t *testing.T) {
	for _, source := range []string{
		`struct S { struct { int x; }; struct S *next; };
		typedef struct S { struct { int x; }; struct S *next; } S;
		struct S value = { .x = 42 };
		S *p = &value;`,
		`union U { int x; float y; }; union U { int x; float y; } u;`,
		`struct S { alignas(8) int x; unsigned y:3; };
		struct S { alignas(2 * 4) int x; unsigned int y:1 + 2; };`,
		`struct S { int n; char bytes[]; }; struct S { int n; char bytes[]; };`,
		`enum E : int { a = 40, b = 2 }; enum E global = a;
		int f(void) {
		    enum E : int { b = 2, a = 40 };
		    enum E *p = &global;
		    return *p + b;
		}`,
		`enum E : typeof ((enum E : short { a })0, (short)0);`,
	} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("rejected %s: %v", source, err)
		}
	}
	for _, source := range []string{
		`struct S { int (*p)[3]; }; struct S { int (*p)[]; };`,
		`struct S { int x; }; struct S { long x; };`,
		`struct S { alignas(8) int x; }; struct S { alignas(16) int x; };`,
		`struct S { unsigned x:2; }; struct S { unsigned x:3; };`,
		`union U { int x; float y; }; union U { float y; int x; };`,
		`struct S { struct { int x; } named; }; struct S { struct { int x; } named; };`,
		`struct S { struct S { int x; } *nested; };`,
		`struct S { int x; }; void f(void) {
		    struct T { struct S s; };
		    struct S { int x; };
		    struct T { struct S s; };
		}`,
		`enum E : int { a }; enum E global; int f(void) {
		    enum E : int { a = 1 }; enum E *p = &global; return 0;
		}`,
		`enum { a } global; int f(void) {
		    enum { b } *p = &global; return 0;
		}`,
		`enum E : int { a = sizeof(enum E : int { b }) };`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}

func TestC23TagRedeclarationsThroughBothABIs(t *testing.T) {
	requireJITHost(t)
	const source = `
struct S { struct { int x; }; struct S *next; };
typedef struct S { struct { int x; }; struct S *next; } S;
enum E : int { a = 40, b = 2 };
static enum E value = a;
extern "Go" int entry(void) {
    enum E : int { b = 2, a = 40 };
    enum E *p = &value;
    S second = { .x = *p };
    struct S first = { .x = b, .next = &second };
    return first.x + first.next->x;
}
`
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		program, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { program.Close() })
		assertProgramResult(t, program, "entry", 42)
	}
}

func TestTypedefRedeclarationRequiresSameType(t *testing.T) {
	for _, source := range []string{
		`typedef int A[]; typedef signed int A[];`,
		`typedef int A[3]; typedef signed int A[1 + 2];`,
		`enum E : int { value }; typedef enum E T; typedef enum E T;`,
		`typedef int F(int); typedef int F(const int x);`,
	} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("rejected %s: %v", source, err)
		}
	}
	for _, source := range []string{
		`typedef int A[]; typedef int A[3];`,
		`typedef int (*F)(int (*)[3]); typedef int (*F)(int (*)[]);`,
		`enum E : int { value }; typedef enum E T; typedef int T;`,
		`int f(void) { typedef int A[3]; typedef int A[]; return 0; }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
