package nyancc

// Call fuzzer: structs of random shape (integers, floats, long double, arrays,
// nested records, unions, bit-fields, over-alignment) passed and returned by
// value, many-argument functions, variadic functions reading every kind of
// type with va_arg, function pointers and callbacks.
//
// Two oracles. TestFuzzCallsProgram compiles one program with gcc and with nyancc
// through both entry ABIs. TestFuzzCallsABI emits a nyancc ELF object, links it
// with a gcc-compiled main, and requires gcc->gcc, gcc->nyancc, nyancc->gcc and
// nyancc->nyancc (also through function pointers) to agree, which checks nyancc's calling
// convention against the platform compiler's.

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// fcScalar kinds
const (
	fcInt = iota
	fcFloat
	fcDouble
	fcLD
	fcBool
)

type fcScalar struct {
	c      string
	kind   int
	bits   int
	signed bool
}

var fcScalars = []fcScalar{
	{"char", fcInt, 8, true}, {"signed char", fcInt, 8, true}, {"unsigned char", fcInt, 8, false},
	{"short", fcInt, 16, true}, {"unsigned short", fcInt, 16, false},
	{"int", fcInt, 32, true}, {"unsigned", fcInt, 32, false},
	{"long", fcInt, 64, true}, {"unsigned long", fcInt, 64, false}, {"long long", fcInt, 64, true},
	{"float", fcFloat, 32, true}, {"double", fcDouble, 64, true}, {"long double", fcLD, 128, true},
	{"bool", fcBool, 1, false},
}

type fcT interface{}

type fcArr struct {
	elem fcT
	n    int
}

type fcMem struct {
	name string
	t    fcT
	bits int // bit-field width, 0 for none
}

type fcRec struct {
	name   string
	union  bool
	mem    []fcMem
	align  int // 0 none
	packed bool
}

type fcGen struct {
	r     *rand.Rand
	recs  []*fcRec
	ldOK  bool // allow long double
	noVA  bool
	uid   int
	bits  bool
	align bool
}

func (g *fcGen) scalar() fcScalar {
	for {
		s := fcScalars[g.r.Intn(len(fcScalars))]
		if s.kind == fcLD && (!g.ldOK || g.r.Intn(3) != 0) {
			continue
		}
		return s
	}
}

func (g *fcGen) newRec(depth int) *fcRec {
	g.uid++
	r := &fcRec{name: fmt.Sprintf("S%d", g.uid), union: g.r.Intn(6) == 0}
	if g.align && g.r.Intn(8) == 0 {
		r.align = []int{8, 16, 32}[g.r.Intn(3)]
	}
	n := 1 + g.r.Intn(5)
	if g.r.Intn(8) == 0 {
		n = 6 + g.r.Intn(8)
	}
	// HFA-like shapes
	hfa := g.r.Intn(5) == 0 && !r.union
	var hs fcScalar
	if hfa {
		hs = fcScalars[10+g.r.Intn(2)]
		n = 1 + g.r.Intn(5)
	}
	for i := 0; i < n; i++ {
		m := fcMem{name: fmt.Sprintf("m%d", i)}
		switch {
		case hfa:
			m.t = hs
			if g.r.Intn(4) == 0 {
				m.t = fcArr{hs, 1 + g.r.Intn(3)}
			}
		case g.bits && !r.union && g.r.Intn(4) == 0:
			// a run of bit-fields
			bt := []fcScalar{{"unsigned", fcInt, 32, false}, {"int", fcInt, 32, true}, {"unsigned char", fcInt, 8, false}, {"unsigned long long", fcInt, 64, false}, {"long", fcInt, 64, true}}[g.r.Intn(5)]
			m.t = bt
			m.bits = 2 + g.r.Intn(bt.bits-2)
			if g.r.Intn(6) == 0 {
				m.t = fcScalar{"bool", fcBool, 1, false}
				m.bits = 1
			}
		case depth > 0 && g.r.Intn(5) == 0:
			var inner *fcRec
			if len(g.recs) > 0 && g.r.Intn(2) == 0 {
				inner = g.recs[g.r.Intn(len(g.recs))]
			} else {
				inner = g.newRec(depth - 1)
			}
			m.t = inner
			if g.r.Intn(5) == 0 {
				m.t = fcArr{inner, 1 + g.r.Intn(2)}
			}
		case g.r.Intn(4) == 0:
			m.t = fcArr{g.scalar(), 1 + g.r.Intn(6)}
		default:
			m.t = g.scalar()
		}
		r.mem = append(r.mem, m)
	}
	g.recs = append(g.recs, r)
	return r
}

