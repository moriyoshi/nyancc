package nyancc

// Round 5 fuzzer for C23 declaration features: digit separators and binary
// literals, u8/u/U/L character constants, typeof and typeof_unqual, constexpr
// objects, enumerations with fixed underlying types, nullptr and nullptr_t,
// bool/true/false, static_assert and [[attributes]]. Every snippet is a
// translation unit; gcc -std=c2x -pedantic-errors decides accept or reject and
// nyancc must agree (a disagreement is triaged against N3220). Snippets accepted
// by both are combined into one program whose function results must match.

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type fdGen struct {
	r   *rand.Rand
	uid int
}

func (g *fdGen) pick(n int) int { return g.r.Intn(n) }

func (g *fdGen) choice(a ...string) string { return a[g.r.Intn(len(a))] }

const fdPrelude = `#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <limits.h>
#include <stdarg.h>
#define H(x) (h = h * 1099511628211ull + (unsigned long long)(x))
`

// snippet returns the declarations and function f<id> for one test.
func (g *fdGen) snippet(kind int) string {
	g.uid++
	id := g.uid
	var body strings.Builder
	var decl strings.Builder
	fn := func() string {
		return fmt.Sprintf("%sint f%d(void) {\n  unsigned long long h = 14695981039346656037ull;\n%s  return (int)(h ^ (h >> 32));\n}\n", decl.String(), id, body.String())
	}
	switch kind {
	case 0: // numeric literals with separators
		for i := 0; i < 3; i++ {
			lit := g.numeric()
			fmt.Fprintf(&body, "  H(%s); H(sizeof(%s)); H(_Generic(%s, int: 1, unsigned: 2, long: 3, unsigned long: 4, long long: 5, unsigned long long: 6, float: 7, double: 8, long double: 9, default: 10));\n", fdHashable(lit), lit, lit)
		}
	case 1: // character constants
		for i := 0; i < 3; i++ {
			c := g.charConst()
			fmt.Fprintf(&body, "  H(%s); H(sizeof(%s)); H(_Generic(%s, int: 1, unsigned char: 2, char: 3, unsigned short: 4, unsigned int: 5, wchar_t: 6, default: 7));\n", c, c, c)
		}
	case 2: // typeof
		t := g.choice("int", "const int", "volatile int", "_Atomic int", "const volatile char", "int[3]", "int *", "const int *const", "double (*)[2]", "int (*)(int)", "struct S", "void *", "long double _Complex", "bool", "unsigned char", "enum E : short")
		fmt.Fprintf(&decl, "struct S%d { int a; double b; };\n", id)
		t = strings.ReplaceAll(t, "struct S", fmt.Sprintf("struct S%d", id))
		if strings.Contains(t, "enum E") {
			t = strings.ReplaceAll(t, "enum E : short", "int")
		}
		fmt.Fprintf(&body, "  typeof(%s) a; typeof_unqual(%s) b; typeof(a) *pa = &a; typeof(&b) pb = &b;\n", t, t)
		fmt.Fprintf(&body, "  H(sizeof a); H(sizeof b); H(sizeof *pa); H(sizeof(typeof(pb))); H(_Alignof(typeof(a)));\n")
		fmt.Fprintf(&body, "  H(_Generic(a, int: 1, char: 2, default: 3)); H(_Generic(&a, const int *: 1, int *: 2, volatile int *: 3, default: 4)); H(_Generic(&b, const int *: 1, int *: 2, default: 4));\n")
		fmt.Fprintf(&body, "  typeof(1 ? a : a) c = 0; (void)c; H(sizeof(typeof(sizeof a))); H(sizeof(typeof((char)1 + (char)1)));\n")
		switch g.pick(6) {
		case 0:
			fmt.Fprintf(&body, "  typeof(typeof(a)) d; H(sizeof d);\n")
		case 1:
			fmt.Fprintf(&decl, "typeof(int(int)) g%d; int g%d(int x) { return x + 1; }\n", id, id)
			fmt.Fprintf(&body, "  H(g%d(%d));\n", id, g.pick(10))
		case 2:
			fmt.Fprintf(&body, "  int n = %d; typeof(int[n]) v; H(sizeof v);\n", 1+g.pick(6))
		case 3:
			fmt.Fprintf(&body, "  struct { int bf : 3; } s; typeof(s.bf) q; (void)q;\n") // constraint violation
		case 4:
			fmt.Fprintf(&body, "  int i = 0; H(sizeof(typeof(i++))); H(i);\n")
		default:
			fmt.Fprintf(&body, "  typeof(void) *vp = 0; typeof(void (*)(void)) fp = 0; H(vp == 0); H(fp == 0);\n")
		}
	case 3: // constexpr
		g.constexprSnippet(&decl, &body, id)
	case 4: // enums
		g.enumSnippet(&decl, &body, id)
	case 5: // nullptr
		g.nullptrSnippet(&decl, &body, id)
	case 6: // bool
		v := g.choice("5", "0", "-1", "0.5", "0.0", "'a'", "nullptr", "(char *)0", "1u", "2.5f")
		fmt.Fprintf(&body, "  bool b = %s; H(b); b++; H(b); b--; H(b); --b; H(b); b = !b; H(b); b += 2; H(b); b <<= 1; H(b);\n", v)
		fmt.Fprintf(&body, "  _Bool c = true + true; H(c); H(true + false); H(sizeof(bool) == sizeof(_Bool)); H(_Generic(true, bool: 1, int: 2)); H(false == 0);\n")
		fmt.Fprintf(&body, "  bool arr[3] = {true, 2, 0}; H(arr[0] + arr[1] + arr[2]); H((bool)0.1); H((bool)(float)0.0); bool d = %s; H(d);\n", g.choice("1 > 2", "1 < 2", "(void *)0", "(void *)8"))
	case 7: // static_assert
		g.staticAssert(&decl, &body, id)
	default: // attributes
		g.attributes(&decl, &body, id)
	}
	return fn()
}

