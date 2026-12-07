package nyancc

// Floating-point fuzzer: float, double and long double expression trees
// evaluated under all four dynamic rounding modes with the exception flags
// compared to gcc (-frounding-math). Leaves are literals (so constant folding
// must honour the dynamic mode) and volatile objects. A second family
// compares an initializer evaluated at translation time (round to nearest)
// with the same expression evaluated at run time.

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

type ffGen struct {
	r            *rand.Rand
	nyanccPragma bool // render some statements with #pragma STDC FENV_ROUND
	forceVol     bool
	alt          bool // literal leaves are read through volatile objects
	consts       []string
	intcnv       bool // current statement converts to integer
	mathfn       bool
}

var ffDoubles = []string{"0.1", "0.2", "0.3", "1.0", "3.0", "0.5", "7.0", "-2.5", "1e-310", "1e308", "1.7976931348623157e308", "5e-324", "2.2250738585072014e-308", "4503599627370497.0", "9007199254740993.0", "0.3333333333333333", "1e16", "-0.0", "0.0", "123456.789", "1e-5", "65504.0", "3.14159265358979"}
var ffFloats = []string{"0.1f", "0.3f", "1.0f", "3.0f", "16777217.0f", "3.4028235e38f", "1e-45f", "1.17549435e-38f", "-7.5f", "0.0f", "-0.0f", "1e10f", "33554433.0f", "2.5f"}
var ffLongs = []string{"0.1L", "0.3L", "1.0L", "3.0L", "1e4000L", "1e-4940L", "1e-4000L", "-2.5L", "123456.789L", "0.0L", "-0.0L", "1.0000000000000000000000000000001L", "9007199254740993.0L", "1e300L"}

func (g *ffGen) leaf(kind int, vol bool) string {
	var pool []string
	var pfx string
	switch kind {
	case 0:
		pool, pfx = ffFloats, "vf"
	case 1:
		pool, pfx = ffDoubles, "vd"
	default:
		pool, pfx = ffLongs, "vl"
	}
	if g.r.Intn(12) == 0 {
		// gcc folds literal NaN comparisons without raising invalid (F.3), so
		// non-finite leaves are volatile.
		if !vol {
			return []string{"INFINITY", "(- INFINITY)", "NAN", "(float)0.0"}[g.r.Intn(4)]
		}
		return []string{"vinf", "(- vinf)", "vnan", "vzf"}[g.r.Intn(4)]
	}
	i := g.r.Intn(len(pool))
	if vol && g.r.Intn(2) == 0 {
		return fmt.Sprintf("%s%d", pfx, i)
	}
	if (g.alt || g.forceVol) && vol {
		g.consts = append(g.consts, fmt.Sprintf("static volatile %s kc%d = %s;\n", []string{"float", "double", "long double"}[kind], len(g.consts), pool[i]))
		return fmt.Sprintf("kc%d", len(g.consts)-1)
	}
	return pool[i]
}

// expr returns an expression of a floating type (kind 0 float, 1 double, 2 long double
// at the leaves; operators mix by the usual arithmetic conversions).
func (g *ffGen) expr(d int, vol bool, noDiv bool) string {
	if d <= 0 || g.r.Intn(8) == 0 {
		if g.r.Intn(10) == 0 && !noDiv {
			return fmt.Sprintf("(%s)vi%d", []string{"float", "double", "long double"}[g.r.Intn(3)], g.r.Intn(4))
		}
		return g.leaf(g.r.Intn(3), vol)
	}
	e := func() string { return g.expr(d-1, vol, noDiv) }
	ty := func() string { return []string{"float", "double", "long double"}[g.r.Intn(3)] }
	switch g.r.Intn(16) {
	case 0, 1, 2:
		return fmt.Sprintf("(%s + %s)", e(), e())
	case 3:
		return fmt.Sprintf("(%s - %s)", e(), e())
	case 4, 5:
		return fmt.Sprintf("(%s * %s)", e(), e())
	case 6:
		if noDiv {
			return fmt.Sprintf("(%s / 3.0)", e())
		}
		return fmt.Sprintf("(%s / %s)", e(), e())
	case 7:
		return fmt.Sprintf("(- %s)", e())
	case 8, 9:
		return fmt.Sprintf("((%s)%s)", ty(), e())
	case 10:
		if noDiv {
			return e()
		}
		g.mathfn = true
		switch g.r.Intn(9) {
		case 0:
			return fmt.Sprintf("sqrt(%s)", e())
		case 1:
			return fmt.Sprintf("fma(%s, %s, %s)", e(), e(), e())
		case 2:
			return fmt.Sprintf("rint(%s)", e())
		case 3:
			return fmt.Sprintf("nearbyint(%s)", e())
		case 4:
			return fmt.Sprintf("trunc(%s)", e())
		case 5:
			return fmt.Sprintf("fabs(%s)", e())
		case 6:
			return fmt.Sprintf("fmin(%s, %s)", e(), e())
		case 7:
			return fmt.Sprintf("ceil(%s)", e())
		default:
			return fmt.Sprintf("ldexp(%s, %d)", e(), g.r.Intn(40)-20)
		}
	case 11:
		if noDiv {
			return e()
		}
		g.intcnv = true
		return fmt.Sprintf("(%s)(long)fmax(-1e15, fmin(1e15, (double)%s))", ty(), e())
	case 12:
		return fmt.Sprintf("(%s ? %s : %s)", g.cond(d-1, vol, noDiv), e(), e())
	case 13:
		if noDiv {
			return e()
		}
		g.mathfn = true
		return fmt.Sprintf("%s(%s)", []string{"sqrtf", "sqrtl", "rintl", "fabsl", "fabsf", "truncf"}[g.r.Intn(6)], g.fnargs(d-1, vol))
	default:
		return fmt.Sprintf("(%s)", e())
	}
}

