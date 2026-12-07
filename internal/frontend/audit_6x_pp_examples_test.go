package frontend

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func a6xTexts(t *testing.T, source string, opts SourceOptions) []string {
	t.Helper()
	tokens, err := PreprocessSourceWithOptions(source, opts)
	if err != nil {
		t.Fatalf("%v\nsource:\n%s", err, source)
	}
	var got []string
	for _, tok := range tokens {
		if tok.Kind != PpNewline && tok.Kind != PpEOF {
			got = append(got, tok.Text)
		}
	}
	return got
}

// a6xPP preprocesses source and compares the token stream against the
// tokenization of want (which must contain no macros or directives).
func a6xPP(t *testing.T, source, want string) {
	t.Helper()
	got := a6xTexts(t, source, SourceOptions{})
	exp := a6xTexts(t, want+"\n", SourceOptions{})
	if !reflect.DeepEqual(got, exp) {
		t.Fatalf("got  %q\nwant %q", strings.Join(got, " "), strings.Join(exp, " "))
	}
}

func TestAudit6xExample6_10_5_5_6(t *testing.T) {
	a6xPP(t, `#define OBJ_LIKE      (1-1)
#define OBJ_LIKE      /* white space */ (1-1) /* other */
#define FUNC_LIKE(a)   ( a )
#define FUNC_LIKE( a ) (      /* note the white space */ \
                        a /* other stuff on this line
                           */)
x
`, "x")
	for _, bad := range []string{
		"#define OBJ_LIKE (1-1)\n#define OBJ_LIKE (0)\n",
		"#define OBJ_LIKE (1-1)\n#define OBJ_LIKE (1 - 1)\n",
		"#define FUNC_LIKE(a) ( a )\n#define FUNC_LIKE(b) ( a )\n",
		"#define FUNC_LIKE(a) ( a )\n#define FUNC_LIKE(b) ( b )\n",
	} {
		if _, err := PreprocessSource(bad); err == nil {
			t.Errorf("accepted invalid redefinition %q", bad)
		}
	}
}

func TestAudit6xExampleRescanAmbiguity(t *testing.T) {
	src := "#define f(a) a*g\n#define g(a) f(a)\nf(2)(9)\n"
	got := strings.Join(a6xTexts(t, src, SourceOptions{}), " ")
	if got != "2 * f ( 9 )" && got != "2 * 9 * g" {
		t.Fatalf("got %q", got)
	}
}

func TestAudit6xExampleVaOpt(t *testing.T) {
	a6xPP(t, `#define LPAREN() (
#define G(Q) 42
#define F(R, X, ...) __VA_OPT__(G R X) )
int x = F(LPAREN(), 0, <:-);
`, "int x = 42;")
	a6xPP(t, `#define F(...)           f(0 __VA_OPT__(,) __VA_ARGS__)
#define G(X, ...)        f(0, X __VA_OPT__(,) __VA_ARGS__)
#define SDEF(sname, ...) S sname __VA_OPT__(= { __VA_ARGS__ })
#define EMP
F(a, b, c)
F()
F(EMP)
G(a, b, c)
G(a, )
G(a)
SDEF(foo);
SDEF(bar, 1, 2);
`, `f(0, a, b, c) f(0) f(0) f(0, a, b, c) f(0, a) f(0, a) S foo; S bar = { 1, 2 };`)
	for _, bad := range []string{
		"#define H1(X, ...)    X __VA_OPT__(##) __VA_ARGS__\n",
	} {
		if _, err := PreprocessSource(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	a6xPP(t, "#define H2(X, Y, ...) __VA_OPT__(X ## Y,) __VA_ARGS__\nH2(a, b, c, d)\n", "ab, c, d")
	a6xPP(t, "#define H3(X, ...)    #__VA_OPT__(X##X X##X)\nH3(, 0)\n", `""`)
	a6xPP(t, "#define H4(X, ...)    __VA_OPT__(a X ## X) ## b\nH4(, 1)\n", "a b")
	a6xPP(t, "#define H5A(...)             __VA_OPT__()/**/__VA_OPT__()\n#define H5B(X)               a ## X ## b\n#define H5C(X)               H5B(X)\nH5C(H5A())\n", "ab")
}

func TestAudit6xExampleIncludes(t *testing.T) {
	fs := fstest.MapFS{"vers2.h": {Data: []byte("two\n")}, "versN.h": {Data: []byte("n\n")}, "vers1.h": {Data: []byte("one\n")}}
	src := "#define VERSION 2\n#if VERSION == 1\n#define INCFILE \"vers1.h\"\n#elif VERSION == 2\n#define INCFILE \"vers2.h\"\n#else\n#define INCFILE \"versN.h\"\n#endif\n#include INCFILE\n"
	got := a6xTexts(t, src, SourceOptions{IncludeFS: fs})
	if !reflect.DeepEqual(got, []string{"two"}) {
		t.Fatal(got)
	}
	src = "#define str(s) # s\n#define xstr(s) str(s)\n#define INCFILE(n) vers ## n\n#include xstr(INCFILE(2).h)\n"
	got = a6xTexts(t, src, SourceOptions{IncludeFS: fs})
	if !reflect.DeepEqual(got, []string{"two"}) {
		t.Fatal(got)
	}
}