// fcNatAlign is the alignment of a scalar or an array of scalars on the
// targets under test (long double is 16).
func fcNatAlign(t fcT) int {
	switch v := t.(type) {
	case fcScalar:
		return max(1, v.bits/8)
	case fcArr:
		return fcNatAlign(v.elem)
	}
	return 1
}

func fcTag(r *fcRec) string {
	if r.union {
		return "union " + r.name
	}
	return "struct " + r.name
}

func fcDecl(t fcT, name string) string {
	switch v := t.(type) {
	case fcScalar:
		return v.c + " " + name
	case fcArr:
		return fcDecl(v.elem, name) + fmt.Sprintf("[%d]", v.n)
	case *fcRec:
		return fcTag(v) + " " + name
	}
	panic("type")
}

func fcTypeName(t fcT) string { return fcDecl(t, "") }

func (r *fcRec) def() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s {", map[bool]string{false: "struct", true: "union"}[r.union], r.name)
	for i, m := range r.mem {
		// alignas must not weaken the member's own alignment (C23 6.7.5p4).
		if i == 0 && r.align != 0 && m.bits == 0 && !fcHasRec(m.t) && r.align >= fcNatAlign(m.t) {
			fmt.Fprintf(&b, " alignas(%d)", r.align)
		}
		b.WriteString(" " + fcDecl(m.t, m.name))
		if m.bits > 0 {
			fmt.Fprintf(&b, " : %d", m.bits)
		}
		b.WriteString(";")
	}
	b.WriteString(" };\n")
	return b.String()
}

// walk emits scalar leaves of t at path; a union exposes its first member.
func fcWalk(t fcT, path string, bits int, f func(s fcScalar, path string, bits int)) {
	switch v := t.(type) {
	case fcScalar:
		f(v, path, bits)
	case fcArr:
		for i := 0; i < v.n; i++ {
			fcWalk(v.elem, fmt.Sprintf("%s[%d]", path, i), 0, f)
		}
	case *fcRec:
		for i, m := range v.mem {
			if v.union && i > 0 {
				break
			}
			fcWalk(m.t, path+"."+m.name, m.bits, f)
		}
	}
}

func fcMkStmts(t fcT, path, seed string) string {
	var b strings.Builder
	j := 0
	fcWalk(t, path, 0, func(s fcScalar, p string, bits int) {
		j++
		x := fmt.Sprintf("(%s + %dul)", seed, j)
		var rhs string
		switch s.kind {
		case fcFloat, fcDouble, fcLD:
			suf := map[int]string{fcFloat: "f", fcDouble: "", fcLD: "L"}[s.kind]
			rhs = fmt.Sprintf("(%s)((%s %% 997ul)) / 8.0%s", s.c, x, suf)
		case fcBool:
			rhs = fmt.Sprintf("(%s & 1ul)", x)
		default:
			w := s.bits
			if bits > 0 {
				w = bits
			}
			if s.signed {
				rhs = fmt.Sprintf("(%s)(-(long)(%s & ((1ul << %d) - 1ul)))", s.c, x, w-1)
			} else if bits > 0 {
				rhs = fmt.Sprintf("(%s)(%s & ((1ul << %d) - 1ul))", s.c, x, bits)
			} else {
				rhs = fmt.Sprintf("(%s)%s", s.c, x)
			}
		}
		fmt.Fprintf(&b, "  %s = %s;\n", p, rhs)
	})
	return b.String()
}

func fcFoldStmts(t fcT, path string) string {
	var b strings.Builder
	fcWalk(t, path, 0, func(s fcScalar, p string, bits int) {
		switch s.kind {
		case fcFloat, fcDouble, fcLD:
			fmt.Fprintf(&b, "  h = h * 31ul + (unsigned long)(long)(%s * 8);\n", p)
		default:
			fmt.Fprintf(&b, "  h = h * 31ul + (unsigned long)(%s);\n", p)
		}
	})
	return b.String()
}

