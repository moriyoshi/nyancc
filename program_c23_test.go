package nyancc

import (
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramTypedefAssertionsAndLine(t *testing.T) {
	requireJITHost(t)
	source := "typedef int Count, *CountPtr;\n" +
		"typedef struct Packet { Count value; } Packet;\n" +
		"static_assert(sizeof(Packet)==sizeof(Count));\n" +
		"#line 200 \"generated.c\"\n" +
		"static_assert(__LINE__==200, \"logical line\");\n" +
		"char *origin = __FILE__;\n" +
		"int f(void) { Count total=40; Packet p={.value=1}; " +
		"{ int Count=1; total+=Count; } CountPtr out=&total; *out+=p.value; " +
		"for (Count i=0,j=0; i<1; i++,j++) { if (origin[0]=='g') total+=j; } " +
		"return (total--, ++total); }\n"
	before := []TranslationUnit{{Source: source, Options: SourceOptions{Name: "physical.c"}}}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := CompileProgram(before, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			assertProgramResult(t, prog, "f", 42)
		})
	}
}

func TestStaticAssertionUsesPresumedLocation(t *testing.T) {
	source := "#line 17 \"generated.c\"\n_Static_assert(0, \"bad layout\");\n"
	_, err := translateIntUnit(TranslationUnit{Source: source})
	if err == nil || !strings.Contains(err.Error(), "generated.c:17") || !strings.Contains(err.Error(), "bad layout") {
		t.Fatalf("got %v, want the presumed location and assertion message", err)
	}
}

func TestCompileProgramEmbeddedResource(t *testing.T) {
	requireJITHost(t)
	source := "#if !defined(__has_embed) || __has_embed(\"assets/bytes.bin\") != __STDC_EMBED_FOUND__\n" +
		"#error expected binary resource\n#endif\n" +
		"#if __has_embed(\"assets/empty.bin\") != __STDC_EMBED_EMPTY__\n#error expected empty resource\n#endif\n" +
		"#if __has_embed(\"assets/missing.bin\") != __STDC_EMBED_NOT_FOUND__\n#error unexpected resource\n#endif\n" +
		"constexpr unsigned char first = 2;\n#define first first+2\n" +
		"#define DATA \"assets/bytes.bin\"\n" +
		"unsigned char bytes[5] = {\n" +
		"#embed DATA limit(2) prefix(first,) suffix(,7)\n" +
		"};\nunsigned char empty[1] = {\n" +
		"#embed \"assets/empty.bin\" if_empty(42)\n" +
		"};\n" +
		"int embedded(void) { return bytes[0]+bytes[1]+bytes[2]+bytes[3]+bytes[4]; }\n" +
		"int was_empty(void) { return empty[0]; }\n"
	units := []TranslationUnit{{Source: source, Options: SourceOptions{
		Name: "pkg/main.c",
		IncludeFS: fstest.MapFS{
			"pkg/assets/bytes.bin": {Data: []byte{10, 21, 255}},
			"pkg/assets/empty.bin": {},
		},
	}}}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := CompileProgram(units, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			assertProgramResult(t, prog, "embedded", 42)
			assertProgramResult(t, prog, "was_empty", 42)
		})
	}
}

func TestCompileProgramBooleanConversions(t *testing.T) {
	requireJITHost(t)
	source := "int object;\nstatic bool enabled = 0.25f, disabled = -0.0, address = &object;\n" +
		"static_assert(sizeof(bool) == 1 && (_Bool)-7 == true);\n" +
		"int inspector(int *p) { bool a = p, b = false; b += 2; " +
		"return a + b + enabled + disabled + address + 38; }\n" +
		"bool floating(double x) { return x; }\n"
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
			check := func(x float64, want uint8) {
				t.Helper()
				result, err := prog.Call("floating", execution.Words(x)...)
				if err != nil || uint8(result) != want {
					t.Fatalf("floating(%g) returned %d, %v, want %d", x, uint8(result), err, want)
				}
			}
			n := int32(1)
			assertProgramResult(t, prog, "inspector", 42, execution.Words(&n)...)
			assertProgramResult(t, prog, "inspector", 41, 0)
			check(-0.125, 1)
			check(math.Copysign(0, -1), 0)
			check(math.NaN(), 1)
		})
	}
}
