//go:build linux && (amd64 || arm64)

package nyancc

// Fuzzer for the precise memory rule (setjmp_memory.go). Each seed makes a
// handful of functions with scalar locals of every kind, parameters, an array
// and a record, and places one to three checkpoints (setjmp in an if, a
// switch or an assignment; sigsetjmp; getcontext) in random nesting: inside
// loops, else branches and switch cases. Random statements modify a random
// part of the objects before, between and after the checkpoints, and guarded
// jumps go back to any checkpoint that has been reached. Everything the
// function saw is folded into the result.
//
// The results of three builds are compared: nyancc under the precise rule, nyancc
// under the blunt rule and gcc -O0, which keeps all locals in memory and so
// gives a non-volatile local changed after the checkpoint the value it had at
// the jump (the definition nyancc adopted). A second generator wraps the same
// statements in try/catch and compares the two nyancc builds. NYANCC_FUZZ_N and
// NYANCC_FUZZ_SEED apply.

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
)

type frVar struct {
	name, typ string
	kind      int // 0 integer, 1 double, 2 pointer into arr
	writable  bool
}

type frGen struct {
	r        *rand.Rand
	sb       strings.Builder
	vars     []frVar
	sites    []string // buffer expressions of the sites, by index
	siteKind []int    // 0 setjmp, 1 sigsetjmp, 2 getcontext, 3 try
	nsite    int
	unwind   bool
	loops    int
	indent   int
	inTry    int
}

func (g *frGen) pick(n int) int { return g.r.Intn(n) }

func (g *frGen) line(format string, args ...any) {
	g.sb.WriteString(strings.Repeat("    ", g.indent+1))
	fmt.Fprintf(&g.sb, format, args...)
	g.sb.WriteByte('\n')
}

