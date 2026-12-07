package nyancc

// Statement and control-flow fuzzer: nested if/switch (fallthrough, Duff's
// device), loops with break/continue, goto, labels before C23 declarations,
// VLAs, block-scope statics, and many locals. Every program is well defined by
// construction (unsigned arithmetic, bounded loops, a bounded goto budget,
// initialized locals); gcc is the oracle.

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

type fsVar struct {
	name, ctype string
	ro          bool
}

type fsGen struct {
	r        *rand.Rand
	vars     []fsVar
	uid      int
	loops    int // enclosing loops (continue/break valid)
	breaks   int // enclosing loops or switches (break valid)
	labels   []string
	gc       string
	helpers  [][]string // parameter types of callable helpers p0..
	noStatic bool
	nodes    int
}

var fsTypes = []string{"unsigned", "unsigned", "unsigned long", "unsigned char", "unsigned short", "unsigned long long", "int", "signed char", "bool", "long long", "double", "float"}

var fsParamTypes = []string{"unsigned", "unsigned", "unsigned long", "double", "float", "unsigned char"}

func fsIsFloat(t string) bool { return t == "double" || t == "float" }

var fsConsts = []string{"0u", "1u", "2u", "3u", "7u", "255u", "256u", "65535u", "0x7fffffffu", "0x80000000u", "0xffffffffu", "0x12345678u"}

func (g *fsGen) name(p string) string { g.uid++; return fmt.Sprintf("%s%d", p, g.uid) }

func (g *fsGen) push(name, ctype string, ro bool) { g.vars = append(g.vars, fsVar{name, ctype, ro}) }

func (g *fsGen) leaf() string {
	if len(g.vars) == 0 || g.r.Intn(5) == 0 {
		if g.r.Intn(3) == 0 {
			return fmt.Sprintf("%du", g.r.Intn(100000))
		}
		return fsConsts[g.r.Intn(len(fsConsts))]
	}
	v := g.vars[g.r.Intn(len(g.vars))]
	if fsIsFloat(v.ctype) {
		return "fu(" + v.name + ")"
	}
	return "(unsigned)" + v.name
}

func (g *fsGen) expr(d int) string {
	g.nodes++
	if d <= 0 || g.r.Intn(7) == 0 {
		return g.leaf()
	}
	e := func() string { return g.expr(d - 1) }
	switch g.r.Intn(15) {
	case 0, 1, 2, 3:
		return fmt.Sprintf("(%s %s %s)", e(), []string{"+", "-", "*", "^", "|", "&"}[g.r.Intn(6)], e())
	case 4:
		return fmt.Sprintf("(%s %s (%s & 15u))", e(), []string{"<<", ">>"}[g.r.Intn(2)], e())
	case 5:
		return fmt.Sprintf("(%s %s (%s | 1u))", e(), []string{"/", "%"}[g.r.Intn(2)], e())
	case 6:
		return fmt.Sprintf("(unsigned)(%s %s %s)", e(), []string{"<", ">", "==", "!=", "<=", ">="}[g.r.Intn(6)], e())
	case 7:
		return fmt.Sprintf("(%s ? %s : %s)", e(), e(), e())
	case 8:
		return fmt.Sprintf("(unsigned)(%s)(%s)", []string{"unsigned char", "unsigned short", "signed char", "short", "int", "bool"}[g.r.Intn(6)], e())
	case 9:
		return fmt.Sprintf("(%s%s)", []string{"~", "-"}[g.r.Intn(2)], e())
	case 10:
		if len(g.helpers) > 0 {
			k := g.r.Intn(len(g.helpers))
			var a []string
			for _, pt := range g.helpers[k] {
				a = append(a, fmt.Sprintf("(%s)(%s)", pt, e()))
			}
			return fmt.Sprintf("p%d(%s)", k, strings.Join(a, ", "))
		}
		return g.leaf()
	case 11:
		return fmt.Sprintf("(unsigned)(%s %s %s)", e(), []string{"&&", "||"}[g.r.Intn(2)], e())
	case 12:
		return fmt.Sprintf("(unsigned)((unsigned long long)%s * %s >> %d)", e(), e(), g.r.Intn(40))
	case 13:
		return fmt.Sprintf("(unsigned)(!%s)", e())
	default:
		return fmt.Sprintf("(unsigned)((long long)(int)%s / (long long)((int)%s | 1) >> 1)", e(), e())
	}
}

