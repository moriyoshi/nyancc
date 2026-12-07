package nyancc

// Deterministic differential fuzzing (see .agents/docs/JOURNAL.md, audit round 2).
//
// Generated programs are well defined by construction: every expression is
// evaluated by a Go model of N3220 (conversions 6.3, operators 6.5); any
// subexpression that would be undefined behaviour is rewritten and the
// program re-evaluated. nyancc must agree with the model through both entry ABIs,
// and the model itself is checked against gcc -std=c2x -O0 when gcc exists
// (gcc 13 has no _BitInt, so programs using it are compared with the model only).
//
// NYANCC_FUZZ_N scales the number of programs per category (default 12),
// NYANCC_FUZZ_SEED offsets the seeds.

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func fuzzCount(def int) int {
	if s := os.Getenv("NYANCC_FUZZ_N"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			return n
		}
	}
	return def
}

func fuzzSeedBase() int64 {
	if s := os.Getenv("NYANCC_FUZZ_SEED"); s != "" {
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n
		}
	}
	return 0
}

// fuzzBatch is a program of independent functions f0..fN-1 each returning int.
type fuzzBatch struct {
	source string
	names  []string
	// prefix and funcs, when set, let a failing batch be retried one
	// function at a time: source is prefix followed by every function.
	prefix string
	funcs  []string
}

// runNyanccBatch returns the result of each function through each entry ABI.
var fuzzGoFuncs int

func runNyanccBatch(t *testing.T, b fuzzBatch) (map[string][]int32, error) {
	t.Helper()
	out := map[string][]int32{}
	for _, flavor := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		if flavor.name == "Go" {
			// The process-wide Go registration budget is a few thousand
			// functions; spend it on the first programs only.
			if fuzzGoDisabled || fuzzGoFuncs+len(b.names) > 3000 {
				continue
			}
			fuzzGoFuncs += len(b.names)
		}
		prog, err := CompileProgram([]TranslationUnit{{Source: b.source}}, compile.TargetSpec{}, flavor.abi)
		if err != nil && flavor.name == "Go" && strings.Contains(err.Error(), "budget exhausted") {
			// Other tests of the process spent the permanent registrations too.
			fuzzGoDisabled = true
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", flavor.name, err)
		}
		for _, n := range b.names {
			got, err := prog.Call(n)
			if err != nil {
				prog.Close()
				return nil, fmt.Errorf("%s call %s: %w", flavor.name, n, err)
			}
			out[flavor.name] = append(out[flavor.name], int32(got))
		}
		prog.Close()
	}
	return out, nil
}

var gccPath, gccErr = hostGCC()

// hostGCC finds the differential oracle. On a 386 host the gcc on the PATH
// is the build machine's, whose long, pointers and layouts are not the
// 386 process's: the differential fuzzers are skipped there (docs/PLAN-386.md).
func hostGCC() (string, error) {
	if runtime.GOARCH == "386" {
		return "", errors.New("the gcc of the build machine is not an ILP32 oracle for a 386 test process")
	}
	return exec.LookPath("gcc")
}

// runGccBatch compiles the source with gcc and runs every function.
func runGccBatch(t *testing.T, b fuzzBatch, extra ...string) ([]int32, error) {
	t.Helper()
	dir := t.TempDir()
	var m strings.Builder
	m.WriteString("#include <stdio.h>\n")
	for _, n := range b.names {
		fmt.Fprintf(&m, "int %s(void);\n", n)
	}
	m.WriteString("int main(void) {\n")
	for _, n := range b.names {
		fmt.Fprintf(&m, "printf(\"%%d\\n\", %s());\n", n)
	}
	m.WriteString("return 0; }\n")
	a, c := filepath.Join(dir, "a.c"), filepath.Join(dir, "m.c")
	os.WriteFile(a, []byte(b.source), 0o644)
	os.WriteFile(c, []byte(m.String()), 0o644)
	args := append([]string{"-std=c2x", "-O0", "-w", "-o", filepath.Join(dir, "x"), a, c}, extra...)
	if o, err := exec.Command(gccPath, args...).CombinedOutput(); err != nil {
		if strings.Contains(string(o), "internal compiler error") {
			t.Skipf("gcc ICE (gcc defect): %.300s", o)
		}
		return nil, fmt.Errorf("gcc: %v\n%s", err, o)
	}
	o, err := runBounded(t, filepath.Join(dir, "x"))
	if err != nil {
		return nil, fmt.Errorf("run: %v", err)
	}
	var res []int32
	for _, l := range strings.Fields(string(o)) {
		v, _ := strconv.Atoi(l)
		res = append(res, int32(v))
	}
	return res, nil
}

// ---- types ----

type fzType struct {
	name   string // identity
	cname  string // spelling in declarations
	fl     int    // 0 integer, 1 float, 2 double
	bits   int
	signed bool
	bit    bool // bit-precise
	isBool bool
	ord    int // standard rank order (0 for bit-precise)
}