// helper functions per record: mk_S(p, seed) and fold_S(h, p).
func (g *fcGen) recHelpers() string {
	var b strings.Builder
	for _, r := range g.recs {
		b.WriteString(r.def())
	}
	for _, r := range g.recs {
		fmt.Fprintf(&b, "static void mk_%s(%s *p, unsigned long s) {\n%s}\n", r.name, fcTag(r), fcMkStmts(r, "(*p)", "s"))
		fmt.Fprintf(&b, "static unsigned long fold_%s(unsigned long h, const %s *p) {\n%s  return h;\n}\n", r.name, fcTag(r), fcFoldStmts(r, "(*p)"))
	}
	return b.String()
}

// parameter model
type fcParam struct {
	t   fcT
	ptr bool // pointer to record
}

func (p fcParam) typ() string {
	if p.ptr {
		return fcTypeName(p.t) + " *"
	}
	return fcTypeName(p.t)
}

type fcFunc struct {
	k        int
	params   []fcParam
	ret      fcT // nil: scalar unsigned long
	retVoid  bool
	variadic bool
	vtypes   []fcParam // variadic part (not ptr; pointers use void* to int)
	pad      int
}

func (g *fcGen) randParam() fcParam {
	switch g.r.Intn(10) {
	case 0:
		return fcParam{t: g.recs[g.r.Intn(len(g.recs))], ptr: true}
	case 1, 2, 3, 4:
		return fcParam{t: g.recs[g.r.Intn(len(g.recs))]}
	default:
		return fcParam{t: g.scalar()}
	}
}

func (g *fcGen) randFunc(k int) *fcFunc {
	f := &fcFunc{k: k}
	n := 1 + g.r.Intn(6)
	if g.r.Intn(8) == 0 {
		n = 8 + g.r.Intn(17)
	}
	for i := 0; i < n; i++ {
		f.params = append(f.params, g.randParam())
	}
	switch g.r.Intn(5) {
	case 0:
	case 1:
		f.ret = g.scalar()
	default:
		f.ret = g.recs[g.r.Intn(len(g.recs))]
	}
	return f
}

func fcParamList(f *fcFunc, names bool) string {
	var a []string
	for i, p := range f.params {
		if names {
			if p.ptr {
				a = append(a, fmt.Sprintf("%sp%d", p.typ(), i))
			} else {
				a = append(a, fcDecl(p.t, fmt.Sprintf("p%d", i)))
			}
		} else {
			a = append(a, p.typ())
		}
	}
	if len(a) == 0 {
		return "void"
	}
	return strings.Join(a, ", ")
}

func fcRetType(f *fcFunc) string {
	if f.ret == nil {
		return "unsigned long"
	}
	return fcTypeName(f.ret)
}

// foldValue emits statements folding a named value of type t (scalar or record).
func fcFoldVar(t fcT, v string) string { return fcFoldStmts(t, v) }

func (g *fcGen) fnBody(f *fcFunc, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s(%s) {\n  unsigned long h = %dul;\n", fcRetType(f), name, fcParamList(f, true), g.r.Intn(1000))
	for i, p := range f.params {
		if p.ptr {
			b.WriteString(fcFoldStmts(p.t, fmt.Sprintf("(*p%d)", i)))
			b.WriteString(fcMkStmts(p.t, fmt.Sprintf("(*p%d)", i), "h"))
			continue
		}
		b.WriteString(fcFoldStmts(p.t, fmt.Sprintf("p%d", i)))
	}
	// modify by-value copies, fold again
	for i, p := range f.params {
		if !p.ptr && g.r.Intn(2) == 0 {
			if _, ok := p.t.(*fcRec); ok {
				b.WriteString(fcMkStmts(p.t, fmt.Sprintf("p%d", i), "h"))
				b.WriteString(fcFoldStmts(p.t, fmt.Sprintf("p%d", i)))
			}
		}
	}
	if f.ret == nil {
		b.WriteString("  return h;\n}\n")
	} else if _, ok := f.ret.(fcScalar); ok {
		b.WriteString("  " + fcDecl(f.ret, "r") + ";\n" + fcMkStmts(f.ret, "r", "h") + "  return r;\n}\n")
	} else {
		b.WriteString("  " + fcDecl(f.ret, "r") + ";\n" + fcMkStmts(f.ret, "r", "h") + "  return r;\n}\n")
	}
	return b.String()
}

// callBody: unsigned long NAME(FT *f) builds args, calls through f, folds all.
func (g *fcGen) callBody(f *fcFunc, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "unsigned long %s(FT%d *f) {\n  unsigned long h = %dul;\n", name, f.k, g.r.Intn(1000))
	var args []string
	for i, p := range f.params {
		v := fmt.Sprintf("a%d", i)
		fmt.Fprintf(&b, "  %s;\n", fcDecl(p.t, v))
		b.WriteString(fcMkStmts(p.t, v, fmt.Sprintf("%dul", 17*i+3+g.r.Intn(50))))
		if p.ptr {
			args = append(args, "&"+v)
		} else {
			args = append(args, v)
		}
	}
	call := fmt.Sprintf("f(%s)", strings.Join(args, ", "))
	if f.ret == nil {
		fmt.Fprintf(&b, "  h += %s;\n", call)
	} else {
		fmt.Fprintf(&b, "  %s = %s;\n", fcDecl(f.ret, "r"), call)
		b.WriteString(fcFoldStmts(f.ret, "r"))
	}
	for i, p := range f.params {
		b.WriteString(fcFoldStmts(p.t, fmt.Sprintf("a%d", i)))
	}
	b.WriteString("  return h;\n}\n")
	return b.String()
}

