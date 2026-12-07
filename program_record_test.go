package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramRecursiveRecordsAcrossTranslationUnits(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	record := "struct Node { char mark; int value; struct Node *next; };\n"
	sources := []TranslationUnit{
		{Source: record + "extern struct Node head;\nint read(struct Node *);\n" +
			"int *value = &head.value;\n" +
			"int entry(void) { *value = 20; return read(&head); }\n" +
			"int layout(void) { return sizeof(struct Node) + alignof(struct Node); }\n"},
		{Source: record + "static struct Node tail = { .value = 22 };\n" +
			"struct Node head = { .next = &tail };\n" +
			"int read(struct Node *p) { return p->value + p->next->value; }\n"},
	}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := CompileProgram(sources, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			assertProgramResult(t, prog, "entry", 42)
			assertProgramResult(t, prog, "layout", 24)
		})
	}
}

func TestCompileProgramRecordAssignmentAndUnionInitialization(t *testing.T) {
	requireJITHost(t)
	source := "struct S { int a[3]; unsigned char b; };\n" +
		"union U { long wide; int small; };\n" +
		"static union U selected = { .wide = 0x102030405L, .small = 40 };\n" +
		"int copy(void) { struct S p = { .a[2] = 10, .b = 32 }; struct S q = {}; " +
		"q = p; p.a[2] = 0; return q.a[2] + q.b + q.a[0]; }\n" +
		"int union_copy(void) { union U u = selected; union U v = { .small = 2 }; " +
		"u.small = u.small + v.small; return (v = u).small; }\n" +
		"int declared_copy(void) { struct S p = { .b = 42 }; struct S q = p; return q.b; }\n"
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			assertProgramResult(t, prog, "copy", 42)
			assertProgramResult(t, prog, "union_copy", 42)
			assertProgramResult(t, prog, "declared_copy", 42)
		})
	}
}

func TestCompileProgramAggregateTemporaryArrays(t *testing.T) {
	requireJITHost(t)
	const source = `
struct Matrix { long tag; union { int cells[2][2]; long words[2]; } data; };

static int sum(const int *a, const int *b) { return a[0] + b[1]; }
static int overwrite_and_read(const int *p, struct Matrix *source) {
    source->data.cells[0][0] = 8;
    return p[0];
}

int comma_temporary(void) {
    struct Matrix x = {1, {.cells = {{10, 20}, {30, 42}}}};
    const int *p;
    return (p = (0, x).data.cells[1], x.data.cells[1][1] = 8, p[1]);
}

int assignment_temporary(void) {
    struct Matrix x = {1, {.cells = {{42, 20}, {30, 40}}}};
    struct Matrix dest = {};
    const int *p;
    return (p = (dest = x).data.cells[0], dest.data.cells[0][0] = 8, p[0]);
}

int simultaneous_temporaries(void) {
    struct Matrix x = {1, {.cells = {{19, 2}, {3, 4}}}};
    struct Matrix y = {2, {.cells = {{9, 8}, {7, 23}}}};
    struct Matrix dest = {};
    const int *p, *q;
    return (p = (dest = x).data.cells[0], q = (dest = y).data.cells[1], sum(p, q));
}

int temporary_argument(void) {
    struct Matrix x = {1, {.cells = {{42, 2}, {3, 4}}}};
    int (*read)(const int *, struct Matrix *) = overwrite_and_read;
    return read((0, x).data.cells[0], &x);
}

int ordinary_member(void) {
    struct Matrix x = {1, {.cells = {{10, 20}, {30, 8}}}};
    const int *p;
    return (p = x.data.cells[1], x.data.cells[1][1] = 42, p[1]);
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, name := range []string{"comma_temporary", "assignment_temporary", "simultaneous_temporaries", "temporary_argument", "ordinary_member"} {
				t.Run(name, func(t *testing.T) { assertProgramResult(t, p, name, 42) })
			}
		})
	}
}

func TestCompileProgramRejectsIncompatibleRecordLayouts(t *testing.T) {
	requireJITHost(t)
	sources := []TranslationUnit{
		{Source: "struct S { char c; int x; };\nextern struct S value;\nint f(void) { return value.x; }\n"},
		{Source: "struct S { int x; char c; };\nstruct S value;\n"},
	}
	_, err := CompileProgram(sources, compile.TargetSpec{}, abi.C)
	if err == nil || !strings.Contains(err.Error(), "conflicting types for object") {
		t.Fatalf("CompileProgram error = %v, want conflicting record types", err)
	}
}