var (
	fzBool   = fzType{name: "bool", cname: "bool", bits: 1, isBool: true}
	fzChar   = fzType{name: "char", cname: "char", bits: 8, signed: true, ord: 1}
	fzSChar  = fzType{name: "schar", cname: "signed char", bits: 8, signed: true, ord: 1}
	fzUChar  = fzType{name: "uchar", cname: "unsigned char", bits: 8, ord: 1}
	fzShort  = fzType{name: "short", cname: "short", bits: 16, signed: true, ord: 2}
	fzUShort = fzType{name: "ushort", cname: "unsigned short", bits: 16, ord: 2}
	fzInt    = fzType{name: "int", cname: "int", bits: 32, signed: true, ord: 3}
	fzUInt   = fzType{name: "uint", cname: "unsigned", bits: 32, ord: 3}
	fzLong   = fzType{name: "long", cname: "long", bits: 64, signed: true, ord: 4}
	fzULong  = fzType{name: "ulong", cname: "unsigned long", bits: 64, ord: 4}
	fzLL     = fzType{name: "ll", cname: "long long", bits: 64, signed: true, ord: 5}
	fzULL    = fzType{name: "ull", cname: "unsigned long long", bits: 64, ord: 5}
	fzFloat  = fzType{name: "float", cname: "float", fl: 1}
	fzDouble = fzType{name: "double", cname: "double", fl: 2}
)

func fzBitInt(n int, signed bool) fzType {
	if signed {
		return fzType{name: fmt.Sprintf("bi%d", n), cname: fmt.Sprintf("_BitInt(%d)", n), bits: n, signed: true, bit: true}
	}
	return fzType{name: fmt.Sprintf("ubi%d", n), cname: fmt.Sprintf("unsigned _BitInt(%d)", n), bits: n, bit: true}
}

var fzStdInts = []fzType{fzBool, fzSChar, fzUChar, fzShort, fzUShort, fzInt, fzUInt, fzLong, fzULong, fzLL, fzULL}

func (t fzType) isFloat() bool { return t.fl != 0 }

func (t fzType) minmax() (lo, hi *big.Int) {
	one := big.NewInt(1)
	if t.isBool {
		return big.NewInt(0), one
	}
	if t.signed {
		hi = new(big.Int).Lsh(one, uint(t.bits-1))
		lo = new(big.Int).Neg(hi)
		hi.Sub(hi, one)
		return
	}
	hi = new(big.Int).Lsh(one, uint(t.bits))
	hi.Sub(hi, one)
	return big.NewInt(0), hi
}

func fzPromote(t fzType) fzType {
	if t.isFloat() || t.bit || t.ord >= 3 {
		return t
	}
	return fzInt
}

func fzRankCmp(a, b fzType) int {
	if a.bits != b.bits {
		if a.bits < b.bits {
			return -1
		}
		return 1
	}
	if a.ord != b.ord {
		if a.ord < b.ord {
			return -1
		}
		return 1
	}
	return 0
}

func fzCorrespondingUnsigned(t fzType) fzType {
	if t.bit {
		return fzBitInt(t.bits, false)
	}
	switch t.ord {
	case 3:
		return fzUInt
	case 4:
		return fzULong
	case 5:
		return fzULL
	}
	panic("no unsigned")
}

// fzUAC is the usual arithmetic conversions result type (6.3.1.8).
func fzUAC(a, b fzType) fzType {
	if a.fl != 0 || b.fl != 0 {
		if a.fl > b.fl {
			return a
		}
		if b.fl > a.fl {
			return b
		}
		return a
	}
	a, b = fzPromote(a), fzPromote(b)
	if a.name == b.name {
		return a
	}
	if a.signed == b.signed {
		if fzRankCmp(a, b) >= 0 {
			return a
		}
		return b
	}
	u, s := a, b
	if a.signed {
		u, s = b, a
	}
	if fzRankCmp(u, s) >= 0 {
		return u
	}
	if s.bits > u.bits {
		return s
	}
	return fzCorrespondingUnsigned(s)
}

// ---- values ----

type fzVal struct {
	t fzType
	i *big.Int
	f float64
}

func fzWrap(i *big.Int, t fzType) *big.Int {
	if t.isBool {
		if i.Sign() != 0 {
			return big.NewInt(1)
		}
		return big.NewInt(0)
	}
	m := new(big.Int).Lsh(big.NewInt(1), uint(t.bits))
	r := new(big.Int).Mod(i, m)
	if t.signed && r.Cmp(new(big.Int).Lsh(big.NewInt(1), uint(t.bits-1))) >= 0 {
		r.Sub(r, m)
	}
	return r
}

func fzInRange(i *big.Int, t fzType) bool {
	lo, hi := t.minmax()
	return i.Cmp(lo) >= 0 && i.Cmp(hi) <= 0
}

func fzRoundFloat(f float64, t fzType) float64 {
	if t.fl == 1 {
		return float64(float32(f))
	}
	return f
}

// fzConv converts v to t; ok is false when the conversion is undefined.
func fzConv(v fzVal, t fzType) (fzVal, bool) {
	if t.isFloat() {
		if v.t.isFloat() {
			return fzVal{t: t, f: fzRoundFloat(v.f, t)}, true
		}
		p := uint(24)
		if t.fl == 2 {
			p = 53
		}
		f, _ := new(big.Float).SetPrec(p).SetMode(big.ToNearestEven).SetInt(v.i).Float64()
		return fzVal{t: t, f: f}, true
	}
	if v.t.isFloat() {
		if t.isBool {
			if v.f != 0 {
				return fzVal{t: t, i: big.NewInt(1)}, true
			}
			return fzVal{t: t, i: big.NewInt(0)}, true
		}
		tr := math.Trunc(v.f)
		if math.IsNaN(tr) || math.IsInf(tr, 0) {
			return fzVal{}, false
		}
		bi, _ := new(big.Float).SetFloat64(tr).Int(nil)
		if !fzInRange(bi, t) {
			return fzVal{}, false
		}
		return fzVal{t: t, i: bi}, true
	}
	return fzVal{t: t, i: fzWrap(v.i, t)}, true
}

// ---- expression trees ----