// variadic part
func (g *fcGen) genVariadic(k int) *fcFunc {
	f := &fcFunc{k: k, variadic: true}
	n := 1 + g.r.Intn(8)
	if g.r.Intn(6) == 0 {
		n = 10 + g.r.Intn(12)
	}
	for i := 0; i < n; i++ {
		var p fcParam
		switch g.r.Intn(8) {
		case 0:
			p = fcParam{t: fcScalar{"int", fcInt, 32, true}, ptr: true} // void* to int
		case 1, 2, 3:
			p = fcParam{t: g.recs[g.r.Intn(len(g.recs))]}
		default:
			for {
				s := g.scalar()
				if s.kind == fcBool || s.bits < 32 && s.kind == fcInt || s.kind == fcFloat {
					continue // would be promoted
				}
				p = fcParam{t: s}
				break
			}
		}
		f.vtypes = append(f.vtypes, p)
	}
	return f
}

func (g *fcGen) vaBody(f *fcFunc, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "unsigned long %s(int n, ...) {\n  unsigned long h = n;\n  va_list ap;\n  va_start(ap, n);\n", name)
	for i, p := range f.vtypes {
		if p.ptr {
			fmt.Fprintf(&b, "  { int *q = (int *)va_arg(ap, void *); h = h * 31ul + (unsigned long)*q; }\n")
			continue
		}
		fmt.Fprintf(&b, "  { %s = va_arg(ap, %s);\n%s  }\n", fcDecl(p.t, "x"), fcTypeName(p.t), fcFoldStmts(p.t, "x"))
		_ = i
	}
	b.WriteString("  va_end(ap);\n  return h;\n}\n")
	return b.String()
}

func (g *fcGen) vaCall(f *fcFunc, name string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "unsigned long %s(VT%d *f) {\n  unsigned long h = 0;\n", name, f.k)
	args := []string{"(int)" + fmt.Sprint(len(f.vtypes))}
	for i, p := range f.vtypes {
		v := fmt.Sprintf("a%d", i)
		if p.ptr {
			fmt.Fprintf(&b, "  int %s = %d;\n", v, g.r.Intn(1000))
			args = append(args, "(void *)&"+v)
			continue
		}
		fmt.Fprintf(&b, "  %s;\n", fcDecl(p.t, v))
		b.WriteString(fcMkStmts(p.t, v, fmt.Sprintf("%dul", 11*i+g.r.Intn(40))))
		args = append(args, v)
	}
	fmt.Fprintf(&b, "  h += f(%s);\n  return h;\n}\n", strings.Join(args, ", "))
	return b.String()
}

type fcProgram struct {
	common string
	funcs  []*fcFunc
	vfuncs []*fcFunc
	g      *fcGen
	bodies []string // fn bodies
}

func fcBuild(seed int64) (*fcGen, string, []*fcFunc, []*fcFunc) {
	g := &fcGen{r: rand.New(rand.NewSource(seed)), ldOK: seed%3 == 0, bits: seed%2 == 0, align: seed%4 == 1}
	nr := 3 + g.r.Intn(4)
	for len(g.recs) < nr {
		g.newRec(2)
	}
	var b strings.Builder
	b.WriteString("#include <stdarg.h>\n#include <stdalign.h>\n#include <stdbool.h>\n")
	b.WriteString(g.recHelpers())
	var fs, vs []*fcFunc
	for k := 0; k < 5; k++ {
		f := g.randFunc(k)
		fs = append(fs, f)
		fmt.Fprintf(&b, "typedef %s FT%d(%s);\n", fcRetType(f), k, fcParamList(f, false))
	}
	for k := 0; k < 3; k++ {
		v := g.genVariadic(k)
		vs = append(vs, v)
		fmt.Fprintf(&b, "typedef unsigned long VT%d(int, ...);\n", k)
	}
	return g, b.String(), fs, vs
}