// bumpable names an object of type int, whose address bump() may take.
func (g *frGen) bumpable() string {
	var names []string
	for _, v := range g.vars {
		if v.typ == "int" && v.kind == 0 {
			names = append(names, v.name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return names[g.pick(len(names))]
}

func (g *frGen) intVar() *frVar {
	for tries := 0; tries < 20; tries++ {
		v := &g.vars[g.pick(len(g.vars))]
		if v.kind == 0 {
			return v
		}
	}
	// The fallback must not be a pointer or a double: casting a pointer to
	// unsigned makes the result depend on the frame layout, which differs
	// between the precise and the blunt rule by design. p0 is always an integer.
	for i := range g.vars {
		if g.vars[i].name == "p0" {
			return &g.vars[i]
		}
	}
	return &g.vars[0]
}

// uexpr is an unsigned expression over the integer objects.
func (g *frGen) uexpr(d int) string {
	if d <= 0 || g.pick(3) == 0 {
		switch g.pick(8) {
		case 0:
			return fmt.Sprintf("%du", g.pick(1000))
		case 1:
			return "(unsigned)*pp"
		case 2:
			return "(unsigned)arr[(unsigned)(" + g.intVar().name + ") % 8u]"
		case 3:
			return "(unsigned)st.a"
		case 4:
			return "(unsigned)(long)(st.b * 4.0)"
		}
		return "(unsigned)" + g.intVar().name
	}
	op := []string{"+", "-", "*", "^", "&", "|"}[g.pick(6)]
	return fmt.Sprintf("(%s %s %s)", g.uexpr(d-1), op, g.uexpr(d-1))
}

// dexpr is a bounded double expression.
func (g *frGen) dexpr() string {
	var dv []string
	for _, v := range g.vars {
		if v.kind == 1 {
			dv = append(dv, v.name)
		}
	}
	a, b := "st.b", "(double)(st.a % 50)"
	if len(dv) != 0 {
		a = dv[g.pick(len(dv))]
		b = dv[g.pick(len(dv))]
	}
	return fmt.Sprintf("(%s * 0.25 + %s * 0.25 + (double)(%s %% 1000u) * 0.5)", a, b, g.uexpr(1))
}

func (g *frGen) cond() string {
	return fmt.Sprintf("(%s %% 7u) < %du", g.uexpr(1), 1+g.pick(6))
}

func (g *frGen) assign() {
	candidates := make([]int, 0, len(g.vars))
	for i, v := range g.vars {
		if v.writable {
			candidates = append(candidates, i)
		}
	}
	switch g.pick(12) {
	case 0:
		g.line("arr[%s %% 8u] = (int)%s;", g.uexpr(1), g.uexpr(2))
		return
	case 1:
		g.line("st.a = (int)%s;", g.uexpr(2))
		return
	case 2:
		g.line("st.b = %s;", g.dexpr())
		return
	}
	if len(candidates) == 0 {
		return
	}
	v := g.vars[candidates[g.pick(len(candidates))]]
	switch v.kind {
	case 1:
		if g.pick(4) == 0 {
			g.line("%s += %s;", v.name, "0.5")
		} else {
			g.line("%s = %s;", v.name, g.dexpr())
		}
	case 2:
		g.line("%s = arr + (%s %% 8u);", v.name, g.uexpr(1))
	default:
		switch g.pick(6) {
		case 0:
			g.line("%s++;", v.name)
		case 1:
			g.line("%s ^= (%s)%s;", v.name, v.typ, g.uexpr(1))
		case 2:
			g.line("%s += (%s)%s;", v.name, v.typ, g.uexpr(1))
		case 3:
			g.line("(void)(%s = (%s)%s);", v.name, v.typ, g.uexpr(1))
		default:
			g.line("%s = (%s)%s;", v.name, v.typ, g.uexpr(2))
		}
	}
}

func (g *frGen) maybeJump() {
	if len(g.sites) == 0 || g.unwind && g.inTry == 0 {
		return
	}
	s := g.pick(len(g.sites))
	depth := g.pick(4)
	val := 1 + g.pick(3)
	arm := fmt.Sprintf("armed%d", s)
	switch g.siteKind[s] {
	case 0:
		g.line("if (%s && budget > 0) { budget--; jumpn(&%s, %d, %d); }", arm, g.sites[s], depth, val)
	case 1:
		g.line("if (%s && budget > 0) { budget--; sjumpn(&%s, %d, %d); }", arm, g.sites[s], depth, val)
	case 2:
		g.line("if (%s && budget > 0) { budget--; sink += noise(%d); setcontext(&%s); }", arm, depth, g.sites[s])
	case 3:
		g.line("if (budget > 0) { budget--; thrower(%d, %d); }", depth, val)
	}
}

func (g *frGen) block(depth int, jumpHere bool) {
	n := 1 + g.pick(3)
	for i := 0; i < n; i++ {
		g.statement(depth)
	}
	if jumpHere && g.pick(5) != 0 {
		g.maybeJump()
	}
}

func (g *frGen) site(depth int) {
	g.nsite++
	if g.nsite > 3 {
		g.assign()
		return
	}
	id := len(g.sites)
	kind := g.pick(6)
	if g.unwind {
		kind = 6
	}
	arm := fmt.Sprintf("armed%d", id)
	switch kind {
	case 0, 1:
		g.sites = append(g.sites, fmt.Sprintf("jb%d", id))
		g.siteKind = append(g.siteKind, 0)
		cond := []string{"if (setjmp(jb%d) == 0) {", "if (!setjmp(jb%d)) {", "if (setjmp(jb%d) != 0) {"}[g.pick(3)]
		g.line(cond, id)
		g.indent++
		g.line("%s = 1;", arm)
		g.block(depth+1, true)
		g.indent--
		g.line("} else {")
		g.indent++
		g.line("%s = 1;", arm)
		g.block(depth+1, true)
		g.indent--
		g.line("}")
	case 2:
		g.sites = append(g.sites, fmt.Sprintf("jb%d", id))
		g.siteKind = append(g.siteKind, 0)
		g.line("switch (setjmp(jb%d)) {", id)
		g.line("case 0: %s = 1;", arm)
		g.indent++
		g.block(depth+1, true)
		g.line("break;")
		g.indent--
		g.line("case 1:")
		g.indent++
		g.block(depth+1, true)
		g.indent--
		g.line("default:")
		g.indent++
		g.block(depth+1, false)
		g.indent--
		g.line("}")
	case 3:
		g.sites = append(g.sites, fmt.Sprintf("jb%d", id))
		g.siteKind = append(g.siteKind, 0)
		g.line("rv = setjmp(jb%d);", id)
		g.line("if (rv == 0) {")
		g.indent++
		g.line("%s = 1;", arm)
		g.block(depth+1, true)
		g.indent--
		g.line("} else { h = h * 31u + (unsigned)rv; }")
	case 4:
		g.sites = append(g.sites, fmt.Sprintf("sjb%d", id))
		g.siteKind = append(g.siteKind, 1)
		g.line("if (sigsetjmp(sjb%d, %d) == 0) {", id, g.pick(2))
		g.indent++
		g.line("%s = 1;", arm)
		g.block(depth+1, true)
		g.indent--
		g.line("} else {")
		g.indent++
		g.block(depth+1, true)
		g.indent--
		g.line("}")
	case 5:
		g.sites = append(g.sites, fmt.Sprintf("uc%d", id))
		g.siteKind = append(g.siteKind, 2)
		g.line("gc = 0; getcontext(&uc%d);", id)
		g.line("%s = 1;", arm)
		g.block(depth+1, true)
	default:
		g.sites = append(g.sites, "")
		g.siteKind = append(g.siteKind, 3)
		g.line("try {")
		g.indent++
		g.inTry++
		g.block(depth+1, true)
		g.inTry--
		g.indent--
		g.line("} catch (&E, int ev) {")
		g.indent++
		g.line("h = h * 31u + (unsigned)ev;")
		g.block(depth+1, false)
		g.indent--
		g.line("}")
	}
}

func (g *frGen) statement(depth int) {
	switch k := g.pick(14); {
	case depth < 3 && k < 3:
		g.site(depth)
	case depth < 3 && k == 3:
		g.line("if (%s) {", g.cond())
		g.indent++
		g.block(depth+1, true)
		g.indent--
		g.line("} else {")
		g.indent++
		g.block(depth+1, true)
		g.indent--
		g.line("}")
	case depth < 3 && k == 4 && g.loops < 3:
		g.loops++
		i := fmt.Sprintf("li%d", g.loops)
		g.line("for (%s = 0; %s < %d; %s++) {", i, i, 2+g.pick(3), i)
		g.indent++
		g.line("h = h * 31u + (unsigned)%s;", i)
		g.block(depth+1, true)
		g.indent--
		g.line("}")
	case depth < 3 && k == 5 && g.loops < 3:
		g.loops++
		i := fmt.Sprintf("li%d", g.loops)
		g.line("%s = 0; do {", i)
		g.indent++
		g.block(depth+1, true)
		g.indent--
		g.line("} while (++%s < %d);", i, 1+g.pick(3))
	case k == 6:
		g.line("sink += noise(%d); h = h * 31u + (unsigned)%s;", g.pick(3), g.intVar().name)
	case k == 7 && g.bumpable() != "":
		g.line("bump(&%s);", g.bumpable())
	default:
		g.assign()
	}
}

// function writes one function and returns its name.
func (g *frGen) function(id int) string {
	g.vars = nil
	g.sites, g.siteKind = nil, nil
	g.nsite, g.loops, g.indent = 0, 0, 0
	g.sb.Reset()
	types := []string{"unsigned", "int", "long", "unsigned char", "short", "unsigned long", "char"}
	nlocal := 4 + g.pick(8)
	for i := 0; i < nlocal; i++ {
		switch g.pick(5) {
		case 0:
			g.vars = append(g.vars, frVar{name: fmt.Sprintf("d%d", i), typ: "double", kind: 1})
		case 1:
			g.vars = append(g.vars, frVar{name: fmt.Sprintf("q%d", i), typ: "int *", kind: 2})
		default:
			g.vars = append(g.vars, frVar{name: fmt.Sprintf("v%d", i), typ: types[g.pick(len(types))], kind: 0})
		}
	}
	// Parameters: p0 integer, p1 long, p2 double.
	g.vars = append(g.vars, frVar{name: "p0", typ: "unsigned", kind: 0}, frVar{name: "p1", typ: "long", kind: 0}, frVar{name: "p2", typ: "double", kind: 1})
	for i := range g.vars {
		g.vars[i].writable = g.pick(10) < 6
	}
	g.vars = append(g.vars, frVar{name: "h", typ: "unsigned", kind: 0, writable: false})
	hidx := len(g.vars) - 1
	g.vars[hidx].writable = false

	var body strings.Builder
	g.sb.Reset()
	g.indent = 0
	n := 3 + g.pick(5)
	for i := 0; i < n; i++ {
		g.statement(0)
	}
	body.WriteString(g.sb.String())
	var decl strings.Builder
	fmt.Fprintf(&decl, "static int g%d(unsigned p0, long p1, double p2) {\n", id)
	decl.WriteString("    unsigned h = 17u; int rv = 0, gc = 0; volatile int budget = 4; int arr[8] = {3, 1, 4, 1, 5, 9, 2, 6}; struct pair st = {7, 1.5}; int li1 = 0, li2 = 0, li3 = 0;\n")
	decl.WriteString("    int *pp = arr + 2;\n")
	for _, v := range g.vars {
		switch {
		case strings.HasPrefix(v.name, "p") && len(v.name) == 2, v.name == "h":
		case v.kind == 1:
			fmt.Fprintf(&decl, "    double %s = %d.%d;\n", v.name, g.pick(40), g.pick(10))
		case v.kind == 2:
			fmt.Fprintf(&decl, "    int *%s = arr + %d;\n", v.name, g.pick(8))
		default:
			fmt.Fprintf(&decl, "    %s %s = (%s)%d;\n", v.typ, v.name, v.typ, g.pick(200))
		}
	}
	for i := range g.sites {
		switch g.siteKind[i] {
		case 0:
			fmt.Fprintf(&decl, "    jmp_buf jb%d;\n", i)
		case 1:
			fmt.Fprintf(&decl, "    sigjmp_buf sjb%d;\n", i)
		case 2:
			fmt.Fprintf(&decl, "    ucontext_t uc%d;\n", i)
		}
		if g.siteKind[i] != 3 {
			fmt.Fprintf(&decl, "    volatile int armed%d = 0;\n", i)
		}
	}
	decl.WriteString(body.String())
	// Fold every object into the result.
	var fold strings.Builder
	for _, v := range g.vars {
		switch {
		case v.name == "h":
		case v.kind == 1:
			fmt.Fprintf(&fold, "    h = h * 31u + (unsigned)((long)(%s * 16.0) & 0xffffff);\n", v.name)
		case v.kind == 2:
			fmt.Fprintf(&fold, "    h = h * 31u + (unsigned)*%s + (unsigned)(%s - arr);\n", v.name, v.name)
		default:
			fmt.Fprintf(&fold, "    h = h * 31u + (unsigned)%s;\n", v.name)
		}
	}
	decl.WriteString(fold.String())
	decl.WriteString("    for (int i = 0; i < 8; i++) h = h * 31u + (unsigned)arr[i];\n")
	decl.WriteString("    h = h * 31u + (unsigned)st.a + (unsigned)((long)(st.b * 16.0) & 0xffffff);\n")
	decl.WriteString("    return (int)h;\n}\n")
	return decl.String()
}

const frPrelude = returnsTwiceCPrelude + `
#include <signal.h>
struct pair { int a; double b; };
static void sjumpn(sigjmp_buf *b, int depth, int v) {
    volatile int pad = depth * 2;
    sink += noise(depth + 2);
    if (depth > 0) sjumpn(b, depth - 1, v); else siglongjmp(*b, v);
    sink += pad;
}
`

// frProgram makes the source of one seed: n generated functions and one entry
// per function.
func frProgram(seed int64, unwind bool) string {
	g := &frGen{r: rand.New(rand.NewSource(seed + 770000)), unwind: unwind}
	var out strings.Builder
	if unwind {
		out.WriteString(returnsTwiceUnwindPrelude)
	} else {
		out.WriteString(frPrelude)
	}
	n := 4
	for i := 0; i < n; i++ {
		out.WriteString(g.function(i))
	}
	for i := 0; i < n; i++ {
		fmt.Fprintf(&out, "int c%d_gen(void) { return g%d(%du, %dL, %d.25); }\n", i, i, 3+i, -5*i-1, i+2)
	}
	return out.String()
}

func TestFuzzReturnsTwice(t *testing.T) {
	requireJITHost(t)
	n := fuzzCount(12)
	base := fuzzSeedBase()
	for i := int64(0); i < int64(n); i++ {
		seed := base + i
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			source := frProgram(seed, false)
			names, precise := runCorpus(t, source, false, abi.C)
			_, blunt := runCorpus(t, source, true, abi.C)
			gcc, haveGCC := gccCorpus(t, source, names)
			for _, name := range names {
				if precise[name] != blunt[name] {
					t.Errorf("%s: precise %d, blunt %d\n%s", name, precise[name], blunt[name], fz5Keep(t, source))
				}
				if haveGCC && precise[name] != gcc[name] {
					t.Errorf("%s: precise %d, gcc -O0 %d\n%s", name, precise[name], gcc[name], fz5Keep(t, source))
				}
			}
		})
	}
}

func TestFuzzReturnsTwiceUnwind(t *testing.T) {
	requireJITHost(t)
	n := fuzzCount(12)
	base := fuzzSeedBase()
	for i := int64(0); i < int64(n); i++ {
		seed := base + i
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			source := frProgram(seed, true)
			names, precise := runCorpus(t, source, false, abi.C)
			_, blunt := runCorpus(t, source, true, abi.C)
			for _, name := range names {
				if precise[name] != blunt[name] {
					t.Errorf("%s: precise %d, blunt %d\n%s", name, precise[name], blunt[name], fz5Keep(t, source))
				}
			}
		})
	}
}