func (g *ffGen) fnargs(d int, vol bool) string { return g.expr(d, vol, false) }

func (g *ffGen) cond(d int, vol bool, noDiv bool) string {
	return fmt.Sprintf("%s %s %s", g.expr(d, vol, noDiv), []string{"<", ">", "<=", ">=", "==", "!="}[g.r.Intn(6)], g.expr(d, vol, noDiv))
}

const ffPrelude = `#include <fenv.h>
#include <float.h>
#include <math.h>
#include <string.h>
#pragma STDC FENV_ACCESS ON
static unsigned long hd(unsigned long h, double x) { if (x != x) return h * 31ul + 7; unsigned long b; memcpy(&b, &x, 8); return h * 1000003ul + b; }
static unsigned long hf(unsigned long h, float x) { if (x != x) return h * 31ul + 7; unsigned b; memcpy(&b, &x, 4); return h * 1000003ul + b; }
static unsigned long hl(unsigned long h, long double x) {
  if (x != x) return h * 31ul + 7;
  unsigned long b[2] = {0, 0};
#if LDBL_MANT_DIG == 64
  memcpy(b, &x, 10);
#else
  memcpy(b, &x, 16);
#endif
  return (h * 1000003ul + b[0]) * 1000003ul + b[1];
}
`

func ffVolatiles() string {
	var b strings.Builder
	for i, v := range ffFloats {
		fmt.Fprintf(&b, "static volatile float vf%d = %s;\n", i, v)
	}
	for i, v := range ffDoubles {
		fmt.Fprintf(&b, "static volatile double vd%d = %s;\n", i, v)
	}
	for i, v := range ffLongs {
		fmt.Fprintf(&b, "static volatile long double vl%d = %s;\n", i, v)
	}
	b.WriteString("static volatile double vinf = INFINITY, vnan = NAN;\nstatic volatile float vzf = 0.0f;\n")
	b.WriteString("static volatile int vi0 = 7, vi1 = -3, vi2 = 100000, vi3 = 0;\n")
	return b.String()
}

var ffModes = []string{"FE_TONEAREST", "FE_UPWARD", "FE_DOWNWARD", "FE_TOWARDZERO"}

func (g *ffGen) stmt() string {
	ty := g.r.Intn(3)
	cty := []string{"float", "double", "long double"}[ty]
	hf := []string{"hf", "hd", "hl"}[ty]
	g.intcnv = false
	g.mathfn = false
	mode := ffModes[g.r.Intn(4)]
	usePragma := g.r.Intn(3) == 0
	// Literals in a FENV_ROUND scope convert with that rounding direction, which gcc
	// ignores, so such statements read every leaf from a volatile object.
	g.forceVol = usePragma
	e := g.expr(2+g.r.Intn(3), true, false)
	g.forceVol = false
	mask := "FE_ALL_EXCEPT"
	if g.intcnv {
		mask = "(FE_ALL_EXCEPT & ~FE_INEXACT)"
	}
	if usePragma && g.nyanccPragma {
		// FENV_ROUND scope; the gcc source sets the mode dynamically instead.
		return fmt.Sprintf("  { feclearexcept(FE_ALL_EXCEPT); %s x; int fl; { _Pragma(\"STDC FENV_ROUND %s\") x = %s; } fl = fetestexcept(%s); h = %s(h, x) * 31ul + (unsigned long)fl; }\n", cty, mode, e, mask, hf)
	}
	return fmt.Sprintf("  { fesetround(%s); feclearexcept(FE_ALL_EXCEPT); %s x = %s; int fl = fetestexcept(%s); fesetround(FE_TONEAREST); h = %s(h, x) * 31ul + (unsigned long)fl; }\n", mode, cty, e, mask, hf)
}

