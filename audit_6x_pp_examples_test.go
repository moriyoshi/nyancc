package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"reflect"
	"strings"
	"testing"
)

func a6xTexts(t *testing.T, source string, opts SourceOptions) []string {
	t.Helper()
	tokens, err := frontend.PreprocessSourceWithOptions(source, opts)
	if err != nil {
		t.Fatalf("%v\nsource:\n%s", err, source)
	}
	var got []string
	for _, tok := range tokens {
		if tok.Kind != frontend.PpNewline && tok.Kind != frontend.PpEOF {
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

func TestAudit6xExample6_10_5_5_3(t *testing.T) {
	a6xPP(t, `#define x      3
#define f(a)   f(x * (a))
#undef x
#define x      2
#define g      f
#define z      z[0]
#define h      g(~
#define m(a)   a(w)
#define w      0,1
#define t(a)   a
#define p()    int
#define q(x)   x
#define r(x,y) x ## y
#define str(x) # x

f(y+1) + f(f(z)) % t(t(g)(0) + t)(1);
g(x+(3,4)-w) | h 5) & m
      (f)^m(m);
p() i[q()] = { q(1), r(2,3), r(4,), r(,5), r(,) };
char c[2][6] = { str(hello), str() };
`, `f(2 * (y+1)) + f(2 * (f(2 * (z[0])))) % f(2 * (0)) + t(1);
f(2 * (2+(3,4)-0,1)) | f(2 * (~ 5)) & f(2 * (0,1))^m(0,1);
int i[] = { 1, 23, 4, 5, };
char c[2][6] = { "hello", "" };
`)
}

func TestAudit6xExample6_10_5_5_4(t *testing.T) {
	a6xPP(t, `#define str(s)           # s
#define xstr(s)     str(s)
#define debug(s, t) printf("x" # s "= %d, x" # t "= %s", \
                        x ## s, x ## t)
#define INCFILE(n) vers ## n
#define glue(a, b) a ## b
#define xglue(a, b) glue(a, b)
#define HIGHLOW     "hello"
#define LOW         LOW ", world"

debug(1, 2);
fputs(str(strncmp("abc\0d", "abc", '\4') // this goes away
      == 0) str(: @\n), s);
xstr(INCFILE(2).h)
glue(HIGH, LOW);
xglue(HIGH, LOW)
`, `printf("x" "1" "= %d, x" "2" "= %s", x1, x2);
fputs(
  "strncmp(\"abc\\0d\", \"abc\", '\\4') == 0" ": @\n",
  s);
"vers2.h"
"hello";
"hello" ", world"
`)
}

func TestAudit6xExample6_10_5_5_5(t *testing.T) {
	a6xPP(t, `#define t(x,y,z) x ## y ## z
int j[] = { t(1,2,3), t(,4,5), t(6,,7), t(8,9,),
           t(10,,), t(,11,), t(,,12), t(,,) };
`, `int j[] = { 123, 45, 67, 89, 10, 11, 12, };`)
}

func TestAudit6xExample6_10_5_5_7(t *testing.T) {
	a6xPP(t, `#define debug(...)      fprintf(stderr, __VA_ARGS__)
#define showlist(...)   puts(#__VA_ARGS__)
#define report(test, ...) ((test)?puts(#test):\
            printf(__VA_ARGS__))
debug("Flag");
debug("X = %d\n", x);
showlist(The first, second, and third items.);
report(x>y, "x is %d but y is %d", x, y);
`, `fprintf(stderr, "Flag");
fprintf(stderr, "X = %d\n", x);
puts("The first, second, and third items.");
((x>y)?puts("x>y"):
            printf("x is %d but y is %d", x, y));
`)
}

func TestAudit6xExampleHashHash(t *testing.T) {
	a6xPP(t, `#define hash_hash # ## #
#define mkstr(a) # a
#define in_between(a) mkstr(a)
#define join(c, d) in_between(c hash_hash d)
char p[] = join(x, y);
`, `char p[] = "x ## y";`)
}

func TestAudit6xExampleConditional(t *testing.T) {
	a6xPP(t, `#ifdef __STDC__
#define TITLE "ISO C Compilation"
#elifndef __cplusplus
#define TITLE "Non-ISO C Compilation"
#else
#define TITLE "C++ Compilation"
#endif
TITLE
#ifndef __has_c_attribute
#define __has_c_attribute(x) 0
#endif
#if __has_c_attribute(fallthrough)
#define FALLTHROUGH [[fallthrough]]
#elif __has_c_attribute(vendor::fallthrough)
#define FALLTHROUGH [[vendor::fallthrough]]
#else
#define FALLTHROUGH
#endif
a FALLTHROUGH ;
#if __has_include(<optional.h>)
#     include <optional.h>
#     define have_optional 1
#elif __has_include(<experimental/optional.h>)
#     define have_optional 1
#endif
#ifndef have_optional
#     define have_optional 0
#endif
have_optional
`, `"ISO C Compilation" a [[fallthrough]] ; 0`)
}