type fzNode struct {
	kind string // lit var un bin land lor cast cond comma assign incdec
	op   string
	a, b *fzNode
	c    *fzNode
	ty   fzType
	val  fzVal  // lit
	text string // lit spelling override
	vr   int    // var / assign / incdec target
	post bool
}

type fzVar struct {
	name string
	ty   fzType // type when read; for a bit-field its promoted type
	init fzVal
	// bit-field members (all in one struct per function): width, signedness
	// of the field, and the declared type values are converted to when stored.
	bfBits   int
	bfSigned bool
	decl     fzType
}

type fzEval struct {
	vars []fzVar
	st   []fzVal
	ub   *fzNode
}

func (e *fzEval) fail(n *fzNode) fzVal {
	if e.ub == nil {
		e.ub = n
	}
	return fzVal{t: n.ty, i: big.NewInt(0)}
}

func fzTruth(v fzVal) bool {
	if v.t.isFloat() {
		return v.f != 0
	}
	return v.i.Sign() != 0
}

func fzBool01(b bool) fzVal {
	if b {
		return fzVal{t: fzInt, i: big.NewInt(1)}
	}
	return fzVal{t: fzInt, i: big.NewInt(0)}
}

func (e *fzEval) conv(n *fzNode, v fzVal, t fzType) fzVal {
	r, ok := fzConv(v, t)
	if !ok {
		return e.fail(n)
	}
	return r
}

func (e *fzEval) arith(n *fzNode, op string, x, y fzVal) fzVal {
	switch op {
	case "<<", ">>":
		lt := fzPromote(x.t)
		x = e.conv(n, x, lt)
		y = e.conv(n, y, fzPromote(y.t))
		if y.i.Sign() < 0 || y.i.Cmp(big.NewInt(int64(lt.bits))) >= 0 {
			return e.fail(n)
		}
		s := uint(y.i.Int64())
		if op == ">>" {
			return fzVal{t: lt, i: new(big.Int).Rsh(x.i, s)}
		}
		r := new(big.Int).Lsh(x.i, s)
		if lt.signed {
			if x.i.Sign() < 0 || !fzInRange(r, lt) {
				return e.fail(n)
			}
			return fzVal{t: lt, i: r}
		}
		return fzVal{t: lt, i: fzWrap(r, lt)}
	}
	t := fzUAC(x.t, y.t)
	x, y = e.conv(n, x, t), e.conv(n, y, t)
	if t.isFloat() {
		var r float64
		switch op {
		case "+":
			r = fzRoundFloat(x.f+y.f, t)
		case "-":
			r = fzRoundFloat(x.f-y.f, t)
		case "*":
			r = fzRoundFloat(x.f*y.f, t)
		case "/":
			if y.f == 0 {
				return e.fail(n)
			}
			r = fzRoundFloat(x.f/y.f, t)
		default:
			panic("float op " + op)
		}
		if math.IsNaN(r) || math.IsInf(r, 0) {
			return e.fail(n)
		}
		return fzVal{t: t, f: r}
	}
	r := new(big.Int)
	switch op {
	case "+":
		r.Add(x.i, y.i)
	case "-":
		r.Sub(x.i, y.i)
	case "*":
		r.Mul(x.i, y.i)
	case "/", "%":
		if y.i.Sign() == 0 {
			return e.fail(n)
		}
		q, m := new(big.Int).QuoRem(x.i, y.i, new(big.Int))
		if t.signed && !fzInRange(q, t) {
			return e.fail(n)
		}
		if op == "/" {
			r = q
		} else {
			r = m
		}
	case "&":
		r.And(x.i, y.i)
	case "|":
		r.Or(x.i, y.i)
	case "^":
		r.Xor(x.i, y.i)
	default:
		panic("op " + op)
	}
	if t.signed && !fzInRange(r, t) {
		return e.fail(n)
	}
	return fzVal{t: t, i: fzWrap(r, t)}
}

func fzCompare(op string, x, y fzVal) fzVal {
	t := fzUAC(x.t, y.t)
	x, _ = fzConv(x, t)
	y, _ = fzConv(y, t)
	var c int
	if t.isFloat() {
		switch {
		case x.f < y.f:
			c = -1
		case x.f > y.f:
			c = 1
		}
	} else {
		c = x.i.Cmp(y.i)
	}
	switch op {
	case "<":
		return fzBool01(c < 0)
	case ">":
		return fzBool01(c > 0)
	case "<=":
		return fzBool01(c <= 0)
	case ">=":
		return fzBool01(c >= 0)
	case "==":
		return fzBool01(c == 0)
	}
	return fzBool01(c != 0)
}