// side emits all definitions with a name prefix: P_fK, P_vK, P_callK, P_vcallK.
// The generator must be re-seeded identically for both sides, so bodies are
// produced once and renamed by the caller.
func fcSide(g *fcGen, fs, vs []*fcFunc, prefix string, bodyRNG int64, defPrefix ...string) string {
	dp := strings.Join(defPrefix, "")
	g.r = rand.New(rand.NewSource(bodyRNG))
	var b strings.Builder
	for _, f := range fs {
		b.WriteString(dp + g.fnBody(f, fmt.Sprintf("%sf%d", prefix, f.k)))
		b.WriteString(g.callBody(f, fmt.Sprintf("%scall%d", prefix, f.k)))
	}
	for _, v := range vs {
		b.WriteString(g.vaBody(v, fmt.Sprintf("%sv%d", prefix, v.k)))
		b.WriteString(g.vaCall(v, fmt.Sprintf("%svcall%d", prefix, v.k)))
	}
	return b.String()
}

func TestFuzzCallsProgram(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	n := fuzzCount(12)
	base := fuzzSeedBase()
	var st fzxStats
	for i := int64(0); i < int64(n); i++ {
		seed := i + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			g, common, fs, vs := fcBuild(seed)
			var b strings.Builder
			b.WriteString(common)
			// callee and caller in one translation unit; every call goes through
			// the function pointer and also directly.
			b.WriteString(fcSide(g, fs, vs, "g_", seed*7+1))
			var names []string
			for _, f := range fs {
				nm := fmt.Sprintf("f%d", len(names))
				fmt.Fprintf(&b, "int %s(void) { unsigned long h = g_call%d(g_f%d); h = h * 3 + g_call%d(&g_f%d); return (int)(h ^ (h >> 32)); }\n", nm, f.k, f.k, f.k, f.k)
				names = append(names, nm)
			}
			for _, v := range vs {
				nm := fmt.Sprintf("f%d", len(names))
				fmt.Fprintf(&b, "int %s(void) { unsigned long h = g_vcall%d(g_v%d); return (int)(h ^ (h >> 32)); }\n", nm, v.k, v.k)
				names = append(names, nm)
			}
			batch := fuzzBatch{source: b.String(), names: names}
			fzxCompare(t, &st, batch, "")
			// The same program with the callees declared extern "Go": C-ABI callers
			// reach Go-ABI definitions (and function pointers to them).
			if seed%2 == 0 && gccErr == nil && !fuzzGoDisabled {
				gb := batch
				var gsrc strings.Builder
				gsrc.WriteString(common)
				gsrc.WriteString(fcSide(g, fs, vs, "g_", seed*7+1, `extern "Go" `))
				gsrc.WriteString(b.String()[len(common)+len(fcSide(g, fs, vs, "g_", seed*7+1)):])
				gb.source = gsrc.String()
				want, err := runGccBatch(t, batch)
				if err != nil {
					return
				}
				prog, err := CompileProgram([]TranslationUnit{{Source: gb.source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
				if err != nil && strings.Contains(err.Error(), "budget exhausted") {
					fuzzGoDisabled = true
					return
				}
				if err != nil && strings.Contains(err.Error(), "exceeds backend limits") {
					// The Go ABI adapter limit (more than six float-bearing entry
					// parameters on amd64); not a defect.
					st.limits++
					t.Logf("extern Go variant skipped: %v", err)
					return
				}
				if err != nil {
					t.Errorf("extern Go variant: %v\n%s", err, gb.source)
					return
				}
				defer prog.Close()
				for i, nm := range names {
					got, err := prog.Call(nm)
					if err != nil || int32(got) != want[i] {
						st.failures++
						t.Errorf("extern Go variant %s = %d, %v, want %d\n%s", nm, int32(got), err, want[i], gb.source)
						return
					}
				}
			}
		})
	}
	st.report(t, "calls")
}

func TestFuzzCallsABI(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	if gccErr != nil {
		t.Skip("gcc unavailable")
	}
	n := fuzzCount(12)
	base := fuzzSeedBase()
	programs, failures := 0, 0
	for i := int64(0); i < int64(n); i++ {
		seed := i + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			programs++
			g, common, fs, vs := fcBuild(seed)
			jsrc := common + fcSide(g, fs, vs, "j_", seed*7+2)
			gsrc := common + fcSide(g, fs, vs, "g_", seed*7+2)
			// each side needs the other side's callee symbols for the cross calls only
			// through pointers handed in by main, so no externs are needed.
			var m strings.Builder
			m.WriteString("#include <stdio.h>\n")
			for _, f := range fs {
				fmt.Fprintf(&m, "extern unsigned long j_call%d(FT%d *); extern %s j_f%d(%s);\n", f.k, f.k, fcRetType(f), f.k, fcParamList(f, false))
			}
			for _, v := range vs {
				fmt.Fprintf(&m, "extern unsigned long j_vcall%d(VT%d *); extern unsigned long j_v%d(int, ...);\n", v.k, v.k, v.k)
			}
			m.WriteString("int main(void) {\n")
			for _, f := range fs {
				fmt.Fprintf(&m, "  printf(\"f%d %%lu %%lu %%lu %%lu\\n\", g_call%d(g_f%d), j_call%d(g_f%d), g_call%d(j_f%d), j_call%d(j_f%d));\n", f.k, f.k, f.k, f.k, f.k, f.k, f.k, f.k, f.k)
			}
			for _, v := range vs {
				fmt.Fprintf(&m, "  printf(\"v%d %%lu %%lu %%lu %%lu\\n\", g_vcall%d(g_v%d), j_vcall%d(g_v%d), g_vcall%d(j_v%d), j_vcall%d(j_v%d));\n", v.k, v.k, v.k, v.k, v.k, v.k, v.k, v.k, v.k)
			}
			m.WriteString("  return 0;\n}\n")
			gmain := gsrc + m.String()
			object, err := EmitObject(TranslationUnit{Source: jsrc, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}, compile.TargetSpec{}, abi.C)
			if err != nil {
				failures++
				t.Fatalf("nyancc emit: %v\nsource:\n%s", err, jsrc)
			}
			dir := t.TempDir()
			keep := func() string {
				if d := os.Getenv("NYANCC_FUZZ_KEEP"); d != "" {
					os.WriteFile(filepath.Join(d, fmt.Sprintf("abi_seed%d_nyancc.c", seed)), []byte(jsrc), 0o644)
					os.WriteFile(filepath.Join(d, fmt.Sprintf("abi_seed%d_gcc.c", seed)), []byte(gmain), 0o644)
					return "sources saved"
				}
				return "nyancc side:\n" + jsrc + "\ngcc side:\n" + gmain
			}
			op, cp := filepath.Join(dir, "j.o"), filepath.Join(dir, "g.c")
			os.WriteFile(op, object, 0o600)
			os.WriteFile(cp, []byte(gmain), 0o600)
			// the nyancc-side symbols are prototyped in main by the extern lines above,
			// which need the typedefs in gsrc (common text precedes them).
			exe := filepath.Join(dir, "x")
			if o, err := exec.Command(gccPath, "-std=c2x", "-w", "-o", exe, cp, op).CombinedOutput(); err != nil {
				if strings.Contains(string(o), "internal compiler error") {
					t.Skip("gcc ICE")
				}
				failures++
				t.Fatalf("link: %v\n%.1500s\n%s", err, o, keep())
			}
			out, err := runBounded(t, exe)
			if err != nil {
				failures++
				t.Fatalf("run: %v\n%s", err, keep())
			}
			for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				f := strings.Fields(l)
				if len(f) != 5 || f[1] != f[2] || f[1] != f[3] || f[1] != f[4] {
					failures++
					t.Errorf("%s: gcc->gcc, nyancc->gcc, gcc->nyancc, nyancc->nyancc = %v\n%s", f[0], f[1:], keep())
					return
				}
			}
		})
	}
	t.Logf("ABI programs %d, failures %d", programs, failures)
}

func fcHasRec(t fcT) bool {
	switch v := t.(type) {
	case *fcRec:
		return true
	case fcArr:
		return fcHasRec(v.elem)
	}
	return false
}
