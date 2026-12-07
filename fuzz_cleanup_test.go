package nyancc

// Clean-up fuzzer. Random control flow (nested blocks, if, for, while, do,
// switch with fall-through, break, continue, goto out and back, early return)
// is decorated with objects that have a cleanup attribute (scalars, a record,
// an array, a VLA, a for-init object). The clean-up functions fold a trace
// hash that the function returns, so the order of the calls, the number of
// calls and the values the objects held are all observed. gcc 13 is the oracle
// for the GNU spellings; the generators never jump past a declaration, which
// nyancc rejects on purpose.

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

const fccPrelude = `
static unsigned long T;
static void ev(unsigned long x) { T = T * 1000003u + x + 1u; }
static void ci(int *p) { ev(100 + (unsigned long)*p); }
static void cu(unsigned *p) { ev(200 + *p); }
static void cl(long *p) { ev(300 + (unsigned long)*p); *p = 0; }
struct S { int a; long b; };
static void cs(struct S *p) { ev(600 + (unsigned long)p->a + (unsigned long)p->b); }
static void ca(int (*p)[3]) { ev(700 + (unsigned long)(*p)[0] + (unsigned long)(*p)[2]); }
static void cv(int (*p)[]) { ev(900 + (unsigned long)(*p)[0]); }
`

type fccGen struct {
	r       *rand.Rand
	uid     int
	loops   int // enclosing loops (continue valid)
	breaks  int // enclosing loops or switches (break valid)
	labels  []string
	spelled int
}

func (g *fccGen) name(p string) string { g.uid++; return fmt.Sprintf("%s%d", p, g.uid) }

func (g *fccGen) attr(fn string) string {
	if g.spelled == 0 {
		return "[[gnu::cleanup(" + fn + ")]]"
	}
	return "__attribute__((cleanup(" + fn + ")))"
}

func (g *fccGen) expr() string {
	switch g.r.Intn(4) {
	case 0:
		return "x"
	case 1:
		return fmt.Sprintf("x * %du + %du", 1+g.r.Intn(5), g.r.Intn(9))
	case 2:
		return fmt.Sprintf("(x ^ %du) & 7u", g.r.Intn(8))
	}
	return fmt.Sprintf("%du", g.r.Intn(20))
}

func (g *fccGen) cond() string {
	return fmt.Sprintf("(x + %du) %% %du < %du", g.r.Intn(7), 2+g.r.Intn(3), 1+g.r.Intn(2))
}

// object declares one cleanup object. It is a declaration, so the caller must
// keep jumps from entering the block after it.
func (g *fccGen) object() string {
	n := g.name("o")
	switch g.r.Intn(7) {
	case 0:
		return fmt.Sprintf("%s int %s = (int)(%s); ", g.attr("ci"), n, g.expr())
	case 1:
		return fmt.Sprintf("%s unsigned %s = %s; ", g.attr("cu"), n, g.expr())
	case 2:
		return fmt.Sprintf("%s long %s = (long)(%s); x += (unsigned)%s; ", g.attr("cl"), n, g.expr(), n)
	case 3:
		return fmt.Sprintf("%s struct S %s = { (int)(%s), (long)x }; ", g.attr("cs"), n, g.expr())
	case 4:
		if g.spelled == 1 {
			return fmt.Sprintf("int %s[3] __attribute__((cleanup(ca))) = { (int)(%s), 1, (int)x }; ", n, g.expr())
		}
		return fmt.Sprintf("int %s[3] __attribute__((cleanup(ca))) = { 2, (int)(%s), 5 }; ", n, g.expr())
	case 5:
		return fmt.Sprintf("int %s[(x & 3u) + 1] __attribute__((cleanup(cv))); %s[0] = (int)(%s); ", n, n, g.expr())
	}
	return fmt.Sprintf("%s unsigned long %s = (unsigned long)(%s); (void)%s; ", g.attr("cu_l"), n, g.expr(), n)
}

func (g *fccGen) simple() string {
	switch g.r.Intn(6) {
	case 0, 1:
		return fmt.Sprintf("ev(%d);", g.r.Intn(50))
	case 2:
		return fmt.Sprintf("x = %s;", g.expr())
	case 3:
		return fmt.Sprintf("ev(x + %du);", g.r.Intn(10))
	case 4:
		return fmt.Sprintf("x += %du;", g.r.Intn(4))
	}
	return fmt.Sprintf("ev(%du);", g.r.Intn(7))
}

func (g *fccGen) jump() string {
	switch g.r.Intn(5) {
	case 0:
		if g.loops > 0 {
			return fmt.Sprintf("if (%s) continue;", g.cond())
		}
	case 1:
		if g.breaks > 0 {
			return fmt.Sprintf("if (%s) break;", g.cond())
		}
	case 2:
		return fmt.Sprintf("if (%s) return (int)(x + %du);", g.cond(), g.r.Intn(9))
	case 3:
		if len(g.labels) > 0 {
			return fmt.Sprintf("if (%s && gc++ < 6u) goto %s;", g.cond(), g.labels[g.r.Intn(len(g.labels))])
		}
	}
	return g.simple()
}