func (e *fzEval) eval(n *fzNode) fzVal {
	switch n.kind {
	case "lit":
		return n.val
	case "var":
		return e.st[n.vr]
	case "un":
		x := e.eval(n.a)
		switch n.op {
		case "!":
			return fzBool01(!fzTruth(x))
		case "+":
			return e.conv(n, x, fzPromote(x.t))
		case "-":
			if x.t.isFloat() {
				return fzVal{t: x.t, f: -x.f}
			}
			return e.arith(n, "-", fzVal{t: x.t, i: big.NewInt(0)}, x)
		case "~":
			p := e.conv(n, x, fzPromote(x.t))
			return fzVal{t: p.t, i: fzWrap(new(big.Int).Not(p.i), p.t)}
		}
	case "bin":
		x := e.eval(n.a)
		y := e.eval(n.b)
		switch n.op {
		case "<", ">", "<=", ">=", "==", "!=":
			return fzCompare(n.op, x, y)
		}
		return e.arith(n, n.op, x, y)
	case "land":
		if !fzTruth(e.eval(n.a)) {
			return fzBool01(false)
		}
		return fzBool01(fzTruth(e.eval(n.b)))
	case "lor":
		if fzTruth(e.eval(n.a)) {
			return fzBool01(true)
		}
		return fzBool01(fzTruth(e.eval(n.b)))
	case "cast", "call":
		return e.conv(n, e.eval(n.a), n.ty)
	case "cond":
		if fzTruth(e.eval(n.a)) {
			return e.conv(n, e.eval(n.b), n.ty)
		}
		return e.conv(n, e.eval(n.c), n.ty)
	case "comma":
		e.eval(n.a)
		return e.eval(n.b)
	case "assign":
		t := e.st[n.vr].t
		r := e.eval(n.a)
		if n.op != "=" {
			r = e.arith(n, strings.TrimSuffix(n.op, "="), e.st[n.vr], r)
		}
		return e.store(n, r, t)
	case "incdec":
		old := e.st[n.vr]
		op := "+"
		if n.op == "--" {
			op = "-"
		}
		one := fzVal{t: fzInt, i: big.NewInt(1)}
		r := e.store(n, e.arith(n, op, old, one), old.t)
		if n.post {
			return old
		}
		return r
	}
	panic("eval " + n.kind + n.op)
}

// store converts r to the variable's type (through the declared type and the
// field width for a bit-field), records it and returns the stored value.
func (e *fzEval) store(n *fzNode, r fzVal, t fzType) fzVal {
	v := e.vars[n.vr]
	if v.bfBits == 0 {
		r = e.conv(n, r, t)
		e.st[n.vr] = r
		return r
	}
	d := e.conv(n, r, v.decl)
	m := new(big.Int).Lsh(big.NewInt(1), uint(v.bfBits))
	w := new(big.Int).Mod(d.i, m)
	if v.bfSigned && w.Cmp(new(big.Int).Lsh(big.NewInt(1), uint(v.bfBits-1))) >= 0 {
		w.Sub(w, m)
	}
	r = fzVal{t: fzInt, i: w}
	e.st[n.vr] = r
	return r
}

func (n *fzNode) defuse() {
	switch {
	case n.kind == "bin" && strings.Contains("+-*/%", n.op) && !n.ty.isFloat():
		n.op = "^"
	case n.kind == "bin" && (n.op == "<<" || n.op == ">>") && !(n.b.kind == "lit" && n.b.val.i != nil && n.b.val.i.Sign() == 0):
		n.b = fzLit(fzInt, 0)
	default:
		*n = *fzLit(n.ty, 1)
	}
}

// ---- spelling ----

func fzIntLit(t fzType, i *big.Int) string {
	if i.Sign() < 0 {
		m := new(big.Int).Neg(i)
		m.Sub(m, big.NewInt(1))
		if t.ord >= 3 && !t.bit {
			return "(-" + fzIntLit(t, m) + "-1)"
		}
		return "((" + t.cname + ")(-" + m.String() + "ll-1))"
	}
	s := i.String()
	switch t.name {
	case "int":
		return s
	case "uint":
		return s + "u"
	case "long":
		return s + "l"
	case "ulong":
		return s + "ul"
	case "ll":
		return s + "ll"
	case "ull":
		return s + "ull"
	}
	if i.Sign() < 0 {
		m := new(big.Int).Neg(i)
		m.Sub(m, big.NewInt(1))
		return "((" + t.cname + ")(-" + m.String() + "ll-1))"
	}
	if i.IsUint64() && i.Cmp(big.NewInt(math.MaxInt64)) > 0 {
		s += "ull"
	} else {
		s += "ll"
	}
	return "((" + t.cname + ")" + s + ")"
}

func fzLit(t fzType, v int64) *fzNode {
	n := &fzNode{kind: "lit", ty: t}
	if t.isFloat() {
		n.val = fzVal{t: t, f: float64(v)}
	} else {
		n.val = fzVal{t: t, i: big.NewInt(v)}
	}
	return n
}

func fzFloatText(f float64, t fzType) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.ContainsAny(s, ".e") {
		s += ".0"
	}
	if t.fl == 1 {
		s += "f"
	}
	return s
}

func (n *fzNode) String(vars []fzVar) string {
	switch n.kind {
	case "lit":
		if n.text != "" {
			return n.text
		}
		if n.ty.isFloat() {
			if n.val.f < 0 {
				return "(" + fzFloatText(n.val.f, n.ty) + ")"
			}
			return fzFloatText(n.val.f, n.ty)
		}
		return fzIntLit(n.ty, n.val.i)
	case "var":
		return vars[n.vr].name
	case "un":
		return "(" + n.op + n.a.String(vars) + ")"
	case "bin":
		return "(" + n.a.String(vars) + " " + n.op + " " + n.b.String(vars) + ")"
	case "land":
		return "(" + n.a.String(vars) + " && " + n.b.String(vars) + ")"
	case "lor":
		return "(" + n.a.String(vars) + " || " + n.b.String(vars) + ")"
	case "cast":
		return "((" + n.ty.cname + ")" + n.a.String(vars) + ")"
	case "call":
		return "cv_" + n.ty.name + "(" + n.a.String(vars) + ")"
	case "cond":
		return "(" + n.a.String(vars) + " ? " + n.b.String(vars) + " : " + n.c.String(vars) + ")"
	case "comma":
		return "(" + n.a.String(vars) + ", " + n.b.String(vars) + ")"
	case "assign":
		return "(" + vars[n.vr].name + " " + n.op + " " + n.a.String(vars) + ")"
	case "incdec":
		if n.post {
			return "(" + vars[n.vr].name + n.op + ")"
		}
		return "(" + n.op + vars[n.vr].name + ")"
	}
	panic("string " + n.kind)
}