func (g *fsGen) assignable() (fsVar, bool) {
	var c []fsVar
	for _, v := range g.vars {
		if !v.ro {
			c = append(c, v)
		}
	}
	if len(c) == 0 {
		return fsVar{}, false
	}
	return c[g.r.Intn(len(c))], true
}

func (g *fsGen) hash(e string) string { return fmt.Sprintf("h = (h ^ (%s)) * 16777619u;", e) }

func (g *fsGen) gotoStmt() string {
	if len(g.labels) == 0 || g.gc == "" {
		return ""
	}
	return fmt.Sprintf("if (%s && %s++ < 40u) goto %s;", g.cond(), g.gc, g.labels[g.r.Intn(len(g.labels))])
}

func (g *fsGen) cond() string { return g.expr(2) }

func (g *fsGen) simple() string {
	switch g.r.Intn(8) {
	case 0, 1, 2:
		if v, ok := g.assignable(); ok {
			ops := []string{"+", "-", "*", "^", "|", "&"}
			if fsIsFloat(v.ctype) {
				ops = ops[:3]
			}
			switch g.r.Intn(5) {
			case 0:
				return fmt.Sprintf("%s = (%s)(%s);", v.name, v.ctype, g.expr(3))
			case 1:
				return fmt.Sprintf("%s %s= %s;", v.name, ops[g.r.Intn(len(ops))], g.expr(2))
			case 2:
				return fmt.Sprintf("%s%s;", v.name, []string{"++", "--"}[g.r.Intn(2)])
			case 3:
				return fmt.Sprintf("%s%s;", []string{"++", "--"}[g.r.Intn(2)], v.name)
			default:
				return fmt.Sprintf("%s = %s;", v.name, g.expr(2))
			}
		}
	case 3:
		return g.hash(g.expr(3))
	case 4:
		if g.loops > 0 {
			if g.r.Intn(2) == 0 {
				return fmt.Sprintf("if (%s) continue;", g.cond())
			}
		}
		if g.breaks > 0 {
			return fmt.Sprintf("if (%s) break;", g.cond())
		}
	case 5:
		if s := g.gotoStmt(); s != "" {
			return s
		}
	case 6:
		if g.r.Intn(8) == 0 {
			return fmt.Sprintf("if (%s) return (int)h ^ %s;", g.cond(), g.expr(1))
		}
	}
	return g.hash(g.expr(2))
}

func (g *fsGen) block(d, n int) string {
	mark := len(g.vars)
	var b strings.Builder
	b.WriteString("{ ")
	for i := 0; i < n; i++ {
		if g.r.Intn(4) == 0 {
			t := fsTypes[g.r.Intn(len(fsTypes))]
			nm := g.name("t")
			fmt.Fprintf(&b, "%s %s = (%s)(%s); ", t, nm, t, g.expr(2))
			g.push(nm, t, false)
		}
		b.WriteString(g.stmt(d))
		b.WriteString(" ")
	}
	b.WriteString("}")
	g.vars = g.vars[:mark]
	return b.String()
}

func (g *fsGen) body(d int) string { return g.block(d-1, 1+g.r.Intn(3)) }