func (g *fdGen) digits(n int, alphabet string) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteByte(alphabet[g.pick(len(alphabet))])
	}
	return b.String()
}

// sep inserts separators; bad ones are placed in forbidden positions.
func (g *fdGen) sep(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		b.WriteByte(s[i])
		if i < len(s)-1 && g.pick(3) == 0 {
			b.WriteByte('\'')
		}
	}
	return b.String()
}

func (g *fdGen) numeric() string {
	suffix := func(opts ...string) string { return opts[g.pick(len(opts))] }
	var s string
	switch g.pick(9) {
	case 0:
		s = g.sep(g.digits(1+g.pick(12), "123456789")) + suffix("", "u", "l", "ul", "ll", "ull", "LL")
	case 1:
		s = "0x" + g.sep(g.digits(1+g.pick(8), "0123456789abcdefABCDEF")) + suffix("", "u", "ull", "l")
	case 2:
		s = g.choice("0b", "0B") + g.sep(g.digits(1+g.pick(20), "01")) + suffix("", "u", "ll", "ull")
	case 3:
		s = "0" + g.sep(g.digits(1+g.pick(6), "01234567")) + suffix("", "u", "l")
	case 4:
		s = g.sep(g.digits(1+g.pick(4), "123456789")) + "." + g.sep(g.digits(1+g.pick(4), "0123456789")) + suffix("", "f", "L") // 1'0.5'0
	case 5:
		s = g.digits(1, "123456789") + g.choice("e", "E") + g.choice("", "+", "-") + g.sep(g.digits(1+g.pick(2), "0123456789")) + suffix("", "f", "L")
	case 6:
		s = "0x" + g.sep(g.digits(1+g.pick(3), "0123456789abcdef")) + "." + g.sep(g.digits(1+g.pick(3), "0123456789abcdef")) + "p" + g.choice("", "-") + g.sep(g.digits(1, "0123456789")) + suffix("", "f", "L")
	case 7:
		// malformed on purpose
		s = g.choice("1''0", "'1", "1'", "0x'1", "0b'1", "0b102", "0b", "1'.5", "1.'5", "0x1'p3", "1e'5", "1e5'", "09", "0b1'", "1'u", "1'000'", "08.5", "0x1.8", "0b1.0", "1_000", "0'1", "0'", "00'7", "1.5'f", "0xg", "0b1e2", "1'e2", "1p3")
	default:
		s = g.sep(g.digits(1+g.pick(6), "0123456789")) + g.choice("", "u", "z", "uz", "zu", "ZU", "i", "d", "f", "df", "dd", "dl")
	}
	return "(" + s + ")"
}

