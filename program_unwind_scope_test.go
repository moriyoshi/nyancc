package nyancc

import (
	"fmt"
	"testing"
)

// nyancc-only scope actions: parameter clean-ups, [[nyancc::scope]] and
// [[nyancc::defer]]. gcc has none of them, so the expectations are written out.
// ev(d) appends one decimal digit to the trace T.

const scopePrelude = `
static long T;
static void ev(int d) { T = T * 10 + d; }
static void c1(int *p) { ev(*p); }
static void cl(long *p) { ev((int)*p); }
struct Big { long a, b, c, d, e; };
static void cb(struct Big *p) { ev((int)p->e); }
static void cz(int *p) { ev(*p); *p = 0; }
#define DEFER [[nyancc::defer]]
#define SCOPE [[nyancc::scope]]
`

type scopeCase struct {
	name string
	body string
	want []int32
}

var scopeCases = []scopeCase{
	{"param-basic", `
int t0(void) { return 0; }
static int g0(int a [[nyancc::cleanup(c1)]]) { T = 0; a = 5; return 1; }
int t1(void) { T = 0; int r = g0(3); return (int)T * 10 + r; }
`, []int32{0, 51}},
	{"param-order", `
static int g(int a [[nyancc::cleanup(c1)]], int b [[nyancc::cleanup(c1)]], long c [[nyancc::cleanup(cl)]]) {
    [[nyancc::cleanup(c1)]] int local = 9;
    if (a == 1) return 100;
    { [[nyancc::cleanup(c1)]] int inner = 8; }
    return 200;
}
int t0(void) { T = 0; int r = g(1, 2, 3); return (int)T * 1000 + r; }
int t1(void) { T = 0; int r = g(0, 2, 3); return (int)T * 1000 + r; }
`, []int32{9321*1000 + 100, 89320*1000 + 200}},
	{"param-spellings", `
static int g(__attribute__((cleanup(c1))) int a, int b __attribute__((cleanup(c1)))) { return a + b; }
static int h([[gnu::cleanup(c1)]] int a, int __attribute__((__cleanup__(c1))) b) { return a * b; }
int t0(void) { T = 0; int r = g(2, 3); return (int)T * 100 + r; }
int t1(void) { T = 0; int r = h(2, 3); return (int)T * 100 + r; }
`, []int32{32*100 + 5, 32*100 + 6}},
	{"param-large-record-and-modify", `
static int g(struct Big b [[nyancc::cleanup(cb)]], int x [[nyancc::cleanup(cz)]]) {
    b.e = 4;
    x += 2;
    return x;
}
int t0(void) { T = 0; struct Big b = {1, 2, 3, 4, 5}; int r = g(b, 1); return (int)T * 10 + r + (int)b.e; }
static int rec(int n [[nyancc::cleanup(c1)]]) { if (n == 0) return 0; return rec(n - 1) + 1; }
int t1(void) { T = 0; int r = rec(3); return (int)T * 10 + r; }
`, []int32{(34)*10 + 3 + 5, 123*10 + 3}},
	{"scope-for-break-continue", `
int t0(void) {
    T = 0;
    for (int i = 0; i < 4; i++) {
        SCOPE for ([[nyancc::cleanup(c1)]] int c = 1 + i; c; c = 0) {
            if (i == 0) continue;
            if (i == 2) break;
            ev(9);
        }
        ev(7);
    }
    return (int)T;
}
int t1(void) {
    T = 0;
    int i = 0;
    while (1) {
        SCOPE for ([[nyancc::cleanup(c1)]] int c = 5; i < 100; i = 100) {
            { [[nyancc::cleanup(c1)]] int d = 6; if (T == 0) { T = 1; continue; } }
            break;
        }
        if (i == 100) break;
        ev(8);
    }
    return (int)T;
}
int t2(void) {
    T = 0;
    switch (1) {
    case 1:
        SCOPE for ([[nyancc::cleanup(c1)]] int c = 3; c; c = 0) {
            ev(1);
            break;
        }
        ev(2);
    case 2: ev(4);
    }
    ev(5);
    return (int)T;
}
static int nest(void) {
    T = 0;
    for (;;) {
        SCOPE for ([[nyancc::cleanup(c1)]] int a = 1; a; a = 0)
            SCOPE for ([[nyancc::cleanup(c1)]] int b = 2; b; b = 0)
                { if (T == 0) return 5; }
    }
}
int t3(void) { int r = nest(); return (int)T * 10 + r; }
`, []int32{19073, 16565, 135, 215}},
	{"defer-order", `
int t0(void) {
    T = 0;
    DEFER ev(1);
    DEFER ev(2);
    ev(3);
    return (int)T;
}
int t1(void) {
    T = 0;
    {
        [[nyancc::cleanup(c1)]] int a = 4;
        DEFER ev(5);
        [[nyancc::cleanup(c1)]] int b = 6;
        DEFER { ev(7); ev(8); }
    }
    return (int)T;
}
int t2(void) {
    int x = 1;
    T = 0;
    {
        DEFER ev(x);
        x = 2;
        { DEFER ev(x * 10); x = 3; }
        x = 4;
    }
    return (int)T;
}
`, []int32{3, 78654, 304}},
	{"defer-exits", `
static int f(int k) {
    int x = 1;
    DEFER ev(x);
    for (int i = 0; i < 3; i++) {
        DEFER ev(i + 5);
        if (k == 0 && i == 0) continue;
        if (k == 0 && i == 1) break;
        if (k == 1 && i == 1) { x = 9; return x; }
    }
    switch (k) {
    case 2: { DEFER ev(3); break; }
    case 3: { DEFER ev(4); goto done; }
    }
    ev(0);
done:
    return x;
}
int t0(void) { T = 0; int r = f(0); return (int)T * 10 + r; }
int t1(void) { T = 0; int r = f(1); return (int)T * 100 + r; }
int t2(void) { T = 0; int r = f(2); return (int)T * 100 + r; }
int t3(void) { T = 0; int r = f(3); return (int)T * 100 + r; }
`, []int32{5601*10 + 1, 569*100 + 9, 567301*100 + 1, 56741*100 + 1}},
	{"defer-return-value-and-calls", `
static int sidefx;
static int f(void) { int v = 3; DEFER { sidefx = 40; v = 5; } return v + sidefx; }
int t0(void) { sidefx = 1; int r = f(); return r * 100 + sidefx; }
static void bump(int *p) { *p += 1; }
static int g(void) {
    int count = 0;
    [[nyancc::cleanup(bump)]] int a = 0;
    DEFER { ev(count); count = 7; }
    return count;
}
int t1(void) { T = 0; int r = g(); return (int)T * 10 + r; }
`, []int32{4*100 + 40, 0}},
	{"defer-in-loop-and-selection", `
int t0(void) {
    T = 0;
    for (int i = 0; i < 3; i++) if (i != 1) DEFER ev(i + 1);
    ev(9);
    return (int)T;
}
int t1(void) {
    T = 0;
    int k = 2;
    while (k--) DEFER ev(k + 4);
    if (k) ; else DEFER ev(8);
    ev(7);
    return (int)T;
}
`, []int32{139, 547},
	},
}

func TestScopeActionsNyanccOnly(t *testing.T) {
	requireJITHost(t)
	for _, c := range scopeCases {
		t.Run(c.name, func(t *testing.T) {
			b := fuzzBatch{source: scopePrelude + c.body}
			for i := range c.want {
				b.names = append(b.names, fmt.Sprintf("t%d", i))
			}
			got, err := runNyanccBatch(t, b)
			if err != nil {
				t.Fatal(err)
			}
			for flavor, results := range got {
				for i, v := range results {
					if v != c.want[i] {
						t.Errorf("%s t%d = %d, want %d", flavor, i, v, c.want[i])
					}
				}
			}
		})
	}
}