func (g *fsGen) stmt(d int) string {
	if d <= 0 {
		return g.simple()
	}
	switch g.r.Intn(16) {
	case 0, 1:
		s := fmt.Sprintf("if (%s) %s", g.cond(), g.body(d))
		if g.r.Intn(2) == 0 {
			s += " else " + g.body(d)
		}
		return s
	case 2, 3:
		return g.switchStmt(d)
	case 4, 5:
		i := g.name("i")
		g.push(i, "unsigned", true)
		g.loops++
		g.breaks++
		var s string
		k := 1 + g.r.Intn(6)
		switch g.r.Intn(3) {
		case 0:
			s = fmt.Sprintf("for (unsigned %s = 0; %s < %du; %s++) %s", i, i, k, i, g.body(d))
		case 1:
			j := g.name("j")
			g.push(j, "unsigned", true)
			s = fmt.Sprintf("for (unsigned %s = 0, %s = %du; %s < %s; %s++, %s--) %s", i, j, k+3, i, j, i, j, g.body(d))
			g.vars = g.vars[:len(g.vars)-1]
		default:
			s = fmt.Sprintf("for (unsigned %s = %du; %s > 0; %s -= 1u) %s", i, k, i, i, g.body(d))
		}
		g.loops--
		g.breaks--
		g.vars = g.vars[:len(g.vars)-1]
		return s
	case 6:
		c := g.name("c")
		g.push(c, "unsigned", true)
		g.loops++
		g.breaks++
		var s string
		k := 1 + g.r.Intn(5)
		if g.r.Intn(2) == 0 {
			s = fmt.Sprintf("{ unsigned %s = 0; while (%s++ < %du) %s }", c, c, k, g.body(d))
		} else {
			// continue in a do-while jumps to the controlling expression.
			s = fmt.Sprintf("{ unsigned %s = 0; do %s while (++%s < %du); }", c, g.body(d), c, k)
		}
		g.loops--
		g.breaks--
		g.vars = g.vars[:len(g.vars)-1]
		return s
	case 7:
		c := g.name("c")
		g.push(c, "unsigned", true)
		g.loops++
		g.breaks++
		s := fmt.Sprintf("{ unsigned %s = 0; for (;;) { if (++%s > %du) break; %s } }", c, c, 1+g.r.Intn(5), g.stmt(d-1))
		g.loops--
		g.breaks--
		g.vars = g.vars[:len(g.vars)-1]
		return s
	case 8:
		return g.duff(d)
	case 9:
		return g.vla(d)
	case 10:
		if g.noStatic {
			return g.simple()
		}
		st := g.name("st")
		if g.r.Intn(2) == 0 {
			return fmt.Sprintf("{ static unsigned long %s = %du; %s = %s * 31u + %s; %s }", st, g.r.Intn(1000), st, st, g.expr(2), g.hash("(unsigned)"+st))
		}
		return fmt.Sprintf("{ static unsigned %s[4] = {1u, 2u}; %s[%s & 3u] += %s; %s }", st, st, g.expr(1), g.expr(2), g.hash(st+"[0] ^ "+st+"[1] ^ "+st+"[3]"))
	case 11:
		return g.block(d-1, 2+g.r.Intn(3))
	case 12:
		// local forward goto within a block
		l := g.name("M")
		saved := g.labels
		g.labels = append(append([]string{}, saved...), l)
		s := fmt.Sprintf("{ %s %s %s: %s }", g.stmt(d-1), g.gotoLocal(l), l, g.stmt(d-1))
		g.labels = saved
		return s
	default:
		return g.simple()
	}
}

func (g *fsGen) gotoLocal(l string) string {
	return fmt.Sprintf("if (%s) goto %s;", g.cond(), l)
}

func (g *fsGen) switchStmt(d int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "switch ((int)(%s %% 6u)) { ", g.expr(2))
	g.breaks++
	cases := g.r.Perm(6)[:1+g.r.Intn(5)]
	hasDefault := g.r.Intn(2) == 0
	n := len(cases)
	if hasDefault {
		n++
	}
	order := g.r.Perm(n)
	extra := 6
	for _, o := range order {
		if o < len(cases) {
			fmt.Fprintf(&b, "case %d: ", cases[o])
			if g.r.Intn(4) == 0 && extra < 9 {
				fmt.Fprintf(&b, "case %d: ", extra) // extra labels, never selected
				extra++
			}
		} else {
			b.WriteString("default: ")
		}
		mark := len(g.vars)
		b.WriteString(g.stmt(d - 1))
		g.vars = g.vars[:mark]
		if g.r.Intn(3) != 0 {
			b.WriteString(" break; ")
		} // else falls through
		b.WriteString(" ")
	}
	g.breaks--
	b.WriteString("}")
	return b.String()
}

