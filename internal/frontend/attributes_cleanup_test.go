package frontend

import (
	"strings"
	"testing"
)

func ppText(t *testing.T, source string) string {
	t.Helper()
	tokens, err := PreprocessSource(source)
	if err != nil {
		t.Fatal(err)
	}
	var parts []string
	for _, tok := range tokens {
		if tok.Kind != PpNewline && tok.Kind != PpEOF {
			parts = append(parts, tok.Text)
		}
	}
	return strings.Join(parts, " ")
}

// An attribute built by a macro reports the expansion that produced it.
func TestAttributeErrorNamesMacro(t *testing.T) {
	src := "#define CLEAN(f) [[nyancc::cleanup(f)]]\n#define WRAP(f) CLEAN(f)\nvoid g(void) {\n  WRAP(3) int x;\n}\n"
	tokens, err := PreprocessSource(src)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ParseIntTranslationUnit(tokens)
	if err == nil {
		t.Fatal("accepted")
	}
	for _, want := range []string{"requires a function identifier argument", `in expansion of macro "CLEAN" at`, `in expansion of macro "WRAP" at`, ":4:3"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

func TestGNUAttributeUnsupported(t *testing.T) {
	for _, name := range []string{"aligned", "packed", "weak", "alias", "constructor", "destructor", "section", "visibility", "mode"} {
		for _, spelling := range []string{name, "__" + name + "__"} {
			for _, src := range []string{
				`int x __attribute__((` + spelling + `(1)));`,
				`__attribute__((` + spelling + `)) int x;`,
				`int f(void) __attribute__((noinline, ` + spelling + `));`,
				`int f(void) { int y __attribute__((` + spelling + `)); return y; }`,
				`struct S { int a; } __attribute__((` + spelling + `));`,
				`int x [[gnu::` + spelling + `]];`,
			} {
				_, err := parseUnitTest(t, src)
				want := "unsupported attribute '" + name + "'; nyancc does not implement it"
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%s: want %q, got %v", src, want, err)
				} else if !strings.Contains(err.Error(), ":") {
					t.Errorf("%s: no location in %v", src, err)
				}
			}
		}
	}
	// Built by macros, the error names the expansion.
	tokens, err := PreprocessSource("#define PK __attribute__((__packed__))\nstruct S { char a; int b; } PK;\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ParseIntTranslationUnit(tokens); err == nil || !strings.Contains(err.Error(), `in expansion of macro "PK"`) {
		t.Errorf("macro-built unsupported attribute: %v", err)
	}
}

func TestGNUAttributeMacroForms(t *testing.T) {
	for _, src := range []string{
		"#define A(x) __attribute__((x))\nA(unused) int a; int b A(__unused__);\n",
		"#define CAT(a,b) a##b\nint a __attribute__((CAT(un,used)));\n",
		"#define CAT(a,b) a##b\nCAT(__attri,bute__)((unused)) int a;\n",
		"#define ATTRS(...) __attribute__((__VA_ARGS__))\nATTRS(unused, noinline, format(printf, 1, 2)) int a;\n",
		"#define NAME f_impl\nvoid f_impl(int *p) {}\nvoid g(void) { __attribute__((cleanup(NAME))) int x; }\n",
		"#define CAT(a,b) a##b\nvoid f_impl(int *p) {}\nvoid g(void) { [[nyancc::cleanup(CAT(f,_impl))]] int x; }\n",
	} {
		tokens, err := PreprocessSource(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if _, err := ParseIntTranslationUnit(tokens); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}
