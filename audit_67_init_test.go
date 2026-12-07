package nyancc

import "testing"

// A braced initializer for an anonymous structure or union member
// initializes the anonymous member as a whole (6.7.10), not its first member.
func TestAudit67BracedAnonymousMemberInitializer(t *testing.T) {
	auditRun(t, "struct S { int a; struct { int b; char c; }; int d; };\n"+
		"struct U { int a; union { int b; char c[8]; }; int d; };\n"+
		"int f(void) { struct S x = { 1, { 2, 'c' }, 3 }; struct U y = { 1, { 2 }, 3 };\n"+
		"struct U z = { 1, { .c = \"ab\" }, 3 }; struct S w = { 1, 2, 3 };\n"+
		"return x.b + x.c + x.d + y.b + y.d + z.c[1] + w.c * 100 + w.d; }\n", 2+99+3+2+3+'b'+300+0)
}

// An address converted to a pointer-sized integer is accepted as an
// implementation-defined constant form in static initializers (6.6p14).
func TestAudit67StaticAddressToIntegerInitializer(t *testing.T) {
	skipOnILP32Host(t)
	auditRun(t, "typedef unsigned long uintptr_t;\nint g[4]; int fn(void) { return 3; }\n"+
		"static uintptr_t a = (uintptr_t)&g[1]; static long b = (long)fn; static unsigned long c = (unsigned long)\"hi\";\n"+
		"struct S { long x; uintptr_t y; } s = { (long)&g, (uintptr_t)&g[2] };\n"+
		"int f(void) { return (a == (uintptr_t)&g[1]) + (b == (long)fn) * 2 + (((char *)c)[1] == 'i') * 4 + (s.x == (long)g) * 8 + (s.y == (uintptr_t)&g[2]) * 16; }\n", 31)
}

// The declaration part of a for statement shall only declare objects with
// storage class auto or register (6.8.6.1).
func TestAudit67ForDeclarationStorageClass(t *testing.T) {
	// N3220 6.8.6 no longer restricts the storage class of a for declaration
	// (the C17 constraint was removed), so these must be accepted.
	for _, source := range []string{
		`int f(void) { for (static int i = 0; i < 1; i++); return 0; }`,
		`int f(void) { for (extern int i; ;) break; return 0; }`,
		`int f(void) { for (typedef int T; ;) break; return 0; }`,
		`int f(void) { for (static thread_local int i = 0; ;) break; return 0; }`,
		`int f(void) { for (register int i = 0; i < 1; i++); for (auto i = 0; i < 1; i++); for (int i = 0, *p = 0; ;) break; return 0; }`,
		`int f(void) { for (int *p = (int[]){1}, i = 0; i < 1; i++); for (int *p = (static int[]){1};;) break; return 0; }`,
	} {
		if _, err := parseUnitTest(t, source); err != nil {
			t.Errorf("rejected valid for declaration %s: %v", source, err)
		}
	}
}

// A static object declared in clause-1 is initialized once and persists.
func TestAudit67ForStaticDeclarationPersists(t *testing.T) {
	auditRun(t, "int g(void) { for (static int n = 10; ;) { return n++; } }\n"+
		"int f(void) { g(); g(); return g(); }\n", 12)
}

// Each init-declarator of an inferred declaration has the form
// identifier = assignment-expression and receives its own inferred type
// (6.7.10p2); a later declarator can use an earlier one.
func TestAudit67AutoMultipleDeclarators(t *testing.T) {
	auditRun(t, "auto g = 2L, h = 3L;\n"+
		"int f(void) { auto a = 1, b = a + 1, c = 2.5; static auto s = 7, u = 3u; register auto r = 'x', r2 = r;\n"+
		"return a + b + (int)(c * 2) + (int)s + (int)u + (r2 == 'x') + (int)(h - g)"+
		" + (_Generic(c, double: 100, default: 0)) + (_Generic(u, unsigned: 1000, default: 0)); }\n", 1+2+5+7+3+1+1+100+1000)
}
