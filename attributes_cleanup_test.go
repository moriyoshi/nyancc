package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"strings"
	"testing"
)

func ppText(t *testing.T, source string) string {
	t.Helper()
	tokens, err := frontend.PreprocessSource(source)
	if err != nil {
		t.Fatal(err)
	}
	var parts []string
	for _, tok := range tokens {
		if tok.Kind != frontend.PpNewline && tok.Kind != frontend.PpEOF {
			parts = append(parts, tok.Text)
		}
	}
	return strings.Join(parts, " ")
}

func TestHasAttributeQueries(t *testing.T) {
	const prelude = "#define Q(x) x\n"
	for _, tc := range []struct{ query, want string }{
		{"__has_c_attribute(nyancc::cleanup)", "1"},
		{"__has_c_attribute(gnu::cleanup)", "1"},
		{"__has_c_attribute(nyancc::defer)", "1"},
		{"__has_c_attribute(nyancc::scope)", "1"},
		{"__has_c_attribute(__nyancc__::__cleanup__)", "1"},
		{"__has_c_attribute(gnu::scope)", "0"},
		{"__has_c_attribute(nyancc::nonesuch)", "0"},
		{"__has_c_attribute(vendor::x)", "0"},
		{"__has_c_attribute(deprecated)", "202311L"},
		{"__has_c_attribute(gnu::noinline)", "1"},
		{"__has_c_attribute(gnu::weak)", "0"},
		{"__has_attribute(noinline)", "1"},
		{"__has_attribute(__always_inline__)", "1"},
		{"__has_attribute(cleanup)", "1"},
		{"__has_attribute(__cleanup__)", "1"},
		{"__has_attribute(gnu::unused)", "1"},
		{"__has_attribute(weak)", "0"},
		{"__has_attribute(aligned)", "0"},
		{"__has_attribute(packed)", "0"},
		{"__has_attribute(nonesuch)", "0"},
		{"Q(__has_attribute(format))", "1"},
	} {
		src := prelude + "#if " + tc.query + " == " + tc.want + "\nok\n#else\nbad\n#endif\n"
		if tc.want == "202311L" {
			src = prelude + "#if " + tc.query + " == 202311L\nok\n#else\nbad\n#endif\n"
		}
		if got := ppText(t, src); got != "ok" {
			t.Errorf("%s: want %s, got %q", tc.query, tc.want, got)
		}
	}
	if got := ppText(t, "#ifdef __has_attribute\nok\n#endif\n#if defined(__has_attribute) && defined __has_c_attribute\nok2\n#endif\n"); got != "ok ok2" {
		t.Errorf("__has_attribute is not defined: %q", got)
	}
	// A header idiom that supplies a fallback only when the query is missing.
	if got := ppText(t, "#ifndef __has_attribute\n#define __has_attribute(x) 0\n#endif\n#if __has_attribute(noinline)\nyes\n#endif\n"); got != "yes" {
		t.Errorf("fallback idiom: %q", got)
	}
}

func TestPrefixedAttributeParsing(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   string // substring of the error, empty when valid
	}{
		{`void f(int *); void g(void) { [[nyancc::cleanup(f)]] int x; }`, ""},
		{`void f(int *); void g(void) { [[gnu::cleanup(f)]] int x; }`, ""},
		{`void f(int *); void g(void) { [[__gnu__::__cleanup__(f)]] int x; }`, ""},
		{`void g(void) { [[nyancc::cleanup]] int x; }`, "nyancc::cleanup attribute requires a function identifier argument"},
		{`void g(void) { [[nyancc::cleanup()]] int x; }`, "requires a function identifier argument"},
		{`void g(void) { [[nyancc::cleanup(1)]] int x; }`, "requires a function identifier argument"},
		{`void g(void) { [[nyancc::cleanup(a, b)]] int x; }`, "requires a function identifier argument"},
		{`void g(void) { [[nyancc::cleanup(&f)]] int x; }`, "requires a function identifier argument"},
		{`void g(void) { [[nyancc::cleanup(int)]] int x; }`, "requires a function identifier argument"},
		{`void f(int *); void g(void) { [[nyancc::cleanup(f)]] [[gnu::unused]] int x; }`, ""},
		{`void g(void) { [[nyancc::scope(1)]] for (;0;) ; }`, "does not accept arguments"},
		{`void g(void) { [[nyancc::defer(1)]] ; }`, "does not accept arguments"},
		{`void g(void) { [[nyancc::nonesuch(1)]] int x; }`, ""},
		{`void g(void) { [[gnu::scope(1)]] int x; }`, ""},
		{`int x [[gnu::weak]];`, "unsupported attribute 'weak'; nyancc does not implement it"},
		{`[[gnu::aligned(16)]] int x;`, "unsupported attribute 'aligned'; nyancc does not implement it"},
		{`int x [[gnu::noinline, gnu::used, gnu::format(printf, 1, 2)]];`, ""},
		{`[[gnu::deprecated("m")]] int x;`, ""},
		{`int f(int) [[gnu::noreturn]];`, ""},
		{`[[gnu::unused]] int x; [[gnu::unused]] void f(void);`, ""},
	} {
		_, err := parseUnitTest(t, tc.source)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: unexpected error %v", tc.source, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: want error containing %q, got %v", tc.source, tc.want, err)
		}
	}
}