func (g *fdGen) charConst() string {
	switch g.pick(8) {
	case 0:
		return g.choice("u8'a'", "u8'\\n'", "u8'\\x41'", "u8'\\101'", "u8'\\0'", "u8'\\xff'", "u8'\\x7f'", "u8'\\''", "u8'\"'", "u8'\\\\'")
	case 1:
		return g.choice("u8'ab'", "u8''", "u8'é'", "u8'\\u00e9'", "u8'\\u0041'", "u8'\\x100'", "u8'\\400'", "u8'\U0001F600'", "u8'\\x80'", "u8'\\u007f'", "u8'\\U00000041'")
	case 2:
		return g.choice("u'a'", "u'\\x1234'", "u'é'", "u'\\u20ac'", "u'€'", "u'\\xffff'", "u'\\x10000'")
	case 3:
		return g.choice("u'\U0001F600'", "u'\\U0001F600'", "u'ab'", "u''", "u'\\ud800'", "u'\\U0000d800'", "U'\\ud800'")
	case 4:
		return g.choice("U'a'", "U'\\x10ffff'", "U'\U0001F600'", "U'\\U0001F600'", "U'\\x110000'", "U'\\U00110000'", "U'ab'", "U'é'")
	case 5:
		return g.choice("L'a'", "L'\\xffff'", "L'€'", "L'\\u20ac'", "L'\\x7fffffff'", "L'ab'", "L'\\xffffffff'")
	case 6:
		return g.choice("'a'", "'ab'", "'\\n'", "'\\377'", "'\\xff'", "'abcd'", "'é'", "'\\400'", "'\\x100'", "''")
	}
	return g.choice("u8'\\a'", "u8'\\v'", "u8'\\?'", "u8'\\e'", "u8'\\8'", "'\\q'", "u8'\\u{41}'", "u8'\\o{101}'", "u8'\\x{41}'")
}

func (g *fdGen) constexprSnippet(decl, body *strings.Builder, id int) {
	switch g.pick(12) {
	case 0:
		fmt.Fprintf(decl, "constexpr int a%d = %d; constexpr int b%d = a%d * 2 + 1; constexpr long c%d = (long)b%d << 3;\n", id, g.pick(100), id, id, id, id)
		fmt.Fprintf(body, "  int arr[b%d]; H(sizeof arr); H(c%d); switch (3) { case b%d - a%d * 2 + 2: H(1); break; default: H(2); }\n  _Static_assert(b%d > a%d, \"x\");\n", id, id, id, id, id, id)
	case 1:
		fmt.Fprintf(decl, "struct P%d { int i; double d; char c; };\nconstexpr struct P%d s%d = { %d, 2.5, 'x' };\n", id, id, id, g.pick(9)+1)
		fmt.Fprintf(body, "  int arr[s%d.i]; H(sizeof arr); H(s%d.d * 2); H(s%d.c);\n  static_assert(s%d.i > 0);\n", id, id, id, id)
	case 2:
		fmt.Fprintf(decl, "constexpr unsigned char u%d = %s;\n", id, g.choice("255", "256", "-1", "'a'", "1.0", "true", "0x100", "UCHAR_MAX"))
		fmt.Fprintf(body, "  H(u%d);\n", id)
	case 3:
		fmt.Fprintf(decl, "constexpr int *p%d = %s;\nconstexpr bool t%d = %s;\n", id, g.choice("nullptr", "0", "(int *)0", "(int *)8"), id, g.choice("true", "false", "1 < 2", "nullptr", "1.5"))
		fmt.Fprintf(body, "  H(p%d == 0); H(t%d);\n", id, id)
	case 4:
		fmt.Fprintf(decl, "static int g%d;\nconstexpr int *p%d = &g%d;\n", id, id, id)
		fmt.Fprintf(body, "  H(p%d == &g%d);\n", id, id)
	case 5:
		fmt.Fprintf(body, "  constexpr int k = %d; int x = k; x++; H(x);\n  %s;\n", g.pick(50), g.choice("k = 1", "k++", "(void)&k", "int *q = &k", "const int *q = &k", "int a[k + 1]; (void)a"))
	case 6:
		fmt.Fprintf(decl, "%s;\n", strings.NewReplacer("@x", fmt.Sprintf("x%d", id), "@y", fmt.Sprintf("y%d", id)).Replace(g.choice("constexpr int @x = rand_()", "constexpr volatile int @x = 1", "constexpr _Atomic int @x = 1", "extern constexpr int @x = 1", "thread_local constexpr int @x = 1", "constexpr static int @x = 1", "static constexpr int @x = 1", "constexpr const int @x = 1", "constexpr int @x", "typedef constexpr int T", "constexpr auto @x = 1.5", "constexpr auto @x = 'c'", "constexpr register int @x = 1")))
		fmt.Fprintf(body, "  H(1);\n")
	case 7:
		fmt.Fprintf(decl, "constexpr int arr%d[3] = { 1, 2, 3 };\n", id)
		fmt.Fprintf(body, "  H(arr%d[1]); int sz[arr%d[2]]; H(sizeof sz);\n", id, id)
	case 8:
		fmt.Fprintf(decl, "constexpr double d%d = %s; constexpr float f%d = %s;\n", id, g.choice("0.1", "1e308 * 10", "1.0 / 3", "0x1p-1074", "3"), id, g.choice("0.5f", "0.1f", "1.0f / 3", "3.4e38f * 10", "0.1"))
		fmt.Fprintf(body, "  H(d%d > 0); H(f%d > 0);\n", id, id)
	case 9:
		fmt.Fprintf(body, "  int n = 3; constexpr int k = %s; H(k);\n", g.choice("n", "sizeof(int)", "(int)sizeof(int[3])", "'a'", "n + 1", "__LINE__", "(1, 2)", "1 ? 2 : n", "(int)3.9", "INT_MAX + 1", "-1u"))
	case 10:
		fmt.Fprintf(decl, "constexpr int f%d(void) { return 1; }\n", id) // constexpr on a function is invalid in C23
		fmt.Fprintf(body, "  H(1);\n")
	default:
		fmt.Fprintf(decl, "enum E%d { EA%d = %d };\nconstexpr enum E%d e%d = EA%d;\nconstexpr int arr%d[2] = { EA%d, 2 };\n", id, id, g.pick(5), id, id, id, id, id)
		fmt.Fprintf(body, "  H(e%d); H(arr%d[0]);\n", id, id)
	}
}

