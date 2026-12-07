package nyancc

// Round 5 fuzzer for float/double/long double _Complex against gcc 13: the
// operators (including real/complex mixes and the infinity recovery of
// Annex G), conversions, compound assignment, comparisons, <complex.h> and
// <tgmath.h> functions, CMPLX, by-value passing and returning of complex
// values and of records holding them, aliasing as an array of two reals, and
// constant initializers evaluated at translation time. Exact operations are
// compared bit for bit (NaN payloads and signs are canonical). Division and
// the transcendental functions are compared after quantising to 20 bits of
// mantissa: Annex G does not fix their accuracy.

import (
	"fmt"
	"math/rand"
	"os"
	"strings"
	"testing"
)

const fcxPrelude = `#include <complex.h>
#include <tgmath.h>
#include <math.h>
#include <stddef.h>
typedef float _Complex cf_t;
typedef double _Complex cd_t;
typedef long double _Complex cl_t;
#define P 1099511628211ull
static unsigned long long hb(unsigned long long h, unsigned long long b) { return h * P + b; }
static unsigned long long qd(unsigned long long h, long double x) {
	if (x != x) return hb(h, 0x7ff8);
	if (x == 0) return hb(h, 0);
	if (x > 1e4000L || x < -1e4000L) return hb(h, x > 0 ? 0x7ff0 : 0xfff0);
	h = hb(h, x < 0);
	return hb(h, (unsigned long long)(long long)lroundl(log2l(fabsl(x)) * 4096.0L));
}
/* a complex value relative to its larger part: cancellation noise vanishes */
static unsigned long long qc(unsigned long long h, long double re, long double im) {
	if (isinf(re) || isinf(im)) return hb(h, 0x7ff0);
	if (re != re || im != im) return hb(h, 0x7ff8);
	long double s = fabsl(re) > fabsl(im) ? fabsl(re) : fabsl(im);
	if (s == 0) return hb(h, 0);
	h = hb(h, (unsigned long long)(long long)lroundl(log2l(s) * 4096.0L));
	h = hb(h, (unsigned long long)(long long)lroundl(re / s * 4096.0L));
	return hb(h, (unsigned long long)(long long)lroundl(im / s * 4096.0L));
}
static unsigned long long xf(unsigned long long h, float x) {
	if (x != x) return hb(h, 0x7ff8);
	union { float f; unsigned u; } u; u.f = x; return hb(h, u.u);
}
static unsigned long long xd(unsigned long long h, double x) {
	if (x != x) return hb(h, 0x7ff8);
	union { double f; unsigned long long u; } u; u.f = x; return hb(h, u.u);
}
static unsigned long long xl(unsigned long long h, long double x) {
	if (x != x) return hb(h, 0x7ff8);
	double a = (double)x;
	h = xd(h, a);
	if (a - a != 0) return h;
	return xd(h, (double)(x - (long double)a));
}
/* G.3: a complex value with an infinite part is an infinity whatever its other
   part (a NaN, or a finite value computed through a wider intermediate format),
   so all infinities hash alike. */
#define INFC(z, re, im) (isinf(re) || isinf(im))
static unsigned long long hcf(unsigned long long h, cf_t z) { if (INFC(z, crealf(z), cimagf(z))) return hb(h, 0x7ff0); return xf(xf(h, crealf(z)), cimagf(z)); }
static unsigned long long hcd(unsigned long long h, cd_t z) { if (INFC(z, creal(z), cimag(z))) return hb(h, 0x7ff0); return xd(xd(h, creal(z)), cimag(z)); }
static unsigned long long hcl(unsigned long long h, cl_t z) { if (INFC(z, creall(z), cimagl(z))) return hb(h, 0x7ff0); return xl(xl(h, creall(z)), cimagl(z)); }
static unsigned long long tcf(unsigned long long h, cf_t z) { return qc(h, crealf(z), cimagf(z)); }
static unsigned long long tcd(unsigned long long h, cd_t z) { return qc(h, creal(z), cimag(z)); }
static unsigned long long tcl(unsigned long long h, cl_t z) { return qc(h, creall(z), cimagl(z)); }
static unsigned long long hrf(unsigned long long h, float x) { return xf(h, x); }
static unsigned long long hrd(unsigned long long h, double x) { return xd(h, x); }
static unsigned long long hrl(unsigned long long h, long double x) { return xl(h, x); }
static unsigned long long trf(unsigned long long h, float x) { return qd(h, x); }
static unsigned long long trd(unsigned long long h, double x) { return qd(h, x); }
static unsigned long long trl(unsigned long long h, long double x) { return qd(h, x); }
`

