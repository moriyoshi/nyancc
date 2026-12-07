package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramArrayInitializers(t *testing.T) {
	requireJITHost(t)
	source := "int matrix[2][3] = { [1] = { [2] = 42 }, [0] = { 10, 20 } };\n" +
		"int *pointers[3] = { &matrix[1][2], 0, &matrix[0][1] };\n" +
		"int static_values(void) { return pointers[0][0] + matrix[0][2] + (pointers[1] != 0); }\n" +
		"int local_values(int n) { int total = 2; while (n > 0) { " +
		"int a[3] = { [1] = 20 }; total = total + a[1] + a[2]; a[2] = 7; n = n - 1; } return total; }\n" +
		"int sizes(int n) { int array[2] = {}; array[0] = (unsigned char)n; " +
		"return (int)sizeof(array[0] = 99) + (int)sizeof array + (int)alignof(int) + array[0]; }\n"
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "static_values", 42)
			assertProgramResult(t, program, "local_values", 42, 2)
			assertProgramResult(t, program, "sizes", 42, 282)
		})
	}
}

func TestCompileProgramUnionInitializerOverrides(t *testing.T) {
	requireJITHost(t)
	const source = `
struct Pair { int a, b; };
union Choice { struct Pair first, second; };
struct Holder { union Choice value; };
struct Payload { int tag; union Choice value; };
struct Container { struct Payload payload; };

static constexpr struct Payload static_seed = {7, {.first = {8, 9}}};
static struct Container static_value = {
    .payload = static_seed, .payload.value.first.a = 1, .payload.value.second.b = 42
};

int whole_union_override(void) {
    union Choice source = {.second = {5, 6}};
    struct Holder a = {.value.first.a = 99, .value = source, .value.second.b = 42};
    struct Holder b = {.value.second.a = 99, .value = source, .value.second.b = 42};
    struct Payload payload = {7, source};
    struct Container c = {
        .payload.value.first.a = 99, .payload = payload, .payload.value.second.b = 42
    };
    return a.value.second.a == 5 && b.value.second.a == 5 && b.value.second.b == 42 &&
        c.payload.tag == 7 && c.payload.value.second.a == 5 && c.payload.value.second.b == 42
        ? a.value.second.b : 0;
}

int union_member_switch(void) {
    struct Payload source = {7, {.first = {8, 9}}};
    struct Container a = {
        .payload = source, .payload.value.first.a = 1, .payload.value.second.b = 42
    };
    struct Container b = {
        .payload = source, .payload.value.first.a = 1, .payload.value.second.b = 2,
        .payload.value.first.b = 42
    };
    return a.payload.tag == 7 && a.payload.value.second.a == 0 &&
        b.payload.tag == 7 && b.payload.value.first.a == 0 && b.payload.value.first.b == 42 &&
        static_value.payload.tag == 7 && static_value.payload.value.second.a == 0 &&
        static_value.payload.value.second.b == 42 ? a.payload.value.second.b : 0;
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
			assertProgramResult(t, p, "whole_union_override", 42)
			assertProgramResult(t, p, "union_member_switch", 42)
		})
	}
}

func TestCompileProgramStringStorage(t *testing.T) {
	requireJITHost(t)
	source := "char padded[4] = \"he\";\nchar exact[2] = \"AZ\";\n" +
		"char *saved = \"x\" \"*\";\n" +
		"int from_static(void) { return saved[1] + padded[3] + (int)sizeof exact - 2; }\n" +
		"int from_direct(void) { return \"a*\"[1] + (int)sizeof \"abc\" - 4; }\n" +
		"int from_local(void) { char local[3] = \"x*\"; return local[1] + local[2]; }\n"
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "from_static", 42)
			assertProgramResult(t, program, "from_direct", 42)
			assertProgramResult(t, program, "from_local", 42)
		})
	}
}

func TestCompileProgramStringExpressionsInInitializers(t *testing.T) {
	requireJITHost(t)
	const source = `
struct Row { char bytes[4]; int code; };
static char label[] = {u8"a" "b",};
static struct Row initial = {"test", 42};

int entry(int index) {
    char plain[] = {"a" "bx"[index], "abc"[1]};
    int matrix[2][2] = {"ab"[0], "ab"[1], "cd"[0], "cd"[1]};
    struct Row row = {"ef"[0], "ef"[1], "gh"[0], "gh"[1], 42};
    struct { struct Row row; } changed = {.row = initial, .row.bytes = "x"};
    int n = 0;
    char designated[2] = {[1] = "z"[n++]};
    return sizeof plain == 2 && plain[0] == 'x' && plain[1] == 'b' &&
        matrix[0][0] == 'a' && matrix[0][1] == 'b' &&
        matrix[1][0] == 'c' && matrix[1][1] == 'd' &&
        row.bytes[0] == 'e' && row.bytes[1] == 'f' && row.bytes[2] == 'g' &&
        row.bytes[3] == 'h' && row.code == 42 &&
        changed.row.bytes[0] == 'x' && changed.row.bytes[1] == 0 &&
        changed.row.bytes[2] == 0 && changed.row.bytes[3] == 0 && changed.row.code == 42 &&
        sizeof label == 3 && label[0] == 'a' && label[1] == 'b' && label[2] == 0 &&
        n == 1 && designated[0] == 0 && designated[1] == 'z';
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "entry", 1, 2)
		})
	}
}