func (g *fdGen) enumSnippet(decl, body *strings.Builder, id int) {
	under := g.choice("char", "signed char", "unsigned char", "short", "unsigned short", "int", "unsigned", "long", "unsigned long", "long long", "unsigned long long", "bool", "_Bool", "uint8_t", "int64_t", "wchar_t", "size_t")
	vals := []string{"0", "1", "-1", "127", "128", "255", "256", "32767", "32768", "65535", "65536", "2147483647", "2147483648", "4294967295", "4294967296", "9223372036854775807", "9223372036854775808", "-128", "-129", "-2147483648", "-2147483649", "UCHAR_MAX", "SCHAR_MIN", "(unsigned char)255", "sizeof(int)", "'a'", "true"}
	switch g.pick(8) {
	case 0, 1, 2:
		var b strings.Builder
		n := 1 + g.pick(4)
		for i := 0; i < n; i++ {
			if i > 0 {
				b.WriteString(", ")
			}
			if g.pick(2) == 0 {
				fmt.Fprintf(&b, "V%d_%d = %s", id, i, vals[g.pick(len(vals))])
			} else {
				fmt.Fprintf(&b, "V%d_%d", id, i)
			}
		}
		fmt.Fprintf(decl, "enum E%d : %s { %s };\n", id, under, b.String())
		fmt.Fprintf(body, "  enum E%d e = V%d_0; H(sizeof e); H(sizeof(enum E%d) == sizeof(%s)); H(_Generic(e, %s: 1, default: 2)); H(_Generic(V%d_0, enum E%d: 1, default: 2)); H(e);\n  H(_Generic((enum E%d)0, enum E%d: 3, default: 4)); H(sizeof(V%d_0));\n", id, id, id, under, under, id, id, id, id, id)
	case 3:
		fmt.Fprintf(decl, "enum E%d : %s;\nenum E%d : %s { A%d = 1 };\n", id, under, id, g.choice(under, under, "int", "short", "unsigned"), id)
		fmt.Fprintf(body, "  H(sizeof(enum E%d)); H(A%d);\n", id, id)
	case 4:
		fmt.Fprintf(decl, "enum E%d : %s;\nenum E%d { A%d = 1 };\n", id, under, id, id)
		fmt.Fprintf(body, "  H(A%d);\n", id)
	case 5:
		fmt.Fprintf(decl, "enum E%d { A%d = %s, B%d };\n", id, id, vals[g.pick(len(vals))], id)
		fmt.Fprintf(body, "  H(sizeof(enum E%d)); H(A%d); H(B%d); H(sizeof(A%d)); H(_Generic(A%d, int: 1, default: 5));\n", id, id, id, id, id)
	case 6:
		fmt.Fprintf(decl, "enum E%d : %s { A%d, B%d = A%d + 1, C%d = B%d * 2 };\nstruct S%d { enum E%d f : 3; };\n", id, under, id, id, id, id, id, id, id)
		fmt.Fprintf(body, "  struct S%d s = { B%d }; H(s.f); H(C%d); typedef enum E%d T; H(sizeof(T)); switch ((T)A%d) { case A%d: H(1); break; case C%d: H(2); break; default: H(3); }\n", id, id, id, id, id, id, id)
	default:
		fmt.Fprintf(decl, "enum %s { A%d, B%d };\nenum E%d : %s { X%d = %s };\n", g.choice("E"+fmt.Sprint(id)+" : "+under, ": "+under, ": long long", ": char"), id, id, id, under, id, vals[g.pick(len(vals))])
		fmt.Fprintf(body, "  H(A%d); H(X%d);\n", id, id)
	}
}