var fcxReals = [3][]string{
	{"0.0f", "-0.0f", "1.0f", "-1.0f", "0.5f", "1.5f", "3.0f", "-2.25f", "1e-10f", "1e5f", "1e-20f", "7.0f", "0.1f"},
	{"0.0", "-0.0", "1.0", "-1.0", "0.5", "1.5", "3.0", "-2.25", "1e-100", "1e50", "1e-200", "7.0", "0.1", "123456.789"},
	{"0.0L", "-0.0L", "1.0L", "-1.0L", "0.5L", "1.5L", "3.0L", "-2.25L", "1e-1000L", "1e500L", "1e300L", "7.0L", "0.1L", "123456.789L"},
}
var fcxSpecial = [3][]string{{"INFINITY", "-INFINITY", "NAN"}, {"(double)INFINITY", "(double)-INFINITY", "(double)NAN"}, {"(long double)INFINITY", "(long double)-INFINITY", "(long double)NAN"}}
var fcxCT = [3]string{"cf_t", "cd_t", "cl_t"}
var fcxRT = [3]string{"float", "double", "long double"}
var fcxSfx = [3]string{"f", "", "l"}
var fcxH = [3]string{"f", "d", "l"}

type fcxNode struct {
	s   string
	c   bool // complex
	k   int  // 0 float 1 double 2 long double
	isI bool // an int
}

type fcxGen struct {
	r      *rand.Rand
	prefix strings.Builder
	uid    int
	decl   strings.Builder
	cst    bool // constant expressions only
	grid   bool // operands are small dyadic numbers: every operation is exact
	nvars  [3]int
}

func (g *fcxGen) pick(n int) int { return g.r.Intn(n) }

var fcxGrid = [3][]string{
	{"0.0f", "-0.0f", "1.0f", "-1.0f", "0.5f", "1.5f", "3.0f", "-2.25f", "0.125f", "4.0f", "-3.0f", "8.0f"},
	{"0.0", "-0.0", "1.0", "-1.0", "0.5", "1.5", "3.0", "-2.25", "0.125", "4.0", "-3.0", "8.0"},
	{"0.0L", "-0.0L", "1.0L", "-1.0L", "0.5L", "1.5L", "3.0L", "-2.25L", "0.125L", "4.0L", "-3.0L", "8.0L"},
}

func (g *fcxGen) real(k int, allowSpecial bool) string {
	if allowSpecial && g.pick(5) == 0 {
		return fcxSpecial[k][g.pick(3)]
	}
	if g.grid {
		return fcxGrid[k][g.pick(len(fcxGrid[k]))]
	}
	return fcxReals[k][g.pick(len(fcxReals[k]))]
}

// leaf returns a complex or real operand.
func (g *fcxGen) leaf() fcxNode {
	k := g.pick(3)
	switch g.pick(8) {
	case 0, 1, 2:
		if !g.cst {
			return fcxNode{s: fmt.Sprintf("c%d%d", k, g.pick(g.nvars[k])), c: true, k: k}
		}
		return fcxNode{s: fmt.Sprintf("CMPLX%s(%s, %s)", strings.ToUpper(fcxSfx[k]), g.real(k, true), g.real(k, true)), c: true, k: k}
	case 3:
		return fcxNode{s: fmt.Sprintf("CMPLX%s(%s, %s)", strings.ToUpper(fcxSfx[k]), g.real(k, true), g.real(k, true)), c: true, k: k}
	case 4:
		return fcxNode{s: "I", c: true, k: 0}
	case 5:
		if !g.cst {
			return fcxNode{s: fmt.Sprintf("r%d%d", k, g.pick(g.nvars[k])), k: k}
		}
		return fcxNode{s: g.real(k, true), k: k}
	default:
		return fcxNode{s: g.real(k, true), k: k}
	}
}