// occ counts the nodes naming each variable and which are written.
func (n *fzNode) occ(occ map[int]int, written map[int]bool) {
	if n == nil {
		return
	}
	switch n.kind {
	case "var":
		occ[n.vr]++
	case "assign", "incdec":
		occ[n.vr]++
		written[n.vr] = true
	}
	n.a.occ(occ, written)
	n.b.occ(occ, written)
	n.c.occ(occ, written)
}

// sequencedOK reports whether no object that is modified is also named
// elsewhere in the same expression.
func (n *fzNode) sequencedOK() bool {
	occ, w := map[int]int{}, map[int]bool{}
	n.occ(occ, w)
	for v := range w {
		if occ[v] != 1 {
			return false
		}
	}
	return true
}

// ---- generator ----

type fzGen struct {
	r      *rand.Rand
	vars   []fzVar
	useBit bool
	limit  int // debugging: keep only the first limit top-level statements
}

func (g *fzGen) pick(n int) int { return g.r.Intn(n) }

func (g *fzGen) randType() fzType {
	switch g.pick(10) {
	case 0:
		return fzFloat
	case 1:
		return fzDouble
	case 2, 3:
		if g.useBit {
			w := []int{1, 2, 3, 7, 8, 13, 31, 32, 33, 40, 63, 64}[g.pick(12)]
			s := g.pick(2) == 0
			if s && w < 2 {
				w = 2
			}
			return fzBitInt(w, s)
		}
	}
	return fzStdInts[g.pick(len(fzStdInts))]
}

func (g *fzGen) randValue(t fzType) fzVal {
	if t.isFloat() {
		return fzVal{t: t, f: float64(g.pick(2000)-1000) / 8}
	}
	lo, hi := t.minmax()
	switch g.pick(5) {
	case 0:
		return fzVal{t: t, i: lo}
	case 1:
		return fzVal{t: t, i: hi}
	case 2:
		return fzVal{t: t, i: fzWrap(big.NewInt(int64(g.pick(5)-2)), t)}
	}
	rng := new(big.Int).Sub(hi, lo)
	rng.Add(rng, big.NewInt(1))
	// favour small magnitudes so that arithmetic rarely overflows
	if g.pick(2) == 0 && t.bits > 8 {
		rng = big.NewInt(int64(1) << uint(2+g.pick(14)))
		v := new(big.Int).Rand(g.r, rng)
		if t.signed {
			v.Sub(v, new(big.Int).Rsh(rng, 1))
		}
		return fzVal{t: t, i: fzWrap(v, t)}
	}
	v := new(big.Int).Rand(g.r, rng)
	v.Add(v, lo)
	return fzVal{t: t, i: v}
}

func (g *fzGen) newVars(n int) {
	g.vars = nil
	for i := 0; i < n; i++ {
		t := g.randType()
		v := g.randValue(t)
		g.vars = append(g.vars, fzVar{name: fmt.Sprintf("v%d", i), ty: t, init: v})
	}
	// a few enum-typed and plain-char variables (read-only char)
	g.vars = append(g.vars,
		fzVar{name: "e1", ty: fzType{name: "uchar", cname: "enum E1", bits: 8, ord: 1}, init: fzVal{t: fzUChar, i: big.NewInt(7)}},
		fzVar{name: "e2", ty: fzType{name: "int", cname: "enum E2", bits: 32, signed: true, ord: 3}, init: fzVal{t: fzInt, i: big.NewInt(-3)}},
		fzVar{name: "ch", ty: fzChar, init: fzVal{t: fzChar, i: big.NewInt(97)}})
	// bit-fields of one struct: int, unsigned and bool members, each read
	// as a promoted int.
	for i := 0; i < 2+g.pick(3); i++ {
		v := fzVar{name: fmt.Sprintf("s.b%d", i), ty: fzInt}
		switch g.pick(3) {
		case 0:
			v.decl, v.bfBits, v.bfSigned = fzInt, 2+g.pick(30), true
		case 1:
			v.decl, v.bfBits = fzUInt, 1+g.pick(31)
		default:
			v.decl, v.bfBits = fzBool, 1
		}
		lo, hi := new(big.Int), new(big.Int).Lsh(big.NewInt(1), uint(v.bfBits))
		if v.bfSigned {
			lo.Neg(new(big.Int).Rsh(hi, 1))
			hi.Rsh(hi, 1)
		}
		span := new(big.Int).Sub(hi, lo)
		x := new(big.Int).Rand(g.r, span)
		v.init = fzVal{t: fzInt, i: x.Add(x, lo)}
		g.vars = append(g.vars, v)
	}
}