func (g *fdGen) nullptrSnippet(decl, body *strings.Builder, id int) {
	fmt.Fprintf(decl, "static int tg%d; static int take%d(void *p) { return p == 0; } static int takenp%d(nullptr_t p) { return p == nullptr; }\nstatic int var%d(int n, ...) { va_list ap; va_start(ap, n); void *p = va_arg(ap, void *); va_end(ap); return p == 0; }\n", id, id, id, id)
	for i := 0; i < 4; i++ {
		fmt.Fprintf(body, "  %s;\n", g.choice(
			"H(sizeof(nullptr_t) == sizeof(void *)); H(_Alignof(nullptr_t) == _Alignof(void *))",
			"nullptr_t n = nullptr; H(n == nullptr); H(n == 0); void *p = n; H(p == 0); int *q = n; H(q == nullptr); bool b = n; H(b)",
			"bool b = nullptr; H(b); bool c = (bool)nullptr; H(c)",
			fmt.Sprintf("H(take%d(nullptr)); H(takenp%d(nullptr)); H(var%d(0, nullptr)); H(var%d(0, (void *)0))", id, id, id, id),
			"H(nullptr ? 1 : 2); H(!nullptr); H(nullptr && 1); H(nullptr || 1)",
			"H(_Generic(nullptr, nullptr_t: 1, void *: 2, default: 3)); H(sizeof(typeof(nullptr)))",
			"int x = nullptr; H(x)",
			"H((int)nullptr)",
			"H((long)nullptr)",
			"H(nullptr + 1)",
			"H(*nullptr)",
			"nullptr_t n = 0; H(n == nullptr)",
			"nullptr_t n = (void *)0; H(n == nullptr)",
			"nullptr_t n = nullptr; n = 1; H(1)",
			"int *p = (int *)nullptr; char *q = (char *)nullptr; H(p == 0 && q == 0)",
			"nullptr_t n = nullptr; nullptr_t m = n; H(m == n); H(n != m); H(&n == &m)",
			"H(nullptr < nullptr)",
			"void (*fp)(void) = nullptr; H(fp == nullptr); const char *s = nullptr; H(s == nullptr)",
			"struct { nullptr_t n; int i; } s = { nullptr, 3 }; H(sizeof s); H(s.n == nullptr); H(s.i)",
			"nullptr_t n = nullptr; H(n ? 1 : 2); H(1 ? n : nullptr); void *p = 1 ? nullptr : (void *)0; H(p == 0)",
			"int *ip = 0; H((1 ? nullptr : ip) == 0); H(sizeof(1 ? nullptr : ip))",
			"H((intptr_t)(void *)nullptr)",
			"H(nullptr == (void *)0); H((int *)0 == nullptr)"))
	}
}