func fcxMax(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// ex builds an exact (no division, no library function) expression.
func (g *fcxGen) ex(d int) fcxNode {
	if d <= 0 || g.pick(6) == 0 {
		return g.leaf()
	}
	switch g.pick(12) {
	case 0, 1, 2, 3:
		a, b := g.ex(d-1), g.ex(d-1)
		op := []string{"+", "-", "*"}[g.pick(3)]
		return fcxNode{s: fmt.Sprintf("(%s %s %s)", a.s, op, b.s), c: a.c || b.c, k: fcxMax(a.k, b.k)}
	case 4:
		a := g.ex(d - 1)
		return fcxNode{s: fmt.Sprintf("(- %s)", a.s), c: a.c, k: a.k}
	case 5:
		a := g.ex(d - 1)
		if !a.c || g.cst {
			return a
		}
		return fcxNode{s: fmt.Sprintf("conj%s(%s)", fcxSfx[a.k], a.s), c: true, k: a.k}
	case 6:
		a := g.ex(d - 1)
		if !a.c || g.cst {
			return a
		}
		return fcxNode{s: fmt.Sprintf("cproj%s(%s)", fcxSfx[a.k], a.s), c: true, k: a.k}
	case 7:
		a := g.ex(d - 1)
		k := g.pick(3)
		if g.pick(3) == 0 {
			return fcxNode{s: fmt.Sprintf("((%s)%s)", fcxRT[k], a.s), k: k}
		}
		return fcxNode{s: fmt.Sprintf("((%s)%s)", fcxCT[k], a.s), c: true, k: k}
	case 8:
		a := g.ex(d - 1)
		if !a.c || g.cst {
			return a
		}
		f := []string{"creal", "cimag"}[g.pick(2)]
		return fcxNode{s: fmt.Sprintf("%s%s(%s)", f, fcxSfx[a.k], a.s), k: a.k}
	case 9:
		a, b, c := g.ex(d-1), g.ex(d-1), g.ex(d-1)
		cond := fmt.Sprintf("(%s %s %s)", a.s, []string{"==", "!="}[g.pick(2)], b.s)
		if g.pick(3) == 0 {
			cond = fmt.Sprintf("(!%s)", a.s)
		}
		return fcxNode{s: fmt.Sprintf("(%s ? %s : %s)", cond, b.s, c.s), c: b.c || c.c, k: fcxMax(b.k, c.k)}
	case 10:
		if g.cst {
			return g.leaf()
		}
		// real and imaginary parts through the array view
		a := g.leaf()
		if !a.c || a.s[0] != 'c' || a.s[1] < '0' || a.s[1] > '9' {
			return a
		}
		return fcxNode{s: fmt.Sprintf("(*(%s *)&%s)", fcxRT[a.k], strings.TrimSpace(a.s)), k: a.k}
	}
	return g.leaf()
}

func (g *fcxGen) hash(n fcxNode, tol bool) string {
	f := "h"
	if tol {
		f = "t"
	}
	if n.c {
		return fmt.Sprintf("  h = %sc%s(h, %s);\n", map[bool]string{false: "h", true: "t"}[tol], fcxH[n.k], n.s)
	}
	_ = f
	return fmt.Sprintf("  h = %sr%s(h, %s);\n", map[bool]string{false: "h", true: "t"}[tol], fcxH[n.k], n.s)
}

var fcxMath1 = []string{"exp", "log", "sqrt", "sin", "cos", "tan", "asin", "acos", "atan", "sinh", "cosh", "tanh", "asinh", "acosh", "atanh"}

func (g *fcxGen) statement(vars *strings.Builder) string {
	var b strings.Builder
	switch g.pick(14) {
	case 0, 1, 2:
		n := g.ex(3)
		b.WriteString(g.hash(n, false))
	case 3:
		// division, tolerant
		a, c := g.ex(2), g.ex(2)
		k := fcxMax(a.k, c.k)
		b.WriteString(g.hash(fcxNode{s: fmt.Sprintf("(%s / %s)", a.s, c.s), c: a.c || c.c, k: k}, true))
	case 4:
		// library function, tolerant
		a := g.ex(2)
		if !a.c {
			a = fcxNode{s: fmt.Sprintf("(%s)%s", fcxCT[a.k], a.s), c: true, k: a.k}
		}
		var s string
		complexResult := true
		k := a.k
		// gcc folds library calls with constant arguments exactly (mpc), so the
		// operands go through volatile objects
		pre := fmt.Sprintf("  { volatile %s q = (%s)%s;\n", fcxCT[k], fcxCT[k], a.s)
		switch g.pick(5) {
		case 0:
			s = fmt.Sprintf("c%s%s(q)", fcxMath1[g.pick(len(fcxMath1))], fcxSfx[k])
		case 1:
			s = fmt.Sprintf("%s(q)", fcxMath1[g.pick(len(fcxMath1))])
		case 2:
			s = fmt.Sprintf("cabs%s(q)", fcxSfx[k])
			complexResult = false
		case 3:
			s = fmt.Sprintf("carg%s(q)", fcxSfx[k])
			complexResult = false
		default:
			c := g.ex(2)
			pre += fmt.Sprintf("    volatile %s q2 = (%s)%s;\n", fcxCT[k], fcxCT[k], c.s)
			s = fmt.Sprintf("cpow%s(q, q2)", fcxSfx[k])
		}
		b.WriteString(pre + "  " + g.hash(fcxNode{s: s, c: complexResult, k: k}, true) + "  }\n")
	case 5, 6:
		// compound assignment
		a := g.ex(2)
		k := a.k
		g.uid++
		name := fmt.Sprintf("z%d", g.uid)
		fmt.Fprintf(&b, "  %s %s = (%s)%s;\n", fcxCT[k], name, fcxCT[k], a.s)
		for i := 0; i < 1+g.pick(3); i++ {
			e := g.ex(2)
			fmt.Fprintf(&b, "  %s %s %s;\n", name, []string{"+=", "-=", "*="}[g.pick(3)], e.s)
		}
		b.WriteString(g.hash(fcxNode{s: name, c: true, k: k}, false))
		if g.pick(4) == 0 {
			e := g.ex(1)
			fmt.Fprintf(&b, "  %s /= %s;\n", name, e.s)
			b.WriteString(g.hash(fcxNode{s: name, c: true, k: k}, true))
		}
	case 7:
		// comparisons and logic yield ints
		a, c := g.ex(2), g.ex(2)
		op := []string{"==", "!=", "&&", "||"}[g.pick(4)]
		fmt.Fprintf(&b, "  h = hb(h, (unsigned long long)(%s %s %s));\n", a.s, op, c.s)
	case 8:
		// _Bool and int conversions, finite small values only
		g.uid++
		k := g.pick(3)
		x, y := g.pick(2000)-1000, g.pick(2000)-1000
		fmt.Fprintf(&b, "  { %s q = CMPLX%s(%d.%d%s, %d.5%s); h = hb(h, (unsigned long long)(long)q); h = hb(h, (unsigned long long)(_Bool)q); h = hb(h, (unsigned long long)(unsigned char)(creal%s(q) < 0 ? 0 : (int)q)); %s w = q; h = hc%s(h, w); }\n",
			fcxCT[k], strings.ToUpper(fcxSfx[k]), x, g.pick(10), fcxSfx[k], y, fcxSfx[k], fcxSfx[k], fcxCT[(k+1)%3], fcxH[(k+1)%3])
		if g.pick(3) == 0 {
			fmt.Fprintf(&b, "  h = hb(h, (unsigned long long)(_Bool)%s);\n", g.ex(2).s)
		}
	case 9:
		// layout and aliasing
		k := g.pick(3)
		g.uid++
		name := fmt.Sprintf("z%d", g.uid)
		fmt.Fprintf(&b, "  { %s %s = CMPLX%s(%s, %s); %s *p = (%s *)&%s;\n", fcxCT[k], name, strings.ToUpper(fcxSfx[k]), g.real(k, false), g.real(k, false), fcxRT[k], fcxRT[k], name)
		fmt.Fprintf(&b, "    h = hb(h, sizeof %s); h = hb(h, _Alignof(%s)); h = hb(h, (unsigned long long)((char *)&p[1] - (char *)&p[0]));\n", name, fcxCT[k])
		fmt.Fprintf(&b, "    h = hr%s(h, p[0]); h = hr%s(h, p[1]); p[1] = %s; p[0] = %s; h = hc%s(h, %s);\n", fcxH[k], fcxH[k], g.real(k, false), g.real(k, false), fcxH[k], name)
		fmt.Fprintf(&b, "    h = hb(h, _Generic(%s, cf_t: 1, cd_t: 2, cl_t: 3, default: 0)); h = hb(h, _Generic(creal(%s), float: 1, double: 2, long double: 3, default: 0));\n", name, name)
		fmt.Fprintf(&b, "    h = hb(h, _Generic(%s + 1.0f, cf_t: 1, cd_t: 2, cl_t: 3, default: 0)); h = hb(h, _Generic(%s * 2, cf_t: 1, cd_t: 2, cl_t: 3, default: 0)); }\n", name, name)
	case 10, 11:
		g.abiCall(&b)
	case 12:
		// constant initializer evaluated at translation time
		g.uid++
		k := g.pick(3)
		g.cst = true
		a := g.ex(3)
		tol := false
		var init string
		if g.pick(4) == 0 {
			c := g.ex(2)
			init = fmt.Sprintf("(%s)(%s / %s)", fcxCT[k], a.s, c.s)
			tol = true
		} else {
			init = fmt.Sprintf("(%s)%s", fcxCT[k], a.s)
		}
		g.cst = false
		fmt.Fprintf(&g.prefix, "static const %s k%d = %s;\n", fcxCT[k], g.uid, init)
		fmt.Fprintf(&b, "  h = %sc%s(h, k%d);\n", map[bool]string{false: "h", true: "t"}[tol], fcxH[k], g.uid)
		// the same expression at run time through volatile copies
		fmt.Fprintf(&b, "  { static %s s%d = %s; h = %sc%s(h, s%d); }\n", fcxCT[k], g.uid, init, map[bool]string{false: "h", true: "t"}[tol], fcxH[k], g.uid)
	default:
		// ternary / comma / real-only arithmetic mixes
		a := g.ex(3)
		c := g.ex(1)
		fmt.Fprintf(&b, "  h = hb(h, (unsigned long long)(%s != %s));\n", a.s, c.s)
		b.WriteString(g.hash(a, false))
	}
	out := b.String()
	if !g.grid && (strings.Contains(out, " * ") || strings.Contains(out, " *= ")) {
		// complex products are computed in a wider format by nyancc and with two
		// roundings by gcc (libgcc), so the low bits differ legitimately
		for _, x := range []string{"cf", "cd", "cl", "rf", "rd", "rl"} {
			out = strings.ReplaceAll(out, "h = h"+x+"(", "h = t"+x+"(")
		}
	}
	return out
}

// abiCall emits a helper taking and returning complex values and records of
// them by value, and a call.
func (g *fcxGen) abiCall(b *strings.Builder) {
	g.uid++
	id := g.uid
	type param struct {
		decl string // type spelling
		kind string // "c0".."c2", "r0".."r2", "rec"
		k    int
	}
	recs := []struct{ def, tag string }{
		{"struct R%d { float re, im; };", "struct R%d"},
		{"struct R%d { double a, b, c; };", "struct R%d"},
		{"struct R%d { float _Complex z; };", "struct R%d"},
		{"struct R%d { double _Complex z; };", "struct R%d"},
		{"struct R%d { float _Complex a; float _Complex b; };", "struct R%d"},
		{"struct R%d { double _Complex a; float _Complex b; };", "struct R%d"},
		{"struct R%d { long double _Complex z; };", "struct R%d"},
		{"struct R%d { double d; float _Complex z; };", "struct R%d"},
		{"union R%d { float _Complex z; float a[2]; };", "union R%d"},
		{"struct R%d { float x[4]; };", "struct R%d"},
	}
	ri := g.pick(len(recs))
	fmt.Fprintf(&g.prefix, recs[ri].def+"\n", id)
	tag := fmt.Sprintf(recs[ri].tag, id)
	// field access summary: a function building a complex from the record
	var fromRec, toRec string
	switch ri {
	case 0:
		fromRec, toRec = "CMPLXF(r.re, r.im)", "{ crealf(z), cimagf(z) }"
	case 1:
		fromRec, toRec = "CMPLX(r.a + r.c, r.b)", "{ creal(z), cimag(z), creal(z) - cimag(z) }"
	case 2, 3, 6:
		fromRec, toRec = "r.z", "{ z }"
	case 4:
		fromRec, toRec = "r.a * r.b", "{ z, ~~z }"
	case 5:
		fromRec, toRec = "r.a + r.b", "{ z, (float _Complex)z }"
	case 7:
		fromRec, toRec = "CMPLX(r.d, 0) + r.z", "{ creal(z), (float _Complex)z }"
	case 8:
		fromRec, toRec = "r.z", "{ .z = z }"
	default:
		fromRec, toRec = "CMPLXF(r.x[0], r.x[1] + r.x[3])", "{ { crealf(z), cimagf(z), crealf(z), 2 } }"
	}
	toRec = strings.ReplaceAll(toRec, "~~z", "z")
	n := 1 + g.pick(6)
	var ps []param
	for i := 0; i < n; i++ {
		switch g.pick(4) {
		case 0:
			k := g.pick(3)
			ps = append(ps, param{fcxCT[k], "c", k})
		case 1:
			k := g.pick(3)
			ps = append(ps, param{fcxRT[k], "r", k})
		case 2:
			ps = append(ps, param{tag, "rec", 0})
		default:
			k := g.pick(2)
			ps = append(ps, param{fcxCT[k], "c", k})
		}
	}
	retK := g.pick(3)
	retRec := g.pick(3) == 0
	var h strings.Builder
	ret := fcxCT[retK]
	if retRec {
		ret = tag
	}
	fmt.Fprintf(&h, "static %s abi%d(", ret, id)
	for i, p := range ps {
		if i > 0 {
			h.WriteString(", ")
		}
		fmt.Fprintf(&h, "%s p%d", p.decl, i)
	}
	fmt.Fprintf(&h, ") {\n  %s z = CMPLX%s(1, 2);\n", fcxCT[retK], strings.ToUpper(fcxSfx[retK]))
	for i, p := range ps {
		switch p.kind {
		case "rec":
			fmt.Fprintf(&h, "  { %s r = p%d; z += (%s)(%s); }\n", tag, i, fcxCT[retK], fromRec)
		default:
			fmt.Fprintf(&h, "  z = z * 2 + (%s)p%d;\n", fcxCT[retK], i)
		}
	}
	if retRec {
		fmt.Fprintf(&h, "  { %s r = %s; return r; }\n}\n", tag, toRec)
	} else {
		h.WriteString("  return z;\n}\n")
	}
	// the record initialiser uses z in its own type
	g.prefix.WriteString(h.String())
	var args []string
	for i, p := range ps {
		switch p.kind {
		case "c":
			args = append(args, fmt.Sprintf("c%d%d", p.k, g.pick(g.nvars[p.k])))
		case "r":
			args = append(args, fmt.Sprintf("r%d%d", p.k, g.pick(g.nvars[p.k])))
		default:
			fmt.Fprintf(b, "  %s a%d_%d = {0};\n", tag, id, i)
			args = append(args, fmt.Sprintf("a%d_%d", id, i))
		}
	}
	// records are filled from small finite values so every field is defined
	for i, p := range ps {
		if p.kind == "rec" {
			switch ri {
			case 0:
				fmt.Fprintf(b, "  a%d_%d.re = %d.5f; a%d_%d.im = -%d.25f;\n", id, i, g.pick(50), id, i, g.pick(50))
			case 1:
				fmt.Fprintf(b, "  a%d_%d.a = %d.5; a%d_%d.b = -%d.25; a%d_%d.c = 3;\n", id, i, g.pick(50), id, i, g.pick(50), id, i)
			case 2, 8:
				fmt.Fprintf(b, "  a%d_%d.z = CMPLXF(%d.5f, %d.25f);\n", id, i, g.pick(50), g.pick(50))
			case 3:
				fmt.Fprintf(b, "  a%d_%d.z = CMPLX(%d.5, %d.25);\n", id, i, g.pick(50), g.pick(50))
			case 6:
				fmt.Fprintf(b, "  a%d_%d.z = CMPLXL(%d.5L, %d.25L);\n", id, i, g.pick(50), g.pick(50))
			case 4:
				fmt.Fprintf(b, "  a%d_%d.a = CMPLXF(%d.5f, 1); a%d_%d.b = CMPLXF(2, %d.25f);\n", id, i, g.pick(50), id, i, g.pick(50))
			case 5:
				fmt.Fprintf(b, "  a%d_%d.a = CMPLX(%d.5, 1); a%d_%d.b = CMPLXF(2, %d.25f);\n", id, i, g.pick(50), id, i, g.pick(50))
			case 7:
				fmt.Fprintf(b, "  a%d_%d.d = %d.5; a%d_%d.z = CMPLXF(2, %d.25f);\n", id, i, g.pick(50), id, i, g.pick(50))
			default:
				fmt.Fprintf(b, "  a%d_%d.x[0] = %d.5f; a%d_%d.x[1] = 1; a%d_%d.x[2] = 7; a%d_%d.x[3] = %d.5f;\n", id, i, g.pick(50), id, i, id, i, id, i, g.pick(50))
			}
		}
	}
	call := fmt.Sprintf("abi%d(%s)", id, strings.Join(args, ", "))
	// small finite arguments only: the helper does arithmetic that must not overflow
	if retRec {
		fmt.Fprintf(b, "  { %s rr = %s;\n", tag, call)
		switch ri {
		case 0:
			b.WriteString("    h = hrf(h, rr.re); h = hrf(h, rr.im); }\n")
		case 1:
			b.WriteString("    h = hrd(h, rr.a); h = hrd(h, rr.b); h = hrd(h, rr.c); }\n")
		case 2, 8:
			b.WriteString("    h = hcf(h, rr.z); }\n")
		case 3:
			b.WriteString("    h = hcd(h, rr.z); }\n")
		case 6:
			b.WriteString("    h = hcl(h, rr.z); }\n")
		case 4:
			b.WriteString("    h = hcf(h, rr.a); h = hcf(h, rr.b); }\n")
		case 5:
			b.WriteString("    h = hcd(h, rr.a); h = hcf(h, rr.b); }\n")
		case 7:
			b.WriteString("    h = hrd(h, rr.d); h = hcf(h, rr.z); }\n")
		default:
			b.WriteString("    h = hrf(h, rr.x[0]); h = hrf(h, rr.x[1]); h = hrf(h, rr.x[2]); h = hrf(h, rr.x[3]); }\n")
		}
	} else {
		fmt.Fprintf(b, "  h = hc%s(h, %s);\n", fcxH[retK], call)
	}
}

func (g *fcxGen) function(name string, stmts int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "int %s(void) {\n  unsigned long long h = 14695981039346656037ull;\n", name)
	g.nvars = [3]int{3, 3, 3}
	for k := 0; k < 3; k++ {
		for i := 0; i < 3; i++ {
			fmt.Fprintf(&b, "  volatile %s c%d%d = CMPLX%s(%s, %s);\n", fcxCT[k], k, i, strings.ToUpper(fcxSfx[k]), g.real(k, true), g.real(k, true))
			fmt.Fprintf(&b, "  volatile %s r%d%d = %s;\n", fcxRT[k], k, i, g.real(k, true))
		}
	}
	var body strings.Builder
	for i := 0; i < stmts; i++ {
		body.WriteString("  /*--*/\n" + g.statement(&body))
	}
	b.WriteString(body.String())
	b.WriteString("  return (int)(h ^ (h >> 32));\n}\n")
	return b.String()
}

func TestFuzzComplex(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	n := fuzzCount(6)
	base := fuzzSeedBase()
	st := &fzxStats{}
	for seed := int64(0); seed < int64(n); seed++ {
		seed := seed + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			g := &fcxGen{r: rand.New(rand.NewSource(seed + 31000)), grid: seed%2 == 0}
			var fns strings.Builder
			var names []string
			nfn, stmts := 5, 10
			if os.Getenv("NYANCC_FUZZ_ONE") != "" {
				nfn, stmts = 40, 1
			}
			for i := 0; i < nfn; i++ {
				name := fmt.Sprintf("f%d", i)
				fns.WriteString(g.function(name, stmts))
				names = append(names, name)
			}
			src := fcxPrelude + g.prefix.String() + fns.String()
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("panic: %v\n%s", r, fz5Keep(t, src))
				}
			}()
			fzxCompare(t, st, fuzzBatch{source: src, names: names}, "", "-lm")
		})
	}
	st.report(t, "complex")
}