func (g *fzGen) leaf() *fzNode {
	switch g.pick(8) {
	case 0, 1, 2, 3:
		idx := g.pick(len(g.vars))
		return &fzNode{kind: "var", vr: idx, ty: g.vars[idx].ty}
	case 4:
		consts := []struct {
			s string
			t fzType
			v int64
		}{{"EA", fzUChar, 1}, {"EB", fzUChar, 7}, {"EC", fzUChar, 200}, {"ED", fzInt, -3}, {"EE", fzInt, 1000}, {"EF", fzInt, 1001}}
		c := consts[g.pick(len(consts))]
		n := fzLit(c.t, c.v)
		n.text = c.s
		return n
	case 5:
		if g.useBit {
			v := int64(g.pick(40))
			n := &fzNode{kind: "lit"}
			bl := big.NewInt(v).BitLen()
			if g.pick(2) == 0 {
				w := bl + 1
				if w < 2 {
					w = 2
				}
				n.ty = fzBitInt(w, true)
				n.text = fmt.Sprintf("%dwb", v)
			} else {
				w := bl
				if w < 1 {
					w = 1
				}
				n.ty = fzBitInt(w, false)
				n.text = fmt.Sprintf("%duwb", v)
			}
			n.val = fzVal{t: n.ty, i: big.NewInt(v)}
			return n
		}
	case 6:
		t := fzFloat
		if g.pick(2) == 0 {
			t = fzDouble
		}
		return &fzNode{kind: "lit", ty: t, val: fzVal{t: t, f: float64(g.pick(100)) / 8}}
	}
	t := []fzType{fzInt, fzInt, fzUInt, fzLong, fzULong, fzLL, fzULL}[g.pick(7)]
	v := int64(g.pick(70))
	if g.pick(8) == 0 {
		v = int64(g.pick(1 << 30))
	}
	return fzLit(t, v)
}

func (g *fzGen) asInt(n *fzNode) *fzNode {
	if n.ty.isFloat() {
		return &fzNode{kind: "cast", a: n, ty: []fzType{fzInt, fzLL, fzUInt, fzUChar, fzShort}[g.pick(5)]}
	}
	return n
}

func (g *fzGen) expr(d int) *fzNode {
	if d <= 0 || g.pick(8) == 0 {
		return g.leaf()
	}
	switch k := g.pick(20); {
	case k < 8:
		a, b := g.expr(d-1), g.expr(d-1)
		ops := []string{"+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>"}
		op := ops[g.pick(len(ops))]
		if a.ty.isFloat() || b.ty.isFloat() {
			if g.pick(3) > 0 {
				op = []string{"+", "-", "*", "/"}[g.pick(4)]
			} else {
				a, b = g.asInt(a), g.asInt(b)
			}
		}
		n := &fzNode{kind: "bin", op: op, a: a, b: b}
		if op == "<<" || op == ">>" {
			n.ty = fzPromote(a.ty)
			if g.pick(3) > 0 { // keep shift counts sane
				n.b = &fzNode{kind: "bin", op: "&", a: b, b: fzLit(fzInt, int64(g.pick(70)))}
				n.b.ty = fzUAC(b.ty, fzInt)
			}
		} else {
			n.ty = fzUAC(a.ty, b.ty)
		}
		return n
	case k < 10:
		ops := []string{"<", ">", "<=", ">=", "==", "!="}
		return &fzNode{kind: "bin", op: ops[g.pick(6)], a: g.expr(d - 1), b: g.expr(d - 1), ty: fzInt}
	case k < 11:
		return &fzNode{kind: []string{"land", "lor"}[g.pick(2)], a: g.expr(d - 1), b: g.expr(d - 1), ty: fzInt}
	case k < 13:
		t := g.randType()
		return &fzNode{kind: "cast", a: g.expr(d - 1), ty: t}
	case k < 14:
		t := g.randType()
		return &fzNode{kind: "call", a: g.expr(d - 1), ty: t}
	case k < 15:
		a := g.expr(d - 1)
		switch g.pick(3) {
		case 0:
			return &fzNode{kind: "un", op: "!", a: a, ty: fzInt}
		case 1:
			if !a.ty.isFloat() {
				return &fzNode{kind: "un", op: "~", a: a, ty: fzPromote(a.ty)}
			}
		}
		return &fzNode{kind: "un", op: []string{"+", "-"}[g.pick(2)], a: a, ty: fzPromote(a.ty)}
	case k < 17:
		a, b, c := g.expr(d-1), g.expr(d-1), g.expr(d-1)
		return &fzNode{kind: "cond", a: a, b: b, c: c, ty: fzUAC(b.ty, c.ty)}
	case k < 18:
		a, b := g.expr(d-1), g.expr(d-1)
		if b.kind == "var" && g.vars[b.vr].bfBits != 0 {
			// Whether (x, bitfield) keeps the bit-field's narrow type is
			// not settled by N3220 (gcc: yes, clang: no); promote explicitly.
			b = &fzNode{kind: "un", op: "+", a: b, ty: fzInt}
		}
		return &fzNode{kind: "comma", a: a, b: b, ty: b.ty}
	case k < 19:
		return g.sideEffect(d-1, true)
	}
	return g.expr(d - 1)
}

// assignable picks a variable to modify. Bit-fields are modified only by
// statements: the type of an assignment expression naming a bit-field is not
// pinned down by N3220 (gcc keeps the narrow type, nyancc promotes), so such a
// value is never consumed.
func (g *fzGen) assignable(embedded bool) int {
	for {
		i := g.pick(len(g.vars))
		if g.vars[i].name != "ch" && !(embedded && g.vars[i].bfBits != 0) {
			return i
		}
	}
}

// bitfieldOperand converts a floating value to an integer before it is stored
// into a bit-field: gcc treats a float converted to a field narrower than its
// declared type as undefined when the value does not fit the field (it
// saturates at -O2 and folds differently at -O0), N3220 does not say.
func (g *fzGen) bitfieldOperand(n *fzNode) *fzNode {
	if n.ty.isFloat() {
		return g.asInt(n)
	}
	return n
}