func (g *fdGen) staticAssert(decl, body *strings.Builder, id int) {
	cond := g.choice("1", "0", "1 == 1", "2 > 3", "sizeof(int) == 4", "sizeof(long) >= sizeof(int)", "CHAR_BIT == 8", "(1 ? 2 : 3) == 2", "sizeof(void *) == 8", "1.0 > 0", "true", "false", "nullptr", "(void *)0", "'a' == 97", "__LINE__ > 0", "id_unknown", "sizeof(struct Inc)", "0 && (1 / 0)", "1 || (1 / 0)", "(int)(1 + 1) == 2", "_Generic(1, int: 1, default: 0)", "1,1", "_Alignof(max_align_t) >= 8", "UINT_MAX > 0", "-1 < 0u")
	msg := g.choice(`, "msg"`, "", `, "a" "b"`, `, ""`, `, 1`, `, u8"x"`, `, L"wide"`, `, "msg",`, `, "x" 1`)
	switch g.pick(4) {
	case 0:
		fmt.Fprintf(decl, "_Static_assert(%s%s);\n", cond, msg)
	case 1:
		fmt.Fprintf(decl, "static_assert(%s%s);\n", cond, msg)
	case 2:
		fmt.Fprintf(decl, "struct S%d { int a; static_assert(%s%s); int b; };\n", id, cond, msg)
	default:
		fmt.Fprintf(body, "  static_assert(%s%s);\n  { _Static_assert(%s%s); }\n", cond, msg, cond, msg)
	}
	fmt.Fprintf(body, "  H(1);\n")
}

func (g *fdGen) attributes(decl, body *strings.Builder, id int) {
	std := []string{"deprecated", "deprecated(\"why\")", "deprecated(1)", "deprecated(\"a\" \"b\")", "fallthrough", "maybe_unused", "nodiscard", "nodiscard(\"use it\")", "noreturn", "_Noreturn", "unsequenced", "reproducible", "__deprecated__", "__maybe_unused__", "__nodiscard__", "__noreturn__", "__fallthrough__", "gnu::unused", "gnu::unknown_attr", "vendor::thing(1, (2, [3]), {4})", "gnu::__unused__", "__gnu__::unused", "std::deprecated", "unknown", "unknown(1 2 3)", "deprecated(\"x\"), maybe_unused", "", "maybe_unused, unsequenced", "noreturn(1)", "maybe_unused(\"x\")", "fallthrough(1)", "gnu::noinline", "deprecated, deprecated", "gnu::", "a::b::c", "::x"}
	a := func() string { return "[[" + std[g.pick(len(std))] + "]]" }
	ctx := g.pick(24)
	switch ctx {
	case 0:
		fmt.Fprintf(decl, "%s int v%d;\n", a(), id)
	case 1:
		fmt.Fprintf(decl, "int v%d %s;\n", id, a())
	case 2:
		fmt.Fprintf(decl, "%s void fn%d(void);\n", a(), id)
	case 3:
		fmt.Fprintf(decl, "void fn%d(void) %s;\n", id, a())
	case 4:
		fmt.Fprintf(decl, "void fn%d %s (void) { }\n", id, a())
	case 5:
		fmt.Fprintf(decl, "struct %s S%d { int a %s; %s int b; };\n", a(), id, a(), a())
	case 6:
		fmt.Fprintf(decl, "enum %s E%d { A%d %s, B%d %s = 3 };\n", a(), id, id, a(), id, a())
	case 7:
		fmt.Fprintf(decl, "typedef int %s T%d; typedef %s int U%d;\n", a(), id, a(), id)
	case 8:
		fmt.Fprintf(decl, "int fn%d(%s int p, int q %s) { return p; }\n", id, a(), a())
	case 9:
		fmt.Fprintf(body, "  switch (1) { case 1: H(1); %s; case 2: H(2); }\n", a())
	case 10:
		fmt.Fprintf(body, "  %s H(1);\n  %s ;\n", a(), a())
	case 11:
		fmt.Fprintf(body, "  goto L%d;\n  %s L%d: H(1);\n", id, a(), id)
	case 12:
		fmt.Fprintf(body, "  %s { H(1); }\n  %s if (1) H(2);\n  %s for (;0;) ;\n", a(), a(), a())
	case 13:
		fmt.Fprintf(body, "  int x %s = 1; %s int y = 2; H(x + y);\n", a(), a())
	case 14:
		fmt.Fprintf(decl, "union %s U%d { int a; } %s u%d;\n", a(), id, a(), id)
	case 15:
		fmt.Fprintf(decl, "%s %s int v%d;\nint %s * %s p%d;\n", a(), a(), id, a(), a(), id)
	case 16:
		fmt.Fprintf(body, "  int arr[3] %s; int (*p)[3] %s = &arr; H(sizeof arr); (void)p;\n", a(), a())
	case 17:
		fmt.Fprintf(decl, "[[]] int e%d; int [[]] f%d; [[]] [[]] int g%d;\n", id, id, id)
	case 18:
		fmt.Fprintf(decl, "%s;\n", a())
	case 19:
		fmt.Fprintf(body, "  H(1); %s return 0;\n", a())
	case 20:
		fmt.Fprintf(decl, "struct S%d { %s int a, b %s; %s };\n", id, a(), a(), a())
	case 21:
		fmt.Fprintf(body, "  for (int i %s = 0; i < 1; i++) H(i);\n", a())
	case 22:
		fmt.Fprintf(decl, "int v%d, %s w%d;\nvoid g%d(void) %s, h%d(void);\n", id, a(), id, id, a(), id)
	default:
		fmt.Fprintf(body, "  switch (1) { %s case 1: H(1); }\n  do %s H(1); while (0);\n", a(), a())
	}
	fmt.Fprintf(body, "  H(%d);\n", id)
}

