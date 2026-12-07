package nyancc

import (
	"fmt"
	"strings"
	"testing"
)

// Programs for the cleanup attribute. Each function tN returns a hash of the
// events it saw. The same text is compiled by gcc 13 (the oracle for order,
// jump exits and return values) and by nyancc through both entry ABIs.

const cleanupPrelude = `
static unsigned long T;
static void ev(unsigned long x) { T = T * 1000003u + x + 1u; }
static void ci(int *p) { ev(100 + (unsigned long)*p); }
static void cu(unsigned *p) { ev(200 + *p); }
static void cl(long *p) { ev(300 + (unsigned long)*p); }
static void cz(int *p) { ev(400 + (unsigned long)*p); *p = 0; }
static void cv(void *p) { ev(500 + *(unsigned char *)p); }
struct S { int a; long b; };
static void cs(struct S *p) { ev(600 + (unsigned long)p->a + (unsigned long)p->b); }
static void ca(int (*p)[4]) { ev(700 + (unsigned long)(*p)[0] + (unsigned long)(*p)[3]); }
static void cp(int **p) { ev(800 + (unsigned long)**p); }
static void cvla(int (*p)[]) { ev(900 + (unsigned long)(*p)[0]); }
#define CLEAN(f) [[gnu::cleanup(f)]]
#define ATTR_CLEAN(f) __attribute__((cleanup(f)))
`

type cleanupCase struct {
	name string
	body string // functions t0.. following the prelude
	n    int
}

var cleanupCases = []cleanupCase{
	{"order", `
int t0(void) {
    T = 0;
    CLEAN(ci) int a = 1;
    CLEAN(cu) unsigned b = 2;
    CLEAN(cl) long c = 3;
    ev(1);
    return (int)T;
}
int t1(void) {
    T = 0;
    CLEAN(ci) int a = 1;
    {
        CLEAN(ci) int b = 2;
        { CLEAN(cu) unsigned c = 3; ev(7); }
        ev(8);
    }
    ev(9);
    return (int)T;
}`, 2},
	{"declarator-lists", `
int t0(void) {
    T = 0;
    CLEAN(ci) int a = 1, b = 2, c = 3;
    ev(0);
    return (int)T;
}
int t1(void) {
    T = 0;
    int x ATTR_CLEAN(ci) = 5, y ATTR_CLEAN(ci) = 6;
    int z;
    ev(0);
    return (int)T;
}`, 2},
	{"return-value", `
int t0(void) {
    T = 0;
    CLEAN(cz) int a = 41;
    return a + 1;
}
int t1(void) {
    T = 0;
    CLEAN(cz) int a = 41;
    int r = a;
    ev(1);
    return r + (int)T % 7;
}
static int g;
static void setg(int *p) { g = 1000; }
static int readg(void) { return g; }
int t2(void) {
    g = 5;
    CLEAN(setg) int a = 0;
    return readg();
}
static struct S big(void) { struct S s = {1, 2}; return s; }
static struct S retrec(void) {
    T = 0;
    CLEAN(cz) int a = 3;
    CLEAN(cs) struct S s = {4, 5};
    return s;
}
int t3(void) { struct S r = retrec(); return r.a * 100 + (int)r.b + (int)(T % 1000); }
int t4(int x) { return 0; }
`, 4},
	{"loops", `
int t0(void) {
    T = 0;
    for (int i = 0; i < 4; i++) {
        CLEAN(ci) int a = i;
        if (i == 1) continue;
        if (i == 3) break;
        ev(50);
    }
    ev(99);
    return (int)T;
}
int t1(void) {
    T = 0;
    int i = 0;
    while (i < 5) {
        CLEAN(ci) int a = i;
        i++;
        if (a == 1) continue;
        { CLEAN(cu) unsigned b = (unsigned)a; if (a == 3) break; }
    }
    do {
        CLEAN(ci) int a = 40 + i;
        i--;
        if (i == 3) continue;
        if (i == 1) break;
    } while (i > 0);
    return (int)T;
}
int t2(void) {
    T = 0;
    for (CLEAN(ci) int i = 0; i < 3; i++) {
        CLEAN(cu) unsigned j = (unsigned)i * 10;
        if (i == 1) continue;
        ev(5);
    }
    ev(7);
    return (int)T;
}
int t3(void) {
    T = 0;
    for (int i = 0; i < 3; i++) {
        CLEAN(ci) int a = i;
        for (int j = 0; j < 3; j++) {
            CLEAN(ci) int b = 10 * i + j;
            if (j == 1) break;
            if (i == 1) continue;
        }
        if (i == 2) break;
    }
    return (int)T;
}`, 4},
	{"switch", `
int t(int k) {
    T = 0;
    CLEAN(ci) int outer = 1;
    switch (k) {
    case 0: { CLEAN(ci) int s = 20; ev(1); }
    case 1: { CLEAN(ci) int s = 21; ev(2); break; }
    case 2: { CLEAN(cu) unsigned s = 22; return (int)T; }
    case 3: ev(3);
    default: { CLEAN(cl) long s = 24; ev(4); }
    }
    ev(5);
    return (int)T;
}
int t0(void) { return t(0); }
int t1(void) { return t(1); }
int t2(void) { return t(2); }
int t3(void) { return t(3); }
int t4(void) { return t(9); }
int t5(void) {
    T = 0;
    for (int i = 0; i < 4; i++) {
        CLEAN(ci) int a = i;
        switch (i) {
        case 1: continue;
        case 2: { CLEAN(cu) unsigned b = 7; break; }
        case 3: { CLEAN(cu) unsigned b = 9; goto done; }
        }
        ev(60 + i);
    }
done:
    return (int)T;
}`, 6},
	{"goto", `
int t0(void) {
    T = 0;
    CLEAN(ci) int a = 1;
    {
        CLEAN(ci) int b = 2;
        { CLEAN(ci) int c = 3; goto out; }
    }
out:
    ev(9);
    return (int)T;
}
int t1(void) {
    T = 0;
    int n = 0;
again:
    {
        CLEAN(ci) int a = n;
        if (n++ < 3) goto again;
    }
    return (int)T;
}
int t2(void) {
    T = 0;
    int n = 0;
    {
        CLEAN(ci) int outer = 77;
again:
        {
            CLEAN(ci) int a = n;
            if (n++ < 2) goto again;
        }
        ev(1);
    }
    return (int)T;
}
int t3(void) {
    T = 0;
    {
        CLEAN(ci) int a = 1;
        goto skip;
    }
skip:
    ev(2);
    {
        goto fwd;
        ev(3);
fwd:
        ev(4);
    }
    return (int)T;
}
int t4(void) {
    T = 0;
    int i = 0;
top:
    if (i < 2) {
        CLEAN(ci) int a = i * 10;
        i++;
        goto top;
    }
    return (int)T;
}`, 5},
	{"types", `
int t0(void) {
    T = 0;
    CLEAN(cs) struct S s = {1, 2};
    CLEAN(ca) int arr[4] = {5, 6, 7, 8};
    int v = 9;
    CLEAN(cp) int *p = &v;
    CLEAN(cv) unsigned char ch = 4;
    CLEAN(cv) long wide = 6;
    auto q CLEAN(cl) = 11L;
    return (int)T;
}
int t1(void) {
    T = 0;
    int x ATTR_CLEAN(ci) = 2;
    struct S s ATTR_CLEAN(cs) = {3, 4};
    int arr[4] ATTR_CLEAN(ca) = {1, 2, 3, 4};
    return (int)T;
}`, 2},
	{"vla", `
int t(int n, int k) {
    T = 0;
    CLEAN(ci) int first = 1;
    int v[n] ATTR_CLEAN(cvla);
    v[0] = 33;
    CLEAN(cu) unsigned last = 2;
    if (k == 1) return (int)T;
    for (int i = 0; i < 3; i++) {
        int w[n + i] ATTR_CLEAN(cvla);
        w[0] = i;
        CLEAN(ci) int inner = i;
        if (i == 1) continue;
        if (i == 2 && k == 2) break;
    }
    return (int)T;
}
int t0(void) { return t(3, 0); }
int t1(void) { return t(3, 1); }
int t2(void) { return t(5, 2); }
`, 3},
	{"nested-functions-and-calls", `
static int depth(int n) {
    CLEAN(ci) int a = n;
    if (n == 0) return 0;
    return depth(n - 1) + 1;
}
int t0(void) { T = 0; int r = depth(4); return (int)T + r; }
static void helper(int *p) { CLEAN(cu) unsigned in = 5; ev(1 + (unsigned long)*p); }
int t1(void) { T = 0; CLEAN(helper) int a = 3; ev(2); return (int)T; }
`, 2},
	{"conditional-return", `
int t(int k) {
    T = 0;
    CLEAN(ci) int a = 1;
    return k ? (ev(1), 10) : (ev(2), 20);
}
int t0(void) { return t(0) + (int)T; }
int t1(void) { return t(1) + (int)T; }
int t2(void) {
    T = 0;
    CLEAN(ci) int a = 1;
    int r = 0;
    r = (a == 1 && (ev(3), 1), 5);
    return r && 1;
}
`, 3},
}

