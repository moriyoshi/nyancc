package nyancc

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramCallTranslationLimit(t *testing.T) {
	requireJITHost(t)
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("wide scalar adapters require Linux amd64 or arm64")
	}
	const argumentCount = 127
	params := make([]string, argumentCount)
	args := make([]string, argumentCount)
	words := make([]uintptr, argumentCount)
	for i := range params {
		params[i] = fmt.Sprintf("int p%d", i)
		args[i] = "0"
	}
	for i, arg := range map[int]uintptr{0: 15, 64: 16, 126: 11} {
		args[i] = fmt.Sprint(arg)
		words[i] = arg
	}
	source := fmt.Sprintf(`
int first_middle_last(%s) { return p0 + p64 + p126; }
int entry(void) { return first_middle_last(%s); }
`, strings.Join(params, ", "), strings.Join(args, ", "))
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
			assertProgramResult(t, p, "entry", 42)
			assertProgramResult(t, p, "first_middle_last", 42, words...)
		})
	}
}

func TestCompileProgramDeclarationTranslationLimits(t *testing.T) {
	requireJITHost(t)
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("large native automatic objects require Linux amd64 or arm64")
	}
	var source strings.Builder
	const externalCount, localCount, fieldCount = 4095, 511, 1023
	for i := 0; i < externalCount-3; i++ {
		fmt.Fprintf(&source, "int ext%d;\n", i)
	}
	// Add two external names that differ only at the 31st character.
	externalPrefix := strings.Repeat("e", 30)
	fmt.Fprintf(&source, "int %sa = 12, %sb = 30;\n", externalPrefix, externalPrefix)
	source.WriteString("struct Entry {\n")
	for i := 0; i < fieldCount; i++ {
		fmt.Fprintf(&source, "int m%d;\n", i)
	}
	source.WriteString("};\nenum EntryNumber {\n")
	for i := 0; i < fieldCount; i++ {
		fmt.Fprintf(&source, "e%d,\n", i)
	}
	source.WriteString("};\ntypedef int ************TwelvePointers;\n")
	source.WriteString("struct Nested {\n" + strings.Repeat("struct {\n", 63) + "int value;\n")
	for i := 0; i < 63; i++ {
		fmt.Fprintf(&source, "} level%d;\n", i)
	}
	source.WriteString("};\n")
	fmt.Fprintf(&source, "static_assert(sizeof(\"%s\"\n\"%s\") == 4096);\n", strings.Repeat("x", 2048), strings.Repeat("y", 2047))
	source.WriteString("static int " + strings.Repeat("(", 63) + "parenthesized" + strings.Repeat(")", 63) + "(void) { return " +
		strings.Repeat("(", 63) + "42" + strings.Repeat(")", 63) + "; }\n")
	source.WriteString("static int deep(void) { int n = 0;\n" + strings.Repeat("{\n", 126) +
		"n = 42;\n" + strings.Repeat("}\n", 126) + "return n; }\n")
	source.WriteString("static int many_locals(void) {\n")
	for i := 0; i < localCount; i++ {
		fmt.Fprintf(&source, "volatile int l%d = %d;\n", i, i)
	}
	source.WriteString("return l0 + l510; }\n")
	internalPrefix := strings.Repeat("i", 62)
	fmt.Fprintf(&source, `
int entry(void) {
    struct Entry data = { .m1022 = 9 };
    int %sa = 18, %sb = 24;
    ext4091 = 2;
    return data.m1022 == 9 && data.m0 == 0 && e1022 == 1022 &&
        ext0 == 0 && ext4091 == 2 && %sa + %sb == 42 && %sa + %sb == 42 &&
        sizeof(TwelvePointers) == sizeof(void *) &&
        sizeof(struct Nested) == sizeof(int) &&
        parenthesized() == 42 && deep() == 42 && many_locals() == 510;
}
`, internalPrefix, internalPrefix, internalPrefix, internalPrefix, externalPrefix, externalPrefix)
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source.String(), Options: SourceOptions{Hosted: true}}}, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatalf("%v: %v", convention, err)
		}
		assertProgramResult(t, p, "entry", 1)
		p.Close()
	}
}

func TestCompileProgramNestedOutboundCalls(t *testing.T) {
	requireJITHost(t)
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("wide scalar adapters require Linux amd64 or arm64")
	}
	const source = `
static int sum(int a, int b, int c, int d, int e, int f, int g, int h, int i) {
    return a + b + c + d + e + f + g + h + i;
}
int entry(void) { return sum(30, 1, sum(1,1,1,1,1,1,1,1,1), 1, 0, 0, 0, 0, 1); }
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
			assertProgramResult(t, p, "entry", 42)
		})
	}
}