// ffConst: translation-time versus run-time evaluation in round-to-nearest.
func (g *ffGen) constStmt(k int) string {
	ty := g.r.Intn(3)
	cty := []string{"float", "double", "long double"}[ty]
	hf := []string{"hf", "hd", "hl"}[ty]
	// the same random tree printed twice: once over literals, once over volatile copies.
	save := *g.r
	lit := g.expr(3, false, true)
	*g.r = save
	// volatile variant: reuse the tree but with volatile leaves
	vol := g.expr(3, true, true)
	_ = vol
	return fmt.Sprintf("  { static %s k%d = %s; %s w = %s; h = h * 31ul + (%s(0, k%d) == %s(0, w)); }\n", cty, k, lit, cty, g.volVariant(lit), hf, k, hf)
}

// volVariant rewrites literal leaves of an expression to volatile loads.
func (g *ffGen) volVariant(lit string) string {
	out := lit
	for i, v := range ffLongs {
		out = replaceToken(out, v, fmt.Sprintf("vl%d", i))
	}
	for i, v := range ffDoubles {
		out = replaceToken(out, v, fmt.Sprintf("vd%d", i))
	}
	for i, v := range ffFloats {
		out = replaceToken(out, v, fmt.Sprintf("vf%d", i))
	}
	return out
}

func replaceToken(s, tok, rep string) string {
	var b strings.Builder
	for {
		i := strings.Index(s, tok)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		ok := (i == 0 || !strings.ContainsRune("0123456789.eExXpPabcdefABCDEFLlfFuU_-+", rune(s[i-1])) || s[i-1] == '-' && false)
		j := i + len(tok)
		ok = ok && (j >= len(s) || !strings.ContainsRune("0123456789.eExXpPabcdefABCDEFLlfFuU_", rune(s[j])))
		if ok {
			b.WriteString(s[:i] + rep)
		} else {
			b.WriteString(s[:j])
		}
		s = s[j:]
	}
}

func ffProgram(seed int64, alt, pragma bool) fuzzBatch {
	g := &ffGen{r: rand.New(rand.NewSource(seed)), alt: alt, nyanccPragma: pragma}
	var b strings.Builder
	names := fzxNames(32)
	var fb strings.Builder
	for i, n := range names {
		fmt.Fprintf(&fb, "int %s(void) {\n  unsigned long h = %d;\n", n, i)
		if i < 24 {
			fb.WriteString(g.stmt())
		} else {
			fb.WriteString(g.constStmt(i))
		}
		fb.WriteString("  return (int)(h ^ (h >> 32));\n}\n")
	}
	b.WriteString(ffPrelude)
	b.WriteString(ffVolatiles())
	b.WriteString(strings.Join(g.consts, ""))
	b.WriteString(fb.String())
	return fuzzBatch{source: b.String(), names: names}
}

func TestFuzzFloat(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	n := fuzzCount(12)
	base := fuzzSeedBase()
	var st fzxStats
	for i := int64(0); i < int64(n); i++ {
		seed := i + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			fzxNyanccOverride = ffProgram(seed, false, true).source
			defer func() { fzxNyanccOverride = "" }()
			fzxCompare(t, &st, ffProgram(seed, false, false), ffProgram(seed, true, false).source, "-lm", "-frounding-math", "-fsignaling-nans",
				// gcc expands fmin/fmax inline with the sign of zero honoured
				// (fmin(-0.0, +0.0) is -0.0) while glibc's own fmin returns its
				// second argument; C leaves the choice open and nyancc calls the
				// host libm, so the oracle must call it too.
				"-fno-builtin-fmin", "-fno-builtin-fminf", "-fno-builtin-fminl", "-fno-builtin-fmax", "-fno-builtin-fmaxf", "-fno-builtin-fmaxl")
		})
	}
	st.report(t, "float")
}