// compileCleanup builds the batch source: prelude, body, and a list of
// function names tN(void).
func cleanupBatch(c cleanupCase) fuzzBatch {
	var names []string
	for i := 0; i < c.n; i++ {
		names = append(names, fmt.Sprintf("t%d", i))
	}
	return fuzzBatch{source: cleanupPrelude + c.body, names: names}
}

func TestCleanupDifferentialGCC(t *testing.T) {
	requireJITHost(t)
	if gccErr != nil {
		t.Skip("gcc unavailable")
	}
	for _, c := range cleanupCases {
		t.Run(c.name, func(t *testing.T) {
			b := cleanupBatch(c)
			want, err := runGccBatch(t, b)
			if err != nil {
				t.Fatal(err)
			}
			got, err := runNyanccBatch(t, b)
			if err != nil {
				t.Fatal(err)
			}
			for flavor, results := range got {
				for i, v := range results {
					if i >= len(want) || v != want[i] {
						t.Errorf("%s %s: nyancc %d, gcc %v", flavor, b.names[i], v, want)
						break
					}
				}
			}
		})
	}
}

// The nyancc spelling [[nyancc::cleanup]] is the same attribute as the GNU ones.
func TestCleanupSpellingsAgree(t *testing.T) {
	requireJITHost(t)
	for _, c := range cleanupCases {
		t.Run(c.name, func(t *testing.T) {
			base := cleanupBatch(c)
			variants := map[string]string{
				"nyancc": strings.ReplaceAll(base.source, "[[gnu::cleanup(f)]]", "[[nyancc::cleanup(f)]]"),
				"__gnu":  strings.ReplaceAll(base.source, "[[gnu::cleanup(f)]]", "[[__gnu__::__cleanup__(f)]]"),
			}
			want, err := runNyanccBatch(t, base)
			if err != nil {
				t.Fatal(err)
			}
			for name, src := range variants {
				b := base
				b.source = src
				got, err := runNyanccBatch(t, b)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				for flavor := range want {
					for i := range want[flavor] {
						if got[flavor][i] != want[flavor][i] {
							t.Errorf("%s %s %s: %d vs %d", name, flavor, base.names[i], got[flavor][i], want[flavor][i])
						}
					}
				}
			}
		})
	}
}