func TestGNUAttributePositions(t *testing.T) {
	for _, src := range []string{
		`__attribute__((unused)) static int a;`,
		`static __attribute__((unused)) int a;`,
		`static int __attribute__((unused)) a;`,
		`int a __attribute__((unused));`,
		`int a __attribute__((unused)) = 1;`,
		`int a __attribute__((unused)), b __attribute__((used));`,
		`int *p __attribute__((unused));`,
		`int * __attribute__((unused)) p;`,
		`int arr[3] __attribute__((unused));`,
		`int (*fp)(int) __attribute__((unused));`,
		`void f(void) __attribute__((noreturn));`,
		`void f(void) __attribute__((noreturn)); void f(void) { for (;;) ; }`,
		`__attribute__((noinline)) int f(void) { return 1; }`,
		`int f(void) __attribute__((noinline)) { return 1; }`,
		`int __attribute__((noinline)) f(void) { return 1; }`,
		`static inline __attribute__((always_inline)) int f(void) { return 1; }`,
		`int f(int x __attribute__((unused))) { return 1; }`,
		`int f(__attribute__((unused)) int x) { return 1; }`,
		`int f(const char *, ...) __attribute__((format(printf, 1, 2)));`,
		`int f(int *) __attribute__((nonnull(1)));`,
		`int f(void) __attribute__((const)) __attribute__((__pure__, __warn_unused_result__));`,
		`int f(void) __attribute__((__const__));`,
		`int f(void) { __attribute__((unused)) int x = 1; return x; }`,
		`int f(void) { int x __attribute__((unused)) = 1; return x; }`,
		`int f(void) { int __attribute__((unused)) x = 1; return x; }`,
		`int f(int x) { switch (x) { case 1: x++; __attribute__((fallthrough)); case 2: return x; } return 0; }`,
		`int f(int x) { switch (x) { case 1: x++; __attribute__((__fallthrough__)); default: return x; } return 0; }`,
		`int f(int x) { __attribute((unused)) int y = 1; return x; }`,
		`struct __attribute__((unused)) S { int a; };`,
		`struct S { int a __attribute__((unused)); int b; } __attribute__((unused)) s;`,
		`enum __attribute__((unused)) E { A };`,
		`typedef int T __attribute__((unused));`,
		`typedef __attribute__((unused)) int T;`,
		`int f(void) { return sizeof(int __attribute__((unused))); }`,
		`int x __attribute__(());`,
		`int x __attribute__((,unused,));`,
		`int x __attribute__((unknown_gnu_attribute(1, (2), [3], {4})));`,
		`__attribute__((deprecated("m"))) int x;`,
		`int x __attribute__((visibility_not_really));`,
		`int f(void) { L: __attribute__((unused)); goto L; }`,
	} {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestGNUAttributeMalformed(t *testing.T) {
	for _, src := range []string{
		`int x __attribute__((unused);`,
		`int x __attribute__((unused) ;`,
		`int x __attribute__((1));`,
		`int x __attribute__((unused unused));`,
		`int x __attribute__((format(printf, 1);`,
		`void g(void) { int x __attribute__((cleanup)); }`,
		`void g(void) { int x __attribute__((cleanup(1))); }`,
	} {
		if _, err := parseUnitTest(t, src); err == nil {
			t.Errorf("%s: accepted", src)
		}
	}
}