func (g *fzGen) sideEffect(d int, embedded bool) *fzNode {
	vr := g.assignable(embedded)
	t := g.vars[vr].ty
	switch g.pick(3) {
	case 0:
		return &fzNode{kind: "incdec", op: []string{"++", "--"}[g.pick(2)], vr: vr, post: g.pick(2) == 0, ty: t}
	case 1:
		rhs := g.expr(d)
		if g.vars[vr].bfBits != 0 {
			rhs = g.bitfieldOperand(rhs)
		}
		return &fzNode{kind: "assign", op: "=", vr: vr, a: rhs, ty: t}
	}
	ops := []string{"+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "<<=", ">>="}
	op := ops[g.pick(len(ops))]
	rhs := g.expr(d)
	if t.isFloat() {
		op = ops[g.pick(4)]
	} else if rhs.ty.isFloat() {
		if strings.ContainsAny(op, "%&|^<>") {
			rhs = g.asInt(rhs)
		}
	}
	if g.vars[vr].bfBits != 0 {
		rhs = g.bitfieldOperand(rhs)
	}
	if op == "<<=" || op == ">>=" {
		rhs = &fzNode{kind: "bin", op: "&", a: rhs, b: fzLit(fzInt, int64(g.pick(70))), ty: fzUAC(rhs.ty, fzInt)}
	}
	return &fzNode{kind: "assign", op: op, vr: vr, a: rhs, ty: t}
}

// ---- statements ----

type fzStmt struct {
	kind string // hash assign if loop
	e    *fzNode
	body []*fzStmt
	els  []*fzStmt
	n    int
}

func (g *fzGen) stmt(d int) *fzStmt {
	for try := 0; ; try++ {
		var s *fzStmt
		switch k := g.pick(12); {
		case k < 6:
			s = &fzStmt{kind: "hash", e: g.expr(4)}
		case k < 8:
			s = &fzStmt{kind: "expr", e: g.sideEffect(3, false)}
		case k < 9 && d > 0:
			s = &fzStmt{kind: "if", e: g.expr(3), body: g.block(d-1, 1+g.pick(2)), els: g.block(d-1, g.pick(2))}
		case k < 10 && d > 0:
			s = &fzStmt{kind: "loop", n: 1 + g.pick(4), body: g.block(d-1, 1+g.pick(3))}
		default:
			s = &fzStmt{kind: "hash", e: g.expr(6)}
		}
		if s.e == nil || s.e.sequencedOK() {
			return s
		}
		if try > 50 {
			return &fzStmt{kind: "hash", e: g.leaf()}
		}
	}
}

func (g *fzGen) block(d, n int) []*fzStmt {
	var out []*fzStmt
	for i := 0; i < n; i++ {
		out = append(out, g.stmt(d))
	}
	return out
}

// fzTrace, when set, collects the running hash after every hash statement
// (a debugging aid for bisecting a mismatch against a printf trace).
var fzTrace *[]uint64

type fzRun struct {
	e fzEval
	h uint64
}

func (r *fzRun) exec(ss []*fzStmt) {
	for _, s := range ss {
		if r.e.ub != nil {
			return
		}
		switch s.kind {
		case "hash":
			v := r.e.eval(s.e)
			var x uint64
			if v.t.isFloat() {
				x = fzFloatBits(v.f)
			} else {
				x = fzWrap(v.i, fzULL).Uint64()
			}
			r.h = r.h*1099511628211 + x
			if fzTrace != nil {
				*fzTrace = append(*fzTrace, r.h)
			}
		case "expr":
			r.e.eval(s.e)
		case "if":
			if fzTruth(r.e.eval(s.e)) {
				r.exec(s.body)
			} else {
				r.exec(s.els)
			}
		case "loop":
			for i := 0; i < s.n; i++ {
				r.exec(s.body)
			}
		}
	}
}

func fzSpell(b *strings.Builder, ss []*fzStmt, vars []fzVar, ind string) {
	for _, s := range ss {
		switch s.kind {
		case "hash":
			if s.e.ty.isFloat() {
				fmt.Fprintf(b, "%sh = h * 1099511628211ull + fz_hd(%s);\n", ind, s.e.String(vars))
			} else {
				fmt.Fprintf(b, "%sh = h * 1099511628211ull + (unsigned long long)%s;\n", ind, s.e.String(vars))
			}
		case "expr":
			fmt.Fprintf(b, "%s%s;\n", ind, s.e.String(vars))
		case "if":
			fmt.Fprintf(b, "%sif (%s) {\n", ind, s.e.String(vars))
			fzSpell(b, s.body, vars, ind+"  ")
			fmt.Fprintf(b, "%s} else {\n", ind)
			fzSpell(b, s.els, vars, ind+"  ")
			fmt.Fprintf(b, "%s}\n", ind)
		case "loop":
			fmt.Fprintf(b, "%sfor (int it%d = 0; it%d < %d; it%d++) {\n", ind, len(ind), len(ind), s.n, len(ind))
			fzSpell(b, s.body, vars, ind+"  ")
			fmt.Fprintf(b, "%s}\n", ind)
		}
	}
}

// fzPreludeFor declares an identity function cv_T for every type the
// generator can pick, so calls exercise implicit argument and return
// conversions.
func fzPreludeFor(useBit bool) string {
	var b strings.Builder
	b.WriteString(fzPrelude)
	types := append([]fzType{}, fzStdInts...)
	types = append(types, fzFloat, fzDouble)
	if useBit {
		for _, w := range []int{1, 2, 3, 7, 8, 13, 31, 32, 33, 40, 63, 64} {
			if w >= 2 {
				types = append(types, fzBitInt(w, true))
			}
			types = append(types, fzBitInt(w, false))
		}
	}
	for _, t := range types {
		fmt.Fprintf(&b, "static %s cv_%s(%s x) { return x; }\n", t.cname, t.name, t.cname)
	}
	return b.String()
}

const fzPrelude = `enum E1 : unsigned char { EA = 1, EB = 7, EC = 200 };
enum E2 { ED = -3, EE = 1000, EF };
static unsigned long long fz_hd(double d) { if (d == 0) d = 0; union { double d; unsigned long long u; } x; x.d = d; return x.u; }
`

func fzHashVal(h uint64, v fzVal) uint64 {
	var x uint64
	if v.t.isFloat() {
		x = fzFloatBits(v.f)
	} else {
		x = fzWrap(v.i, fzULL).Uint64()
	}
	return h*1099511628211 + x
}

// genFunc builds function name, returning its source and the model result.
func (g *fzGen) genFunc(name string) (src string, want int32, usesBit bool) {
	g.newVars(6 + g.pick(8))
	body := g.block(2, 4+g.pick(8))
	if g.limit > 0 && g.limit < len(body) {
		body = body[:g.limit]
	}
	var final fzRun
	for iter := 0; ; iter++ {
		if iter > 400 {
			body = []*fzStmt{{kind: "hash", e: fzLit(fzInt, 1)}}
			iter = 0
		}
		final = fzRun{h: 14695981039346656037}
		final.e.vars = g.vars
		final.e.st = make([]fzVal, len(g.vars))
		for i, v := range g.vars {
			final.e.st[i] = v.init
		}
		final.exec(body)
		if final.e.ub == nil {
			break
		}
		final.e.ub.defuse()
	}
	local := g.pick(2) == 0
	prefixVars := make([]fzVar, len(g.vars))
	var fn strings.Builder
	fmt.Fprintf(&fn, "int %s(void) {\n", name)
	var bitfields, bitinits []string
	for i, v := range g.vars {
		prefixVars[i] = v
		prefixVars[i].name = name + "_" + v.name
		if v.bfBits != 0 {
			member := strings.TrimPrefix(v.name, "s.")
			bitfields = append(bitfields, fmt.Sprintf("%s %s : %d;", v.decl.cname, member, v.bfBits))
			bitinits = append(bitinits, fmt.Sprintf(".%s = %s", member, v.init.i))
			continue
		}
		var init string
		switch {
		case v.ty.isFloat():
			init = fzFloatText(v.init.f, v.ty)
			if v.init.f < 0 {
				init = "(" + init + ")"
			}
		case v.ty.isBool:
			init = v.init.i.String()
		case strings.HasPrefix(v.ty.cname, "enum"):
			init = "(" + v.ty.cname + ")" + fzIntLit(v.ty, v.init.i)
		default:
			init = fzIntLit(v.ty, v.init.i)
		}
		if v.ty.bit {
			usesBit = true
		}
		st := ""
		if !local {
			st = "static "
		}
		fmt.Fprintf(&fn, "  %s%s %s = %s;\n", st, v.ty.cname, prefixVars[i].name, init)
	}
	st := ""
	if !local {
		st = "static "
	}
	fmt.Fprintf(&fn, "  %sstruct { %s } %s_s = { %s };\n", st, strings.Join(bitfields, " "), name, strings.Join(bitinits, ", "))
	fn.WriteString("  unsigned long long h = 14695981039346656037ull;\n")
	fzSpell(&fn, body, prefixVars, "  ")
	h := final.h
	for i, v := range prefixVars {
		if v.ty.isFloat() {
			fmt.Fprintf(&fn, "  h = h * 1099511628211ull + fz_hd(%s);\n", v.name)
		} else {
			fmt.Fprintf(&fn, "  h = h * 1099511628211ull + (unsigned long long)%s;\n", v.name)
		}
		h = fzHashVal(h, final.e.st[i])
		if fzTrace != nil {
			*fzTrace = append(*fzTrace, h)
		}
	}
	fn.WriteString("  return (int)(h ^ (h >> 32));\n}\n")
	return fn.String(), int32(h ^ (h >> 32)), usesBit
}

func TestFuzzExpressions(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	n := fuzzCount(12)
	base := fuzzSeedBase()
	for seed := int64(0); seed < int64(n); seed++ {
		seed := seed + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			g := &fzGen{r: rand.New(rand.NewSource(seed)), useBit: seed%2 == 0}
			var b strings.Builder
			b.WriteString(fzPreludeFor(g.useBit))
			var names []string
			var want []int32
			anyBit := false
			for i := 0; i < 6; i++ {
				name := fmt.Sprintf("f%d", i)
				src, w, bit := g.genFunc(name)
				b.WriteString(src)
				names = append(names, name)
				want = append(want, w)
				anyBit = anyBit || bit
			}
			batch := fuzzBatch{source: b.String(), names: names}
			dump := func() string { return "program:\n" + batch.source }
			if gccErr == nil && !anyBit {
				got, err := runGccBatch(t, batch)
				if err != nil {
					t.Fatalf("%v\n%s", err, dump())
				}
				for i := range want {
					if got[i] != want[i] {
						t.Fatalf("MODEL vs gcc mismatch in %s: model %d gcc %d\n%s", names[i], want[i], got[i], dump())
					}
				}
			}
			res, err := runNyanccBatch(t, batch)
			if err != nil {
				t.Fatalf("%v\n%s", err, dump())
			}
			for flavor, got := range res {
				for i := range want {
					if got[i] != want[i] {
						t.Errorf("nyancc(%s) %s = %d, want %d\n%s", flavor, names[i], got[i], want[i], dump())
						return
					}
				}
			}
		})
	}
}

// fzFloatBits hashes +0 and -0 alike (gcc folds 0 - 0.0 to -0.0 on aarch64).
func fzFloatBits(f float64) uint64 {
	if f == 0 {
		return 0
	}
	return math.Float64bits(f)
}