func (g *fsGen) duff(d int) string {
	n, q := g.name("n"), g.name("q")
	ne := g.expr(2)
	g.push(n, "unsigned", true)
	s := fmt.Sprintf("{ unsigned %s = (%s %% 9u) + 1u; unsigned %s = (%s + 3u) / 4u; switch (%s %% 4u) { case 0: do { %s case 3: %s case 2: %s case 1: %s } while (--%s > 0u); } }",
		n, ne, q, n, n, g.simple(), g.simple(), g.simple(), g.simple(), q)
	g.vars = g.vars[:len(g.vars)-1]
	return s
}

func (g *fsGen) vla(d int) string {
	n, a, i, s := g.name("n"), g.name("va"), g.name("i"), g.name("s")
	mark := len(g.vars)
	var b strings.Builder
	fmt.Fprintf(&b, "{ unsigned %s = (%s %% 9u) + 1u; ", n, g.expr(2))
	g.push(n, "unsigned", true)
	switch g.r.Intn(3) {
	case 0:
		fmt.Fprintf(&b, "unsigned long %s[%s]; unsigned long %s = 0; ", a, n, s)
		g.push(i, "unsigned", true)
		fmt.Fprintf(&b, "for (unsigned %s = 0; %s < %s; %s++) %s[%s] = (unsigned long)(%s); ", i, i, n, i, a, i, g.expr(2))
		fmt.Fprintf(&b, "for (unsigned %s = 0; %s < %s; %s++) %s += %s[%s] * (%s + 1); ", i, i, n, i, s, a, i, i)
		fmt.Fprintf(&b, "%s %s ", g.hash("(unsigned)"+s), g.hash(fmt.Sprintf("(unsigned)(sizeof %s / sizeof %s[0])", a, a)))
	case 1:
		m := g.name("m")
		fmt.Fprintf(&b, "int %s[%s][%s + 1]; unsigned %s = 0; ", m, n, n, s)
		g.push(i, "unsigned", true)
		fmt.Fprintf(&b, "for (unsigned %s = 0; %s < %s; %s++) for (unsigned %s = 0; %s <= %s; %s++) %s[%s][%s] = (int)(%s ^ %s * %s); ", i, i, n, i, a, a, n, a, m, i, a, g.expr(1), i, a)
		fmt.Fprintf(&b, "for (unsigned %s = 0; %s < %s; %s++) %s += (unsigned)%s[%s][%s] + %s[%s][0]; ", i, i, n, i, s, m, i, i, m, i)
		fmt.Fprintf(&b, "%s %s ", g.hash(s), g.hash(fmt.Sprintf("(unsigned)sizeof %s", m)))
	default:
		fmt.Fprintf(&b, "typedef unsigned char vt[%s + 2]; vt %s; vt *pv = &%s; unsigned %s = 0; ", n, a, a, s)
		g.push(i, "unsigned", true)
		fmt.Fprintf(&b, "for (unsigned %s = 0; %s < sizeof %s; %s++) (*pv)[%s] = (unsigned char)(%s); ", i, i, a, i, i, g.expr(2))
		fmt.Fprintf(&b, "for (unsigned %s = 0; %s < sizeof(vt); %s++) %s = %s * 3u + a_%s; ", i, i, i, s, s, "x")
		_ = a
	}
	g.vars = g.vars[:mark+1]
	b.WriteString(g.stmt(d - 1))
	b.WriteString(" }")
	g.vars = g.vars[:mark]
	return strings.ReplaceAll(b.String(), "a_x", "(*pv)[0]")
}