func (g *fccGen) block(d int) string {
	var b strings.Builder
	b.WriteString("{ ")
	n := 1 + g.r.Intn(4)
	for i := 0; i < n; i++ {
		if g.r.Intn(3) == 0 {
			b.WriteString(g.object())
		}
		b.WriteString(g.stmt(d))
		b.WriteString(" ")
	}
	b.WriteString("}")
	return b.String()
}

func (g *fccGen) body(d int) string { return g.block(d - 1) }

func (g *fccGen) stmt(d int) string {
	if d <= 0 {
		return g.jump()
	}
	switch g.r.Intn(12) {
	case 0, 1:
		s := fmt.Sprintf("if (%s) %s", g.cond(), g.body(d))
		if g.r.Intn(2) == 0 {
			s += " else " + g.body(d)
		}
		return s
	case 2, 3:
		i := g.name("i")
		g.loops++
		g.breaks++
		var s string
		if g.r.Intn(3) == 0 {
			// the loop's own declaration carries the clean-up
			s = fmt.Sprintf("for (%s int %s = 0; %s < %d; %s++) %s", g.attr("ci"), i, i, 1+g.r.Intn(4), i, g.body(d))
		} else {
			s = fmt.Sprintf("for (int %s = 0; %s < %d; %s++) %s", i, i, 1+g.r.Intn(4), i, g.body(d))
		}
		g.loops--
		g.breaks--
		return s
	case 4:
		c := g.name("c")
		g.loops++
		g.breaks++
		var s string
		if g.r.Intn(2) == 0 {
			s = fmt.Sprintf("{ unsigned %s = 0; while (%s++ < %du) %s }", c, c, 1+g.r.Intn(4), g.body(d))
		} else {
			s = fmt.Sprintf("{ unsigned %s = 0; do %s while (++%s < %du); }", c, g.body(d), c, 1+g.r.Intn(4))
		}
		g.loops--
		g.breaks--
		return s
	case 5, 6:
		return g.switchStmt(d)
	case 7:
		return g.block(d - 1)
	case 8, 9:
		return g.jump()
	default:
		return g.simple()
	}
}

func (g *fccGen) switchStmt(d int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "switch ((int)(%s %% 4u)) { ", g.expr())
	g.breaks++
	order := g.r.Perm(4)[:1+g.r.Intn(4)]
	for _, c := range order {
		fmt.Fprintf(&b, "case %d: ", c)
		switch g.r.Intn(4) {
		case 0:
			b.WriteString(g.simple() + " ")
		case 1:
			b.WriteString(g.block(d-1) + " ")
		case 2:
			b.WriteString(g.block(d-1) + " break; ")
		default:
			b.WriteString(g.simple() + " " + g.jump() + " ")
		}
	}
	if g.r.Intn(2) == 0 {
		b.WriteString("default: " + g.block(d-1) + " ")
	}
	b.WriteString("}")
	g.breaks--
	return b.String()
}

// function builds one function. Labels sit on top-level items only, and no
// top-level item declares a clean-up object, so no goto enters a scope.
func (g *fccGen) function(name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "int %s(void) {\n  unsigned x = %du;\n  unsigned gc = 0;\n  T = 0;\n", name, g.r.Intn(9))
	nl := g.r.Intn(3)
	g.labels = nil
	for i := 0; i < nl; i++ {
		g.labels = append(g.labels, g.name("L"))
	}
	m := 3 + g.r.Intn(5)
	items := make([]string, m)
	for i := range items {
		items[i] = g.stmt(3)
	}
	pre := make([]string, m)
	for _, l := range g.labels {
		pre[g.r.Intn(m)] += l + ": "
	}
	for i, it := range items {
		b.WriteString("  " + pre[i] + it + "\n")
	}
	b.WriteString("  return (int)(x + 1u);\n}\n")
	return b.String()
}

func fccProgram(seed int64) fuzzBatch {
	g := &fccGen{r: rand.New(rand.NewSource(seed)), spelled: int(seed & 1)}
	var b strings.Builder
	b.WriteString(fccPrelude)
	b.WriteString("static void cu_l(unsigned long *p) { ev(400 + (unsigned long)*p); }\n")
	names := fzxNames(4)
	var wrappers strings.Builder
	for _, n := range names {
		b.WriteString(g.function("h" + n))
		fmt.Fprintf(&wrappers, "int %s(void) { int r = h%s(); return (int)(T ^ ((unsigned long)r * 2654435761u)); }\n", n, n)
	}
	b.WriteString(wrappers.String())
	return fuzzBatch{source: b.String(), names: names}
}

func TestFuzzCleanup(t *testing.T) {
	requireJITHost(t)
	n := fuzzCount(12)
	base := fuzzSeedBase()
	var st fzxStats
	for i := int64(0); i < int64(n); i++ {
		seed := i + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			fzxCompare(t, &st, fccProgram(seed), "")
		})
	}
	st.report(t, "cleanup")
}
