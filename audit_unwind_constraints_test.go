package nyancc

import "github.com/nyanjit/nyancc/internal/frontend"

// Constraint matrix data for the nyancc extensions of docs/DESIGN-unwind.md
// (clean-up attribute, defer, nyancc::scope, GNU attribute syntax). The rows use
// the section numbers of that design as their clause. They are not N3220
// constraints, so they are not part of requiredConstraints.

const tryPre = "#include <stdunwind.h>\nunwind_tag(int) E;\nstruct P { int line; char msg[8]; };\nunwind_tag(struct P) PE;\nunwind_tag(void) V;\n"

const ctxPre = "#include <ucontext.h>\n"

const sigPre = "#include <signal.h>\n#include <stdio.h>\n#include <stdlib.h>\n#include <string.h>\n#include <errno.h>\n"

const unwindClean = "static int trace;\nstatic void rec(int *p) { trace = trace * 10 + *p; }\n"

var constraintRowsUnwind = []constraintRow{
	{"nyancc 2.1 attribute", 1, "cleanup takes exactly one identifier argument", []probe{
		{src: "void c(int *);\nint f(void) { [[nyancc::cleanup]] int x = 0; return 1; }\n"},
		{src: "void c(int *);\nint f(void) { [[nyancc::cleanup()]] int x = 0; return 1; }\n"},
		{src: "void c(int *);\nint f(void) { [[nyancc::cleanup(1)]] int x = 0; return 1; }\n"},
		{src: "void c(int *);\nint f(void) { [[gnu::cleanup(c, c)]] int x = 0; return 1; }\n"},
		{src: "void c(int *);\nint f(void) { [[gnu::cleanup(&c)]] int x = 0; return 1; }\n"},
		{src: "void c(int *);\nint f(void) { int x __attribute__((cleanup)) = 0; return 1; }\n"},
	}, []probe{
		{src: "void c(int *p) {}\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "void c(int *p) {}\nint f(void) { [[gnu::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "void c(int *p) {}\nint f(void) { int x __attribute__((__cleanup__(c))) = 0; return 1; }\n"},
	}},
	{"nyancc 2.1 attribute", 2, "nyancc::scope and nyancc::defer take no argument", []probe{
		{src: "int f(void) { [[nyancc::scope(1)]] for (int i = 0; i < 1; i++) ; return 1; }\n"},
		{src: "int f(void) { [[nyancc::defer(1)]] ; return 1; }\n"},
	}, []probe{
		{src: "int f(void) { [[nyancc::scope]] for (int i = 0; i < 1; i++) ; return 1; }\n"},
		{src: "int f(void) { [[nyancc::nonesuch(1)]] int x = 0; return 1; }\n"},
	}},
	{"nyancc 5a gnu", 1, "__attribute__ is accepted in every declaration position", []probe{
		{src: "int x __attribute__((unused;\n" + one},
		{src: "int x __attribute__((unused) ;\n" + one},
		{src: "int x __attribute__((1));\n" + one},
		{src: "int x __attribute__((format(printf, 1);\n" + one},
	}, []probe{
		{src: "__attribute__((unused)) static int a;\nstatic int __attribute__((unused)) b;\nint c __attribute__((__unused__)), d __attribute((used));\n" + one},
		{src: "void k(void) __attribute__((noreturn));\nint m(const char *, ...) __attribute__((format(printf, 1, 2)));\nint n(int x __attribute__((unused))) { return 1; }\n__attribute__((noinline)) int p(void) { return 1; }\n" + one},
		{src: "struct __attribute__((unused)) S { int a __attribute__((unused)); };\nenum __attribute__((unused)) E { A };\ntypedef int T __attribute__((unused));\n" + one},
		{src: "int f(void) { int x = 0; switch (x) { case 0: x++; __attribute__((fallthrough)); default: return 1; } }\n"},
	}},
	{"nyancc 5a gnu", 2, "GNU attributes with layout or linkage semantics nyancc lacks are an error naming the attribute", []probe{
		{src: "int x __attribute__((aligned(16)));\n" + one},
		{src: "struct S { char c; int i; } __attribute__((packed));\n" + one},
		{src: "int x __attribute__((weak));\n" + one},
		{src: "int g(void);\nint h(void) __attribute__((alias(\"g\")));\n" + one},
		{src: "__attribute__((constructor)) void g(void) {}\n" + one},
		{src: "__attribute__((destructor)) void g(void) {}\n" + one},
		{src: "int x __attribute__((section(\".mine\")));\n" + one},
		{src: "int x __attribute__((visibility(\"hidden\")));\n" + one},
		{src: "typedef int w __attribute__((mode(DI)));\n" + one},
		{src: "[[gnu::weak]] int x;\n" + one},
	}, []probe{
		{src: "int x __attribute__((used, unused, noinline, always_inline, cold, hot, const, pure, malloc, warn_unused_result, may_alias, nonnull, deprecated, noreturn));\n" + one},
	}},
	{"nyancc 5a gnu", 3, "__has_attribute is defined and agrees with what is accepted", []probe{
		{src: "#if __has_attribute(noinline) && __has_attribute(cleanup)\n#error supported attributes are reported\n#endif\n" + one},
	}, []probe{
		{src: "#ifdef __has_attribute\n#if __has_attribute(noinline) && __has_attribute(__cleanup__) && !__has_attribute(weak) && !__has_attribute(aligned) && !__has_attribute(packed)\n" + one + "#endif\n#endif\n"},
		{src: "#if __has_c_attribute(nyancc::cleanup) && __has_c_attribute(gnu::cleanup) && __has_c_attribute(nyancc::defer) && __has_c_attribute(nyancc::scope) && !__has_c_attribute(vendor::x)\n" + one + "#endif\n"},
	}},
	{"nyancc 2.1 cleanup", 1, "the cleanup function is a declared function taking exactly one pointer to the object's type and returning void", []probe{
		{src: "int f(void) { [[nyancc::cleanup(nonesuch)]] int x = 0; return 1; }\n"},
		{src: "int v;\nint f(void) { [[nyancc::cleanup(v)]] int x = 0; return 1; }\n"},
		{src: "void (*fp)(int *);\nint f(void) { [[nyancc::cleanup(fp)]] int x = 0; return 1; }\n"},
		{src: "void c(int *p, int q);\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "void c(void);\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "void c(int *, ...);\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "int c(int *p);\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "void c(int p);\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "void c(long *p);\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "void c(const int *p);\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "void c(int *p);\nint f(void) { const int x [[nyancc::cleanup(c)]] = 0; return 1; }\n"},
		{src: "void c(volatile int *p);\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "void c(void *p);\nint f(void) { const int x [[nyancc::cleanup(c)]] = 0; return 1; }\n"},
		{src: "void c(int **p);\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "struct S { int a; };\nvoid c(struct S *p);\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "typedef int T;\nint f(void) { [[nyancc::cleanup(T)]] int x = 0; return 1; }\n"},
		{src: "#define BAD(fn) [[nyancc::cleanup(fn)]]\nint f(void) { BAD(missing) int x = 0; return 1; }\n"},
	}, []probe{
		{src: "static void c(int *p) {}\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "static void c(void *p) {}\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "static void c(const int *p) {}\nint f(void) { [[nyancc::cleanup(c)]] const int x = 0; return 1; }\n"},
		{src: "static void c(volatile int *p) {}\nint f(void) { [[nyancc::cleanup(c)]] volatile int x = 0; return 1; }\n"},
		{src: "static void c(const void *p) {}\nint f(void) { [[nyancc::cleanup(c)]] int x = 0; return 1; }\n"},
		{src: "struct S { int a; };\nstatic void c(struct S *p) {}\nint f(void) { [[nyancc::cleanup(c)]] struct S s = {1}; return 1; }\n"},
		{src: "static void c(int (*p)[3]) {}\nint f(void) { [[nyancc::cleanup(c)]] int a[3] = {1, 2, 3}; return 1; }\n"},
		{src: "static void c(int **p) {}\nint f(void) { int *q = 0; [[nyancc::cleanup(c)]] int *z = q; return 1; }\n"},
		{src: "typedef long L;\nstatic void c(L *p) {}\nint f(void) { [[nyancc::cleanup(c)]] long x = 0; return 1; }\n"},
		{src: "static void c(long *p) {}\nint f(void) { [[nyancc::cleanup(c)]] auto x = 5L; return 1; }\n"},
		{src: "static void c(int (*p)[]) {}\nint f(void) { int n = 3; int v[n] __attribute__((cleanup(c))); return 1; }\n"},
		{src: "static int g;\nstatic void c(int *p) { g = 1; }\nint f(void) { { [[nyancc::cleanup(c)]] int x = 0; } return g; }\n"},
	}},
	{"nyancc 2.1 cleanup", 2, "cleanup applies only to automatic block-scope objects", []probe{
		{src: "static void c(int *p) {}\n[[nyancc::cleanup(c)]] int g;\n" + one},
		{src: "static void c(int *p) {}\nint g [[nyancc::cleanup(c)]];\n" + one},
		{src: "static void c(int *p) {}\nint f(void) { static int x [[nyancc::cleanup(c)]]; return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { [[nyancc::cleanup(c)]] static int x; return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { static _Thread_local int x [[nyancc::cleanup(c)]]; return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { extern int x [[nyancc::cleanup(c)]]; return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { register int x [[nyancc::cleanup(c)]] = 0; return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { typedef int T [[nyancc::cleanup(c)]]; return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { int g(void) [[nyancc::cleanup(c)]]; return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { [[nyancc::cleanup(c)]] int g(void); return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { constexpr int x [[nyancc::cleanup(c)]] = 1; return 1; }\n"},
		{src: "static void c(int *p) {}\nstruct S { int a [[nyancc::cleanup(c)]]; };\n" + one},
		{src: "static void c(int *p) {}\nint f(void) { [[nyancc::cleanup(c)]] return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { [[nyancc::cleanup(c)]] ; return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { [[nyancc::cleanup(c)]]: return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { int x [[nyancc::cleanup(c)]] [[nyancc::cleanup(c)]]; return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { int x [[gnu::cleanup(c)]] __attribute__((cleanup(c))); return 1; }\n"},
		{src: "static void c(int *p) {}\nint a[3] [[nyancc::cleanup(c)]];\n" + one},
		{src: "static void c(int *p) {}\nint f(void) { int a[3] [[nyancc::cleanup(c)]]; return 1; }\n"},
	}, []probe{
		{src: "static void c(int *p) {}\nint f(void) { for ([[nyancc::cleanup(c)]] int i = 0; i < 2; i++) ; return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { switch (1) { case 1: { [[nyancc::cleanup(c)]] int x = 0; } } return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { [[nyancc::cleanup(c)]] auto x = 1; [[nyancc::cleanup(c)]] int y [[maybe_unused]] = 2; return 1; }\n"},
		{src: "static void c(int (*p)[3]) {}\nint f(void) { int a[3] __attribute__((cleanup(c))); return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { int __attribute__((cleanup(c))) x = 0; return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { static int x; int y = x; return 1; }\n"},
	}},
	{"nyancc 2.1 jump", 1, "a jump into the scope of an object with a cleanup, past its declaration, is a constraint violation", []probe{
		{src: "static void c(int *p) {}\nint f(void) { goto L; [[nyancc::cleanup(c)]] int x = 0; L: return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { goto L; { [[nyancc::cleanup(c)]] int x = 0; L: return 1; } }\n"},
		{src: "static void c(int *p) {}\nint f(int k) { { [[nyancc::cleanup(c)]] int x = 0; L: k++; } if (k < 2) goto L; return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(int k) { switch (k) { [[nyancc::cleanup(c)]] int x = 0; case 1: return 0; default: return 1; } }\n"},
		{src: "static void c(int *p) {}\nint f(int k) { switch (k) { case 0: ; [[nyancc::cleanup(c)]] int x = 0; case 1: return 0; } return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(int k) { switch (k) { case 0: ; [[nyancc::cleanup(c)]] int x = 0; default: return 0; } return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { int n = 2; goto L; int v[n] __attribute__((cleanup(c))); L: return 1; }\n"},
	}, []probe{
		{src: "static void c(int *p) {}\nint f(void) { { [[nyancc::cleanup(c)]] int x = 0; goto L; } L: return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { goto L; { [[nyancc::cleanup(c)]] int x = 0; } L: return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { int k = 0; L: { [[nyancc::cleanup(c)]] int x = 0; if (k++ < 2) goto L; } return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { int k = 0; switch (k) { case 0: { [[nyancc::cleanup(c)]] int x = 0; } case 1: return 1; default: return 1; } }\n"},
		{src: "static void c(int *p) {}\nint f(void) { int k = 0; switch (k) { default: { [[nyancc::cleanup(c)]] int x = 0; break; } case 5: return 0; } return 1; }\n"},
		{src: "static void c(int *p) {}\nint f(void) { int k = 0; goto L; L: { [[nyancc::cleanup(c)]] int x = 0; } return 1; }\n"},
	}},
	{"nyancc 2.1 parameter", 1, "cleanup on a parameter needs a named, non-register parameter and a fitting function", []probe{
		{src: "static void c(int *p) {}\nint g(int [[nyancc::cleanup(c)]]) { return 1; }\n" + one},
		{src: "static void c(int *p) {}\nint g(register int x [[nyancc::cleanup(c)]]) { return 1; }\n" + one},
		{src: "static void c(int *p) {}\nint g(int x [[nyancc::cleanup(c)]] [[nyancc::cleanup(c)]]) { return 1; }\n" + one},
		{src: "static void c(long *p) {}\nint g(int x [[nyancc::cleanup(c)]]) { return 1; }\n" + one},
		{src: "static void c(const int *p) {}\nint g(int x [[nyancc::cleanup(c)]]) { return 1; }\n" + one},
		{src: "static void c(int *p, int q) {}\nint g(int x [[nyancc::cleanup(c)]]) { return 1; }\n" + one},
		{src: "static int c(int *p) { return 0; }\nint g(int x [[nyancc::cleanup(c)]]) { return 1; }\n" + one},
		{src: "int g(int x [[nyancc::cleanup(nonesuch)]]) { return 1; }\n" + one},
		{src: "static void c(int *p) {}\nint g(int c [[nyancc::cleanup(c)]]) { return 1; }\n" + one},
		{src: "static void c(int *p) {}\nint g(int x [[nyancc::cleanup]]) { return 1; }\n" + one},
		{src: "static void c(int *p) {}\nint g(int x [[nyancc::cleanup(c)]]);\nint h(int x) { return sizeof(int [[nyancc::cleanup(c)]]); }\n" + one},
	}, []probe{
		{src: "static void c(int *p) {}\nint g(int x [[nyancc::cleanup(c)]]) { return x; }\nint f(void) { return g(1); }\n"},
		{src: "static void c(void *p) {}\nint g(int x, long y __attribute__((cleanup(c)))) { return x; }\nint f(void) { return g(1, 2); }\n"},
		{src: "static void c(int *p) {}\nint g(__attribute__((cleanup(c))) int x) { return x; }\nint f(void) { return g(1); }\n"},
		{src: "struct S { long a, b, c; };\nstatic void c(struct S *p) {}\nint g(struct S s [[nyancc::cleanup(c)]]) { return 1; }\nint f(void) { struct S s = {1, 2, 3}; return g(s); }\n"},
		{src: "static void c(int *p) {}\nint g(int x [[nyancc::cleanup(c)]]);\nint g(int x) { return x; }\nint f(void) { return g(1); }\n"},
		{src: "static void c(int **p) {}\nint g(int a[3] [[gnu::unused]], int *q [[nyancc::cleanup(c)]]) { return 1; }\nint f(void) { int a[3] = {0}; return g(a, a); }\n"},
	}},
	{"nyancc 2.1 scope", 1, "nyancc::scope applies to a for statement; break and continue see through it", []probe{
		{src: "int f(void) { [[nyancc::scope]] while (0) ; return 1; }\n"},
		{src: "int f(void) { [[nyancc::scope]] do ; while (0); return 1; }\n"},
		{src: "int f(void) { [[nyancc::scope]] { } return 1; }\n"},
		{src: "int f(void) { [[nyancc::scope]] return 1; }\n"},
		{src: "int f(void) { [[nyancc::scope]] int x = 1; return x; }\n"},
		{src: "int f(void) { [[nyancc::scope]] for (;;) { break; } [[nyancc::scope, nyancc::scope]] for (;;) break; return 1; }\n"},
		{src: "int f(void) { [[nyancc::scope]] for (int i = 0; i < 1; i++) { break; } return 1; }\n"},
		{src: "int f(void) { [[nyancc::scope]] for (int i = 0; i < 1; i++) { continue; } return 1; }\n"},
		{src: "int f(void) { [[nyancc::scope, nyancc::defer]] for (;;) ; return 1; }\n"},
	}, []probe{
		{src: "int f(void) { int n = 0; for (;;) { [[nyancc::scope]] for (int o = 1; o; o = 0) { n++; break; } n += 10; } return 1; }\n"},
		{src: "int f(void) { int n = 0; while (n < 5) { [[nyancc::scope]] for (int o = 1; o; o = 0) { n++; continue; } n += 100; } return n == 5; }\n"},
		{src: "int f(void) { switch (1) { case 1: [[nyancc::scope]] for (int o = 1; o; o = 0) { break; } return 0; } return 1; }\n"},
		{src: "int f(void) { int n = 0; [[nyancc::scope]] for (int o = 1; o; o = 0) { for (;;) { n++; break; } } return n; }\n"},
		{src: "int f(void) { [[nyancc::scope]] for (int o = 1; o; o = 0) { return 1; } return 0; }\n"},
		{src: "#define SCOPE [[nyancc::scope]] for\nint f(void) { int n = 0; while (n++ < 3) SCOPE (int o = 1; o; o = 0) { continue; } return n == 4; }\n"},
	}},
	{"nyancc 2.1 defer", 1, "a deferred statement has no label, case, return, goto, VLA or jump leaving it", []probe{
		{src: "int f(void) { [[nyancc::defer]] return; return 1; }\n"},
		{src: "int f(void) { [[nyancc::defer]] { return; } return 1; }\n"},
		{src: "int f(void) { [[nyancc::defer]] goto L; L: return 1; }\n"},
		{src: "int f(void) { [[nyancc::defer]] { L: ; } return 1; }\n"},
		{src: "int f(void) { [[nyancc::defer]] L: ; return 1; }\n"},
		{src: "int f(int k) { [[nyancc::defer]] switch (k) { case 1: ; } return 1; }\n"},
		{src: "int f(int k) { [[nyancc::defer]] switch (k) { default: ; } return 1; }\n"},
		{src: "int f(void) { for (;;) { [[nyancc::defer]] break; } return 1; }\n"},
		{src: "int f(void) { for (;;) { [[nyancc::defer]] continue; } return 1; }\n"},
		{src: "int f(void) { switch (0) { default: [[nyancc::defer]] break; } return 1; }\n"},
		{src: "int f(int n) { [[nyancc::defer]] { int v[n]; v[0] = 1; } return 1; }\n"},
		{src: "int f(int n) { [[nyancc::defer]] { typedef int T[n]; } return 1; }\n"},
		{src: "int f(void) { [[nyancc::defer]] int x; return 1; }\n"},
		{src: "int f(void) { [[nyancc::defer(1)]] ; return 1; }\n"},
		{src: "int f(void) { [[nyancc::defer, nyancc::defer]] ; return 1; }\n"},
		{src: "int f(void) { [[nyancc::defer]] }\n"},
		{src: "int f(void) { goto L; [[nyancc::defer]] ; L: return 1; }\n"},
		{src: "int f(void) { switch (1) { [[nyancc::defer]] ; case 1: return 1; } return 0; }\n"},
		{src: "int f(void) { { [[nyancc::defer]] ; L: ; } goto M; { [[nyancc::defer]] ; M: return 1; } }\n"},
	}, []probe{
		{src: "int g; int f(void) { { [[nyancc::defer]] g = 1; } return g; }\n"},
		{src: "int g; int f(void) { { [[nyancc::defer]] { for (int i = 0; i < 3; i++) { if (i == 1) continue; if (i == 2) break; g += 1; } } } return g == 1; }\n"},
		{src: "int g; int f(void) { { [[nyancc::defer]] { int local = 4; while (local--) { g++; if (g == 2) break; } } } return g == 2; }\n"},
		{src: "int g; int f(void) { { [[nyancc::defer]] { [[nyancc::defer]] g += 10; g += 1; } } return g == 11; }\n"},
		{src: "static int g; static void c(int *p) { g += 1; }\nint f(void) { { [[nyancc::defer]] { [[nyancc::cleanup(c)]] int z = 0; g += 10; } } return g == 11; }\n"},
		{src: "int g; int f(void) { { [[nyancc::defer]] switch (g) { } g = 1; } return g; }\n"},
		{src: "int g; int f(void) { goto L; { [[nyancc::defer]] g = 1; } L: return 1; }\n"},
		{src: "int g; int f(void) { { [[nyancc::defer]] g = 5; goto out; } out: return g == 5; }\n"},
		{src: "int g; int f(void) { int i = 0; again: { [[nyancc::defer]] g++; if (i++ < 2) goto again; } return g == 3; }\n"},
		{src: "#define DEFER [[nyancc::defer]]\nint g; int f(void) { { DEFER g = 3; } return g == 3; }\n"},
	}},
	{"nyancc 2.2 try", 1, "catch and reraise only appear in a try statement's handlers", []probe{
		{src: tryPre + "int f(void) { reraise; return 1; }\n"},
		{src: tryPre + "int f(void) { catch (...) { } return 1; }\n"},
		{src: tryPre + "int f(void) { catch (&E, int v) { } return 1; }\n"},
		{src: tryPre + "int f(void) { if (0) { } catch (...) { } return 1; }\n"},
	}, []probe{
		{src: tryPre + "int f(void) { try { if (0) raise(&E, 1); } catch (...) { reraise; } return 1; }\n"},
		{src: tryPre + "int f(void) { try { } catch (&E, int v) { reraise; } catch (...) { } return 1; }\n"},
	}},
	{"nyancc 2.2 raise", 1, "raise takes a tag, and a payload that converts to the tag's type", []probe{
		{src: tryPre + "int f(void) { raise(&PE, 5); return 1; }\n"},
		{src: tryPre + "int f(void) { raise(&E, (struct P){1}); return 1; }\n"},
		{src: tryPre + "int f(void) { int plain; raise(&plain, 1); return 1; }\n"},
		{src: tryPre + "int f(void) { raise(); return 1; }\n"},
		{src: tryPre + "int f(void) { raise(&V, 3); return 1; }\n"},
	}, []probe{
		{src: tryPre + "int f(void) { if (0) raise(&E, 3L); return 1; }\n"},
		{src: tryPre + "int f(void) { if (0) raise(&PE, (struct P){ .line = 1, .msg = \"x\" }); return 1; }\n"},
		{src: tryPre + "int f(void) { if (0) raise(&V); return 1; }\n"},
	}},
	{"nyancc 2.2 raise", 2, "the payload is at most 256 bytes", []probe{
		{src: tryPre + "struct Big { char x[257]; };\nunwind_tag(struct Big) B;\nint f(void) { raise(&B); return 1; }\n"},
		{src: tryPre + "struct Big { char x[300]; };\nunwind_tag(struct Big) B;\nint f(void) { struct Big b = {0}; raise(&B, b); return 1; }\n"},
	}, []probe{
		{src: tryPre + "struct Big { char x[256]; };\nunwind_tag(struct Big) B;\nint f(void) { if (0) raise(&B); return 1; }\n"},
	}},
	{"nyancc 2.2 catch", 1, "a catch clause's declaration must be initialisable from the tag's payload type", []probe{
		{src: tryPre + "int f(void) { try { } catch (&PE, int v) { } return 1; }\n"},
		{src: tryPre + "int f(void) { try { } catch (&E, struct P p) { } return 1; }\n"},
		{src: tryPre + "int f(void) { try { } catch (&E) { } return 1; }\n"},
	}, []probe{
		{src: tryPre + "int f(void) { try { } catch (&E, long v) { } catch (&PE, struct P p) { } catch (&V, unwind_none) { } return 1; }\n"},
	}},
	{"nyancc 2.2 try", 2, "a jump into a try body or handler is a constraint violation", []probe{
		{src: tryPre + "int f(void) { goto in; try { in: ; } catch (...) { } return 1; }\n"},
		{src: tryPre + "int f(void) { goto in; try { } catch (...) { in: ; } return 1; }\n"},
		{src: tryPre + "int f(int k) { switch (k) { try { case 1: ; } catch (...) { } } return 1; }\n"},
	}, []probe{
		{src: tryPre + "int f(void) { try { goto out; } catch (...) { } out: return 1; }\n"},
		{src: tryPre + "int f(void) { try { if (0) raise(&E, 1); } catch (...) { goto out; } out: return 1; }\n"},
	}},
	{"nyancc 2.3 boundary", 1, "an unconditional raise with no try in a function that is only entered from native code (a callback handed to a native function, an extern \"Go\" entry) is an error", []probe{
		{src: tryPre + "void native_sort(int (*)(int));\nstatic int cb(int x) { raise(&E, x); return 0; }\nint f(void) { native_sort(cb); return 1; }\n"},
		{src: tryPre + "void native_sort(int (*)(int));\nstatic int cb(int x) { int y = x + 1; raise(&E, y); return 0; }\nint f(void) { native_sort((int (*)(int))&cb); return 1; }\n"},
		{src: tryPre + "extern \"Go\" int entry(int x) { raise(&E, x); return 0; }\nint f(void) { return 1; }\n"},
	}, []probe{
		{src: tryPre + "static int helper(int x) { raise(&E, x); return 0; }\nint f(void) { try { helper(1); } catch (...) { } return 1; }\n"},
		{src: tryPre + "#include <stdlib.h>\nstatic int cmp(const void *a, const void *b) { raise(&E, 1); return 0; }\nint f(void) { int v[2] = {2, 1}; try { qsort(v, 2, sizeof v[0], cmp); } catch (...) { } return 1; }\n"},
		{src: tryPre + "extern \"Go\" int entry(int x) { if (x) raise(&E, x); return 0; }\nint f(void) { return 1; }\n"},
	}},
	{"nyancc 2.3 try", 1, "a try whose body has no call that can raise is accepted with a warning (it does not fail translation)", nil, []probe{
		{src: tryPre + "int f(void) { try { } catch (...) { } return 1; }\n"},
		{src: tryPre + "#include <string.h>\nint f(void) { try { strlen(\"a\"); } catch (&E, int e) { } return 1; }\n"},
	}},
	{"nyancc 2.2 try", 3, "break and continue in a try body refer to the loop around the try statement", []probe{
		{src: tryPre + "int f(void) { try { break; } catch (...) { } return 1; }\n"},
		{src: tryPre + "int f(void) { try { } catch (...) { continue; } return 1; }\n"},
	}, []probe{
		{src: tryPre + "int f(void) { int n = 0; for (int i = 0; i < 3; i++) { try { if (i == 1) continue; n++; if (i == 2) break; } catch (...) { } } return n == 2; }\n"},
	}},
	{"nyancc 3.3 context", 1, "the context built-ins are not functions whose address can be taken or that can be called through a pointer", []probe{
		{src: ctxPre + "int (*p)(ucontext_t *) = getcontext;\n" + one},
		{src: ctxPre + "int (*p)(ucontext_t *restrict, const ucontext_t *restrict) = &swapcontext;\n" + one},
		{src: ctxPre + "int (*p)(const ucontext_t *) = setcontext;\n" + one},
		{src: ctxPre + "void (*p)(ucontext_t *, void (*)(void), int, ...) = makecontext;\n" + one},
		{src: ctxPre + "int f(void) { ucontext_t c; int (*p)(ucontext_t *) = getcontext; (void)p(&c); return 1; }\n"},
		{src: ctxPre + "int f(void) { return (getcontext) != 0; }\n"},
	}, []probe{
		{src: ctxPre + "int f(void) { ucontext_t c; if (0) (void)getcontext(&c); return 1; }\n"},
		{src: ctxPre + "int f(void) { ucontext_t a, b; if (0) { swapcontext(&a, &b); setcontext(&a); makecontext(&a, 0, 0); } return 1; }\n"},
	}},
	{"nyancc 3.3 context", 2, "getcontext and swapcontext return twice: the call is the whole initializer, right side of an assignment statement, void-cast or comparison operand of a condition, never part of a larger expression", []probe{
		{src: ctxPre + "int f(void) { ucontext_t c; return 1 + getcontext(&c); }\n"},
		{src: ctxPre + "int g(int);\nint f(void) { ucontext_t a, b; return g(swapcontext(&a, &b)); }\n"},
		{src: ctxPre + "int f(void) { ucontext_t a, b; return swapcontext(&a, &b); }\n"},
		{src: ctxPre + "int f(void) { ucontext_t c; int x[2]; x[getcontext(&c)] = 1; return 1; }\n"},
		{src: ctxPre + "int f(void) { ucontext_t c; int r = 0; r += getcontext(&c); return 1; }\n"},
	}, []probe{
		{src: ctxPre + "int f(void) { ucontext_t c; if (0) { int r = getcontext(&c); r = getcontext(&c); (void)getcontext(&c); getcontext(&c); if (getcontext(&c) == 0) return 0; } return 1; }\n"},
		{src: ctxPre + "int f(void) { ucontext_t a, b; if (0) { int r = swapcontext(&a, &b); (void)r; if (swapcontext(&a, &b) != 0) return 0; while (!swapcontext(&a, &b)) ; } return 1; }\n"},
	}},
	// docs/DESIGN-unwind.md 2.4: no async-signal-unsafe call in a signal handler.
	{"nyancc 2.4 handler", 1, "a function a signal handler reaches by direct calls calls only async-signal-safe functions (printf, malloc, free, exit, atexit, getenv, strerror, localtime, fflush, qsort and the rest are not)", []probe{
		{src: sigPre + "static void h(int s) { printf(\"x\"); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void h(int s) { free(malloc(4)); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void h(int s) { exit(1); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void k(void) {}\nstatic void h(int s) { atexit(k); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void h(int s) { getenv(\"A\"); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void h(int s) { strerror(s); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "#include <time.h>\nstatic void h(int s) { time_t t = 0; localtime(&t); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void h(int s) { fflush(stdout); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static int c(const void *a, const void *b) { return 0; }\nstatic void h(int s) { int v[2]; qsort(v, 2, 4, c); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void leaf(void) { puts(\"x\"); }\nstatic void mid(void) { leaf(); }\nstatic void h(int s) { mid(); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void note(int *p) { puts(\"x\"); }\nstatic void h(int s) { [[nyancc::cleanup(note)]] int x = 0; (void)x; }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void h(int s) { [[nyancc::defer]] puts(\"x\"); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "#define LOG puts(\"x\")\nstatic void h(int s) { LOG; }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void h(int s) { puts(\"x\"); }\nint f(void) { struct sigaction sa = { .sa_handler = h }; sigaction(SIGINT, &sa, 0); return 1; }\n"},
		{src: sigPre + "static void h(int s) { puts(\"x\"); }\nint f(void) { struct sigaction sa; sa.sa_handler = h; sigaction(SIGINT, &sa, 0); return 1; }\n"},
		{src: sigPre + "[[nyancc::signal_handler]] static void h(int s) { puts(\"x\"); }\nint f(void) { return 1; }\n"},
		{src: sigPre + "[[nyancc::async_signal_unsafe]] static void slow(void) {}\nstatic void h(int s) { slow(); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
	}, []probe{
		{src: sigPre + "long write(int, const void *, unsigned long);\nstatic volatile sig_atomic_t n;\nstatic void h(int s) { n = s; write(2, \"x\", 1); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "#include <stdatomic.h>\nstatic atomic_int n;\nstatic atomic_flag fl = ATOMIC_FLAG_INIT;\nstatic void h(int s) { atomic_fetch_add(&n, 1); atomic_flag_test_and_set(&fl); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void h(int s) { if (s == SIGTERM) _Exit(1); if (s == SIGABRT) abort(); signal(s, SIG_DFL); raise(s); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void h(int s) { int e = errno; errno = e; }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void report(void) { puts(\"never from a handler\"); }\nstatic void h(int s) { }\nint f(void) { signal(SIGINT, h); if (0) report(); return 1; }\n"},
		{src: sigPre + "[[nyancc::async_signal_safe]] int mine(int);\nint mine(int x) { return x; }\nstatic void h(int s) { mine(s); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void h(int s) { sigset_t m; sigemptyset(&m); sigaddset(&m, s); sigprocmask(SIG_BLOCK, &m, 0); kill(0, 0); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "static void h(int s) { puts(\"x\"); }\nint f(void) { void (*p)(int) = h; (void)p; return 1; }\n"},
	}},
	{"nyancc 2.4 handler", 2, "raise in a handler needs a matching try inside the handler, and longjmp out of one is only allowed with siglongjmp (setjmp is not safe either)", []probe{
		{src: sigPre + "#include <stdunwind.h>\nunwind_tag(int) E;\nstatic void h(int s) { raise(&E, s); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "#include <setjmp.h>\nstatic jmp_buf jb;\nstatic void h(int s) { longjmp(jb, 1); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "#include <setjmp.h>\nstatic jmp_buf jb;\nstatic void h(int s) { _longjmp(jb, 1); }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "#include <setjmp.h>\nstatic void h(int s) { jmp_buf b; if (setjmp(b) == 0) return; }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
	}, []probe{
		{src: sigPre + "#include <stdunwind.h>\nunwind_tag(int) E;\nstatic void h(int s) { try { raise(&E, s); } catch (&E, int v) { } }\nint f(void) { signal(SIGINT, h); return 1; }\n"},
		{src: sigPre + "#include <setjmp.h>\nstatic sigjmp_buf jb;\nstatic void h(int s) { siglongjmp(jb, 1); }\nint f(void) { signal(SIGINT, h); if (sigsetjmp(jb, 1) == 0) return 1; return 1; }\n"},
	}},
	{"nyancc 2.4 attribute", 1, "nyancc::signal_handler, async_signal_safe and async_signal_unsafe apply to functions and take no argument; a function is not both safe and unsafe", []probe{
		{src: "[[nyancc::signal_handler(1)]] void g(void);\n" + one},
		{src: "[[nyancc::async_signal_safe(1)]] void g(void);\n" + one},
		{src: "[[nyancc::async_signal_unsafe(x)]] void g(void);\n" + one},
		{src: "[[nyancc::signal_handler]] int v;\n" + one},
		{src: "[[nyancc::async_signal_safe]] typedef int T;\n" + one},
		{src: "[[nyancc::async_signal_safe, nyancc::async_signal_unsafe]] void g(void);\n" + one},
		{src: "void g(void);\n[[nyancc::async_signal_safe]] void g(void);\n[[nyancc::async_signal_unsafe]] void g(void);\n" + one},
		{src: "int f(void) { [[nyancc::signal_handler]] int x = 0; return 1; }\n"},
	}, []probe{
		{src: "[[nyancc::signal_handler]] void g(int);\n[[nyancc::async_signal_safe]] void k(void);\n[[nyancc::async_signal_unsafe]] void m(void);\n" + one},
		{src: "__attribute__((nyancc_signal_handler)) void g(int);\n__attribute__((nyancc_async_signal_safe)) void k(void);\n__attribute__((nyancc_async_signal_unsafe)) void m(void);\n" + one},
		{src: "#if __has_c_attribute(nyancc::signal_handler) && __has_c_attribute(nyancc::async_signal_safe) && __has_c_attribute(nyancc::async_signal_unsafe)\n" + one + "#endif\n"},
	}},
	// docs/STUDY-go-abi.md: [[nyancc::go_abi]] (a function body lowered with the Go ABI).
	{"nyancc 2.5 attribute", 1, "nyancc::go_abi applies to function declarations and definitions only, takes no argument, is refused on main, variadic and inline functions, and every declaration must agree", []probe{
		{src: "[[nyancc::go_abi(1)]] int g(int);\n" + one},
		{src: "[[nyancc::go_abi]] int v;\n" + one},
		{src: "[[nyancc::go_abi]] typedef int T;\n" + one},
		{src: "int f(void) { [[nyancc::go_abi]] int x = 0; return 1; }\n"},
		{src: "int f(void) { [[nyancc::go_abi]] int g(void); return 1; }\n"},
		{src: "[[nyancc::go_abi]] int g(int, ...);\n" + one},
		{src: "[[nyancc::go_abi]] inline int g(int x) { return x; }\n" + one},
		{src: "[[nyancc::go_abi]] int main(void) { return 1; }\n"},
		{src: "int g(int);\n[[nyancc::go_abi]] int g(int x) { return x; }\n" + one},
		{src: "[[nyancc::go_abi]] int g(int);\nint g(int x) { return x; }\n" + one},
		{src: "[[nyancc::go_abi]] int g(int);\n" + one},
		{src: "[[nyancc::go_abi, nyancc::signal_handler]] void g(int);\n" + one},
	}, []probe{
		{src: "[[nyancc::go_abi]] int g(int x) { return x; }\n" + one},
		{src: "__attribute__((nyancc_go_abi)) int g(int x) { return x; }\n" + one},
		{src: "[[nyancc::go_abi]] int g(int);\n[[nyancc::go_abi]] int g(int x) { return x; }\n" + one},
		{src: "#if __has_c_attribute(nyancc::go_abi) && __has_attribute(nyancc_go_abi)\n" + one + "#endif\n"},
		{src: "#define ABI [[nyancc::go_abi]]\nABI static int g(int x) { return x; }\n" + one},
	}},
	{"nyancc 2.5 call", 1, "a go_abi function has no C-ABI entry: only go_abi functions call it, and its address cannot be taken", []probe{
		{src: "[[nyancc::go_abi]] int g(int x) { return x; }\nint h(void) { return g(1); }\n" + one},
		{src: "[[nyancc::go_abi]] int g(int x) { return x; }\nint (*p)(int) = g;\n" + one},
		{src: "[[nyancc::go_abi]] int g(int x) { return x; }\nint h(void) { int (*q)(int) = g; return q(1); }\n" + one},
	}, splitOnly([]probe{
		{src: "[[nyancc::go_abi]] int g(int x) { return x; }\n[[nyancc::go_abi]] int h(int x) { return g(x) + 1; }\n" + one},
	})},
	{"nyancc 2.5 body", 1, "a go_abi function uses no setjmp, longjmp or context function (try, raise, clean-up attributes and defer are allowed)", []probe{
		{src: "#include <setjmp.h>\n[[nyancc::go_abi]] int g(void) { jmp_buf e; return setjmp(e); }\n" + one},
		{src: "#include <setjmp.h>\njmp_buf e;\n[[nyancc::go_abi]] void g(void) { longjmp(e, 1); }\n" + one},
		{src: "#include <ucontext.h>\n[[nyancc::go_abi]] int g(void) { ucontext_t c; return getcontext(&c); }\n" + one},
	}, []probe{
		{src: "void c(int *p) {}\n[[nyancc::go_abi]] int g(void) { [[nyancc::cleanup(c)]] int x = 0; return x; }\n" + one},
		{src: "int puts(const char *);\n[[nyancc::go_abi]] int g(void) { [[nyancc::scope]] for (int i = 1; i; i = 0) { [[nyancc::defer]] puts(\"x\"); } return 0; }\n" + one},
		{src: "#include <setjmp.h>\nint s(void) { jmp_buf e; if (setjmp(e)) return 1; return 0; }\n[[nyancc::go_abi]] int g(int x) { return x; }\n" + one},
	}},
	{"nyancc 2.5 signature", 1, "a go_abi function takes and returns scalars (no record, complex or long double by value) and at most as many parameters as an entry takes", []probe{
		{src: "struct s { int a; };\n[[nyancc::go_abi]] int g(struct s v) { return v.a; }\n" + one},
		{src: "struct s { int a; };\n[[nyancc::go_abi]] struct s g(void) { struct s v = {1}; return v; }\n" + one},
		{src: "[[nyancc::go_abi]] long double g(long double x) { return x; }\n" + one},
		{src: "[[nyancc::go_abi]] double _Complex g(double _Complex x) { return x; }\n" + one},
		{src: "[[nyancc::go_abi]] int g(int a, int b, int c, int d, int e, int f_, int g_, int h, int i) { return a; }\n" + one},
	}, []probe{
		{src: "struct s { int a; };\n[[nyancc::go_abi]] int g(struct s *v, double d, float x, char c, unsigned long u) { return v->a; }\n" + one},
	}},
	{"nyancc 2.5 object", 1, "the address of an automatic object of a go_abi function is used only to read or write the object or as a C call argument, never stored, returned or given to Go code", []probe{
		{src: "[[nyancc::go_abi]] int g(int x) { int a[4]; int *p = a; return p[0] + x; }\n" + one},
		{src: "int *keep;\n[[nyancc::go_abi]] int g(int x) { int v = x; keep = &v; return 0; }\n" + one},
		{src: "[[nyancc::go_abi]] long g(int x) { int v = x; return (long)&v; }\n" + one},
		{src: "[[nyancc::go_abi]] int g(int *p) { return *p; }\n[[nyancc::go_abi]] int h(int x) { int v = x; return g(&v); }\n" + one},
		{src: "[[nyancc::go_abi]] int g(int x) { int *p = (int[]){x, 2}; return p[1]; }\n" + one},
		{src: "void *memset(void *, int, unsigned long);\n[[nyancc::go_abi]] int g(int x) { alignas(64) char b[64]; memset(b, x, 64); return b[0]; }\n" + one},
	}, []probe{
		{src: "void *memset(void *, int, unsigned long);\nint abs(int);\n[[nyancc::go_abi]] int g(int x) { char b[16]; int v = 0; memset(b, x, 16); b[abs(x) & 7] = 1; v += abs(-x); return b[1] + v + (&b[3] - &b[0]); }\n" + one},
	}},
	{"nyancc 2.5 callout", 1, "an extern \"Go\" prototype without a definition is a Go call-out: it needs a Go function in NativeSymbols.GoFunctions and is called only from go_abi functions", []probe{
		{src: "extern \"Go\" int goF(int);\n[[nyancc::go_abi]] int g(void) { return goF(1); }\n" + one},
		{src: "extern \"Go\" int goF(int);\nint g(void) { return goF(1); }\n" + one},
		{src: "extern \"Go\" int goF(int);\nint (*p)(int) = goF;\n" + one},
	}, []probe{
		{src: "extern \"Go\" int goF(int);\n" + one},
	}},
	{"nyancc 2.5 unwind", 1, "a go_abi function that raises, tries or calls one that does takes a hidden context parameter, so it has one parameter fewer than an entry may", []probe{
		{src: tryPre + "[[nyancc::go_abi]] int g(int a, int b, int c, int d, int e, int f_, int g_, int h) { try { return a; } catch (...) { return b; } }\n" + one},
		{src: tryPre + "[[nyancc::go_abi]] int g(int a, int b, int c, int d, int e, int f_, int g_, int h) { raise(&E, a); return 0; }\n" + one},
	}, splitOnly([]probe{
		{src: tryPre + "[[nyancc::go_abi]] int g(int a, int b) { try { raise(&E, a); } catch (&E, int e) { return e; } return b; }\n" + one},
		{src: tryPre + "[[nyancc::go_abi]] int h(int a) { raise(&E, a); return 0; }\n[[nyancc::go_abi]] int g(int a) { try { return h(a); } catch (&E, int e) { return e; } return 1; }\n" + one},
	})},
}

// splitOnly keeps probes that need Go's split prologue (direct calls between
// go_abi functions, a context parameter) when this build has it.
func splitOnly(probes []probe) []probe {
	if frontend.GoABISplit {
		return probes
	}
	return nil
}