// genFunc builds one function of m top-level items with labels and gotos.
func (g *fsGen) genFunc(name string, ptypes []string, helper bool) string {
	params := len(ptypes)
	g.vars = nil
	g.labels = nil
	var b strings.Builder
	var args []string
	for i := 0; i < params; i++ {
		args = append(args, fmt.Sprintf("%s a%d", ptypes[i], i))
	}
	if params == 0 {
		args = []string{"void"}
	}
	ret := "int"
	if helper {
		ret = "unsigned"
	}
	fmt.Fprintf(&b, "%s %s(%s) {\n  unsigned h = %du;\n", ret, name, strings.Join(args, ", "), g.r.Intn(1<<30))
	for i := 0; i < params; i++ {
		g.push(fmt.Sprintf("a%d", i), ptypes[i], false)
	}
	nv := 3 + g.r.Intn(8)
	if g.r.Intn(4) == 0 {
		nv = 20 + g.r.Intn(40) // register pressure
	}
	for i := 0; i < nv; i++ {
		t := fsTypes[g.r.Intn(len(fsTypes))]
		nm := fmt.Sprintf("v%d", i)
		fmt.Fprintf(&b, "  %s %s = (%s)(%du);\n", t, nm, t, g.r.Intn(1<<20)*7+i)
		g.push(nm, t, false)
	}
	g.gc = "gc"
	b.WriteString("  unsigned gc = 0;\n")
	nl := 0
	if !helper {
		nl = g.r.Intn(4)
	}
	for i := 0; i < nl; i++ {
		g.labels = append(g.labels, fmt.Sprintf("L%d", i))
	}
	// A helper may not goto (kept simple); a function with labels gets items.
	m := 4 + g.r.Intn(8)
	items := make([]string, m)
	for i := range items {
		if g.r.Intn(6) == 0 {
			// labelled C23 declaration, used only by the items that follow within it.
			z := g.name("z")
			mark := len(g.vars)
			ze := g.expr(2)
			g.push(z, "unsigned", false)
			items[i] = fmt.Sprintf("%s: unsigned %s = %s; %s %s", g.name("D"), z, ze, g.stmt(2), g.hash("(unsigned)"+z))
			g.vars = g.vars[:mark]
			continue
		}
		items[i] = g.stmt(3)
	}
	pre := make([]string, m)
	for i := 0; i < nl; i++ {
		p := g.r.Intn(m)
		pre[p] += fmt.Sprintf("L%d: ", i)
	}
	for _, v := range g.vars {
		_ = v
	}
	for i, it := range items {
		b.WriteString("  " + pre[i] + it + "\n")
	}
	// Label never reached by a goto still needs definition: all declared labels are placed above.
	for _, v := range g.vars {
		leaf := "(unsigned)" + v.name
		if fsIsFloat(v.ctype) {
			leaf = "fu(" + v.name + ")"
		}
		fmt.Fprintf(&b, "  %s\n", g.hash(leaf))
	}
	if helper {
		b.WriteString("  return h;\n}\n")
	} else {
		b.WriteString("  return (int)(h ^ (h >> 16));\n}\n")
	}
	return b.String()
}

func fsProgram(seed int64) fuzzBatch {
	g := &fsGen{r: rand.New(rand.NewSource(seed))}
	var b strings.Builder
	b.WriteString("#include <stdbool.h>\nstatic unsigned fu(double x) { return x < 1e9 && x > -1e9 ? (unsigned)(long)x : 5u; }\n")
	// helpers: pure
	nh := 1 + g.r.Intn(3)
	g.noStatic = true
	var hsrc []string
	for i := 0; i < nh; i++ {
		ar := 1 + g.r.Intn(4)
		if g.r.Intn(4) == 0 {
			ar = 6 + g.r.Intn(10) // arguments beyond the registers
		}
		var pt []string
		for j := 0; j < ar; j++ {
			pt = append(pt, fsParamTypes[g.r.Intn(len(fsParamTypes))])
		}
		hsrc = append(hsrc, g.genFunc(fmt.Sprintf("p%d", i), pt, true))
		g.helpers = append(g.helpers, pt)
	}
	// helpers may only call earlier helpers; regenerate sequentially is not
	// needed since g.helpers was filled as they were produced.
	for _, s := range hsrc {
		b.WriteString(s)
	}
	g.noStatic = false
	names := fzxNames(5)
	for _, n := range names {
		b.WriteString(g.genFunc(n, nil, false))
	}
	return fuzzBatch{source: b.String(), names: names}
}

func TestFuzzStatements(t *testing.T) {
	requireJITHost(t)
	n := fuzzCount(3)
	base := fuzzSeedBase()
	var st fzxStats
	for i := int64(0); i < int64(n); i++ {
		seed := i + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			fzxCompare(t, &st, fsProgram(seed), "")
		})
	}
	st.report(t, "statements")
}
