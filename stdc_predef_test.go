package nyancc

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nyanjit/nyancc/internal/frontend"
)

// <stdc-predef.h> belongs to the compiler (as in gcc, which preincludes it):
// glibc's copy redefines __STDC_IEC_559__, a macro nyancc predefines and no
// program may redefine, so an angle-bracket include of it does nothing even
// when a search directory has one. A quoted include still reads the file.
func TestStdcPredefIsCompilerOwned(t *testing.T) {
	root := fstest.MapFS{
		"stdc-predef.h": {Data: []byte("#define __STDC_IEC_559__ 1\n#define __STDC_IEC_60559_BFP__ 201404L\n#define FROM_SEARCH_DIR 1\n")},
	}
	options := SourceOptions{IncludeFS: root, GNU: true}
	tokens, err := frontend.PreprocessSourceWithOptions("#include <stdc-predef.h>\n#ifdef FROM_SEARCH_DIR\n#error file used\n#endif\nint x;\n", options)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) == 0 {
		t.Fatal("no tokens")
	}
	if _, err := frontend.PreprocessSourceWithOptions("#include \"stdc-predef.h\"\n", options); err == nil {
		t.Fatal("a quoted include of the file must reach it and fail on the protected macro")
	}
}

// -std=c23 defines __STRICT_ANSI__ as gcc does; -std=gnu23 does not.
func TestStrictAnsiMacro(t *testing.T) {
	const source = "#ifdef __STRICT_ANSI__\nint strict;\n#else\nint gnu;\n#endif\n"
	for _, c := range []struct {
		gnu  bool
		want string
	}{{false, "strict"}, {true, "gnu"}} {
		tokens, err := frontend.PreprocessSourceWithOptions(source, SourceOptions{GNU: c.gnu})
		if err != nil {
			t.Fatal(err)
		}
		found := ""
		for _, token := range tokens {
			if token.Text == "strict" || token.Text == "gnu" {
				found = token.Text
			}
		}
		if found != c.want {
			t.Errorf("gnu=%v: %q, want %q", c.gnu, found, c.want)
		}
	}
}

// The layout-only 128-bit types of GNU code (Linux's <asm/sigcontext.h>).
func TestInt128PlaceholderLayout(t *testing.T) {
	const source = "struct c { unsigned a; __uint128_t v[2]; };\n_Static_assert(sizeof(struct c) == 48 && _Alignof(struct c) == 16 && sizeof(__int128_t) == 16, \"\");\nint f(void) { __uint128_t x; (void)&x; return 0; }\n"
	for _, arch := range []string{"arm64", "amd64"} {
		if err := parseFor(t, source, SourceOptions{GNU: true}, arch); err != nil {
			t.Errorf("%s: %v", arch, err)
		}
	}
	if err := parseFor(t, "int f(__uint128_t a, __uint128_t b) { return a + b; }", SourceOptions{GNU: true}, "arm64"); err == nil {
		t.Error("arithmetic on the layout-only 128-bit type was accepted")
	}
}

// A system header may redefine a macro with a different replacement list (the
// new definition wins, as in gcc); the same redefinition in user code is an
// error (docs/CLI.md, include search).
func TestSystemHeaderMacroRedefinition(t *testing.T) {
	root := fstest.MapFS{
		"sys/a.h":  {Data: []byte("#define INFINITY (__nyancc_inff())\n")},
		"sys/b.h":  {Data: []byte("#define INFINITY HUGE_VALF\n")},
		"user/b.h": {Data: []byte("#define INFINITY HUGE_VALF\n")},
	}
	const source = "#include <a.h>\n#include <b.h>\nint x = INFINITY;\n"
	system := SourceOptions{IncludeFS: root, IncludePaths: []string{"sys"}, SystemIncludePaths: []string{"sys"}}
	tokens, err := frontend.PreprocessSourceWithOptions(source, system)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, token := range tokens {
		found = found || token.Text == "HUGE_VALF"
	}
	if !found {
		t.Error("the later definition did not replace the earlier one")
	}
	user := SourceOptions{IncludeFS: root, IncludePaths: []string{"sys", "user"}}
	if _, err := frontend.PreprocessSourceWithOptions(source, user); err == nil {
		t.Error("a redefinition outside system headers was accepted")
	}
}

// setjmp.h and ucontext.h belong to the compiler (built-ins): glibc's copies
// never shadow them, whatever the order of the search paths.
func TestCompilerOwnedHeaders(t *testing.T) {
	root := fstest.MapFS{
		"sys/setjmp.h":      {Data: []byte("int from_system;\n")},
		"standard/setjmp.h": {Data: []byte("int from_bundled;\n")},
		"sys/other.h":       {Data: []byte("int other_system;\n")},
		"standard/other.h":  {Data: []byte("int other_bundled;\n")},
	}
	options := SourceOptions{IncludeFS: root, IncludePaths: []string{"sys", "standard"}, BundledIncludePath: "standard"}
	tokens, err := frontend.PreprocessSourceWithOptions("#include <setjmp.h>\n#include <other.h>\n", options)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, token := range tokens {
		names = append(names, token.Text)
	}
	got := strings.Join(names, " ")
	if !strings.Contains(got, "from_bundled") || strings.Contains(got, "from_system") || !strings.Contains(got, "other_system") {
		t.Errorf("tokens: %s", got)
	}
}
