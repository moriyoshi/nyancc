package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// GNU statement expressions ({ ...; value; }) (internal/frontend/stmt_expr.go):
// -std=gnu23 only, valid only inside a function, no jump into one.

func TestStatementExpressionGNUOnly(t *testing.T) {
	for _, source := range []string{
		"int f(void) { return ({ int t = 3; t * 2; }); }",
		"#define MAX(a, b) ({ __typeof__(a) _a = (a); __typeof__(b) _b = (b); _a > _b ? _a : _b; })\nint f(int x) { return MAX(x, 7); }",
		"void f(void) { ({ int x = 1; (void)x; }); }",
		"struct S { int a; }; struct S f(void) { return ({ struct S s = {1}; s; }); }",
		"int f(int n) { int a[n]; return ({ int b[n]; b[0] = 1; a[0] = 2; b[0] + a[0]; }); }",
		"int f(void) { return ({ int a = ({ int b = 4; b + 1; }); a; }); }",
		"int f(int x) { return sizeof(({ int q = x; q; })); }",
	} {
		if err := parseGNUTest(t, source, true); err != nil {
			t.Errorf("gnu23 rejected %s: %v", source, err)
		}
		err := parseGNUTest(t, source, false)
		if err == nil || !strings.Contains(err.Error(), "GNU extension") {
			t.Errorf("c23 accepted or misreported %s: %v", source, err)
		}
	}
}

func TestStatementExpressionRejected(t *testing.T) {
	for _, c := range []struct{ source, message string }{
		{"int x = ({ 1; });", "only inside a function"},
		{"int f(void) { goto in; int a = ({ in: 1; }); return a; }", "goto enters a statement expression"},
		{"int f(int a) { switch (a) { case 0: a = ({ case 1: 3; }); } return a; }", "case label enters a statement expression"},
		{"int f(void) { enum { E = ({ 3; }) }; return E; }", "integer constant expression"},
		{"int f(void) { static int s = ({ 4; }); return s; }", ""},
		{"int f(void) { _Static_assert(({ 1; }), \"\"); return 0; }", ""},
		{"int f(void) { int a = ({ int b = 1; }); return a; }", "incompatible value types void"},
	} {
		err := parseGNUTest(t, c.source, true)
		if err == nil {
			t.Errorf("gnu23 accepted %s", c.source)
		} else if !strings.Contains(err.Error(), c.message) {
			t.Errorf("%s: error %q does not contain %q", c.source, err, c.message)
		}
	}
}

func TestStatementExpressionRuns(t *testing.T) {
	const source = `
static int cleanups;
static int bumps;
static void on_exit_scope(int *p) { cleanups += *p; }
static int bump(void) { return ++bumps; }
#define MAX(a, b) ({ __typeof__(a) _a = (a); __typeof__(b) _b = (b); _a > _b ? _a : _b; })
struct P { int a; long b; };

static int early(int n) {
    int v = ({ int c __attribute__((cleanup(on_exit_scope))) = n; c + 1; });
    if (v != n + 1) return -1;
    return ({ int k __attribute__((cleanup(on_exit_scope))) = 100; if (n > 2) return -2; k; });
}
static int vlas(int n) {
    int arr[n];
    for (int i = 0; i < n; i++) arr[i] = i;
    return ({ int vla[n + 1]; vla[n] = 5; if (n == 9) return 999; vla[n] + arr[n - 1]; });
}
static struct P record(int a) { return ({ struct P q = { a, 9 }; q; }); }

int entry(void) {
    int x = ({ int t = 3; t * 2; });
    if (x != 6) return 1;
    if (({ 5; }) + ({ int u = 10; u; }) != 15) return 2;
    if (MAX(bump(), 7) != 7 || bumps != 1) return 3;           /* single evaluation */
    if (({ int a = ({ int b = 4; b + 1; }); a * a; }) != 25) return 4;
    struct P p = ({ struct P q = { 7, 9 }; q; });
    if (p.a != 7 || p.b != 9) return 5;
    ({ bumps += 10; });
    if (bumps != 11) return 6;
    double d = ({ double e = 1.5; e + 1; });
    if (d != 2.5) return 7;
    int total = 0;
    for (int i = 0; i < 5; i++) total += ({ if (i == 3) continue; i; });
    if (total != 7) return 8;
    for (int i = 0; i < 4; i++) { total += ({ int r = i; if (i == 2) break; r + 1; }); }
    if (total != 10) return 9;
    if (early(1) != 100 || cleanups != 1 + 100) return 10;
    if (early(3) != -2 || cleanups != 1 + 100 + 3 + 100) return 11;
    if (vlas(3) != 7 || vlas(9) != 999) return 12;
    int w = 0;
    while (({ int t = w++; t < 3; })) {}
    if (w != 4) return 13;
    if (1 ? ({ 11; }) : ({ 22; })) { if (record(4).a != 4) return 14; }
    int g = 0 && ({ g = 5; 1; });
    if (g != 0) return 15;
    int *ip = ({ static int sv = 77; &sv; });
    if (*ip != 77) return 16;
    if (sizeof(({ int q = 3; q; })) != 4) return 17;
    int r = ({ int k = 0; do { if (++k > 2) break; } while (1); k; });
    if (r != 3) return 18;
    goto out;
    return 19;
out:
    return ({ int ret = 42; ret; });
}
`
	requireJITHost(t)
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders(), GNU: true}}
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		assertProgramResult(t, p, "entry", 42)
	}
}

func TestStatementExpressionTargets(t *testing.T) {
	const source = `
static int bump(int *p) { return ++*p; }
int f(int n) {
    int count = 0;
    int a[n > 0 ? n : 1];
    int v = ({ int t = bump(&count); a[0] = t; t + ({ int u = 2; u; }); });
    switch (({ v; })) { case 3: v++; break; default: v--; }
    return v + a[0];
}
`
	for _, arch := range []string{"arm64", "amd64"} {
		if err := parseFor(t, source, SourceOptions{GNU: true}, arch); err != nil {
			t.Errorf("%s: %v", arch, err)
		}
	}
}

// A raise that passes through a statement expression runs the clean-ups
// registered in it, and a try inside one catches.
func TestStatementExpressionUnwind(t *testing.T) {
	const source = `
#include <stdunwind.h>
unwind_tag(int) E;
static int cleaned;
static void cl(int *p) { cleaned += *p; }
static int thrower(int v) { raise(&E, v); return 0; }
static int via_expr(int v) {
    return ({ int guard __attribute__((cleanup(cl))) = v; thrower(v) + guard; });
}
static int try_in_expr(int v) {
    return ({ int r = 0; try { r = thrower(v); } catch (&E, int e) { r = e * 10; } r; });
}
int entry(void) {
    int caught = 0;
    try { via_expr(5); } catch (&E, int e) { caught = e; }
    if (caught != 5 || cleaned != 5) return 1;
    if (try_in_expr(4) != 40) return 2;
    return 42;
}
`
	requireJITHost(t)
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders(), GNU: true}}
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		assertProgramResult(t, p, "entry", 42)
	}
}