func fdGcc(dir string, src string) (bool, string) {
	p := filepath.Join(dir, "s.c")
	os.WriteFile(p, []byte(src), 0o644)
	o, err := exec.Command(gccPath, "-std=c2x", "-fsyntax-only", "-pedantic-errors", "-Wno-deprecated-declarations", "-Werror=discarded-qualifiers", "-Werror=incompatible-pointer-types", "-Werror=int-conversion", "-Werror=pointer-arith", p).CombinedOutput()
	return err == nil, string(o)
}

// fdKnown lists snippet shapes where gcc 13 and N3220 disagree, with the
// reason; a disagreement matching one is counted but not reported.
var fdKnown = []struct{ contains, why string }{}

func TestFuzzDecl(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	if gccErr != nil {
		t.Skip("no gcc")
	}
	n := fuzzCount(6)
	base := fuzzSeedBase()
	dir := t.TempDir()
	st := &fzxStats{}
	total, agreeAccept, agreeReject, disagree := 0, 0, 0, 0
	kinds := [9]int{}
	for seed := int64(0); seed < int64(n); seed++ {
		seed := seed + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			g := &fdGen{r: rand.New(rand.NewSource(seed + 150000)), uid: int(seed%100000) * 100}
			var accepted []string
			var names []string
			for k := 0; k < 20; k++ {
				kind := g.pick(8)
				kinds[kind]++
				snip := g.snippet(kind)
				src := fdPrelude + snip
				total++
				gok, gout := fdGcc(dir, src)
				jerr := fgCompileNyancc(src)
				switch {
				case gok && jerr == nil:
					agreeAccept++
					accepted = append(accepted, snip)
					names = append(names, fmt.Sprintf("f%d", g.uid))
				case !gok && jerr != nil:
					agreeReject++
				default:
					disagree++
					t.Errorf("kind %d: gcc accepts=%v, nyancc error=%v\n%s\ngcc: %.300s", kind, gok, jerr, src, gout)
				}
			}
			if len(accepted) > 0 {
				// the accepted snippets, with their declarations kept together
				src := fdPrelude + strings.Join(accepted, "")
				fzxCompare(t, st, fuzzBatch{source: src, names: names}, "")
			}
		})
	}
	t.Logf("%d snippets: %d accepted by both, %d rejected by both, %d disagreements; %d programs; kinds %v", total, agreeAccept, agreeReject, disagree, st.programs, kinds)
	st.report(t, "decl")
}

// fdHashable keeps a floating literal in range of the unsigned long long cast
// H applies. An out-of-range long double to integer conversion is undefined
// and differs by target: arm64 saturates, x87 gives the integer indefinite,
// and gcc folds constants to ULLONG_MAX but converts at run time to 0.
func fdHashable(lit string) string {
	l := strings.ToLower(lit)
	hex := strings.HasPrefix(l, "0x")
	if (hex && !strings.ContainsAny(l, ".p")) || (!hex && !strings.ContainsAny(l, ".e")) {
		return lit
	}
	return "(" + lit + " < 1e18L ? " + lit + " : 0)"
}
