package nyancc

// Round 5 fuzzer for _BitInt(N) and unsigned _BitInt(N), N in 1..64, in full
// programs. gcc 13 has no _BitInt, so every function carries a Go model
// (big.Int arithmetic, the expression model of fuzz_diff_test.go) and nyancc must
// agree with the model through both entry ABIs. Check kinds: operators and
// shifts, conversions through all integer and floating types, by-value
// passing and returning of scalars and records (including stack arguments),
// varargs, struct/union/array layout, bit-fields of _BitInt, atomics,
// _Generic, literal types, and constraint violations that must be diagnosed.
// printf %wN formatting is compared with gcc (TestFuzzBitIntPrintf).
//
// NYANCC_FUZZ_N scales the program count, NYANCC_FUZZ_SEED offsets the seeds and
// NYANCC_FUZZ_KEEP names a directory that receives failing sources.

import (
	"fmt"
	"math/big"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

const fz5Prelude = `#include <stdarg.h>
#include <stddef.h>
#include <stdatomic.h>
static unsigned long long r5_hd(double d) { if (d == 0) d = 0; union { double d; unsigned long long u; } x; x.d = d; return x.u; }
`

type fz5Fn struct {
	r      *rand.Rand
	g      *fzGen
	prefix strings.Builder
	body   strings.Builder
	uid    int
	h      uint64
	checks map[string]int
}

func (f *fz5Fn) pick(n int) int { return f.r.Intn(n) }

func (f *fz5Fn) next() int { f.uid++; return f.uid }

// bitType returns a random _BitInt type; widths cluster at the edges.
func (f *fz5Fn) bitType(allowSigned1 bool) fzType {
	var w int
	switch f.pick(4) {
	case 0:
		w = []int{1, 2, 3, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64}[f.pick(14)]
	default:
		w = 1 + f.pick(64)
	}
	s := f.pick(2) == 0
	if s && w < 2 {
		if allowSigned1 {
			w = 2
		} else {
			s = false
		}
	}
	return fzBitInt(w, s)
}

// intType is a bit-precise or a standard integer type.
func (f *fz5Fn) intType(withBool bool) fzType {
	if f.pick(10) < 6 {
		return f.bitType(true)
	}
	for {
		t := fzStdInts[f.pick(len(fzStdInts))]
		if t.isBool && !withBool {
			continue
		}
		return t
	}
}

func (f *fz5Fn) val(t fzType) fzVal { return f.g.randValue(t) }

// lit spells a value of an integer type.
func fz5Lit(v fzVal) string {
	if v.t.isFloat() {
		return "(" + v.t.cname + ")" + fzFloatText(v.f, v.t)
	}
	if v.t.isBool {
		return v.i.String()
	}
	return fzIntLit(v.t, v.i)
}

func fz5Uns(t fzType) fzType {
	if t.bit {
		return fzBitInt(t.bits, false)
	}
	switch {
	case t.bits <= 8:
		return fzUChar
	case t.bits <= 16:
		return fzUShort
	case t.bits <= 32:
		return fzUInt
	}
	return fzULL
}

func fz5Size(t fzType) int {
	if !t.bit {
		if t.isBool {
			return 1
		}
		return t.bits / 8
	}
	switch {
	case t.bits <= 8:
		return 1
	case t.bits <= 16:
		return 2
	case t.bits <= 32:
		return 4
	}
	return 8
}

func (f *fz5Fn) hashV(expr string, v fzVal) {
	if v.t.isFloat() {
		fmt.Fprintf(&f.body, "  h = h * 1099511628211ull + r5_hd((double)(%s));\n", expr)
		f.h = f.h*1099511628211 + fzFloatBits(v.f)
		return
	}
	fmt.Fprintf(&f.body, "  h = h * 1099511628211ull + (unsigned long long)(%s);\n", expr)
	f.h = f.h*1099511628211 + fzWrap(v.i, fzULL).Uint64()
}

func (f *fz5Fn) hashInt(expr string, v int64) {
	f.hashV(expr, fzVal{t: fzULL, i: big.NewInt(v)})
}

func (f *fz5Fn) vol() string {
	if f.pick(2) == 0 {
		return "volatile "
	}
	return ""
}

// ---- K1: operators ----

func (f *fz5Fn) kBin() bool {
	for try := 0; try < 40; try++ {
		t1, t2 := f.intType(true), f.intType(true)
		if f.pick(4) == 0 {
			t2 = t1
		}
		a, b := f.val(t1), f.val(t2)
		ops := []string{"+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>", "<", ">", "<=", ">=", "==", "!="}
		op := ops[f.pick(len(ops))]
		if op == "<<" || op == ">>" {
			lt := fzPromote(t1)
			c := int64(f.pick(lt.bits))
			if t2.isBool {
				c &= 1
			}
			b = fzVal{t: t2, i: fzWrap(big.NewInt(c), t2)}
			if b.i.Sign() < 0 {
				b.i = big.NewInt(c & 1)
			}
		}
		e := &fzEval{}
		n := &fzNode{ty: fzInt}
		var res fzVal
		if op == "<" || op == ">" || op == "<=" || op == ">=" || op == "==" || op == "!=" {
			res = fzCompare(op, a, b)
		} else {
			res = e.arith(n, op, a, b)
		}
		if e.ub != nil {
			continue
		}
		fmt.Fprintf(&f.body, "  { %s%s a = %s; %s%s b = %s;\n", f.vol(), t1.cname, fz5Lit(a), f.vol(), t2.cname, fz5Lit(b))
		f.hashV(fmt.Sprintf("a %s b", op), res)
		f.body.WriteString("  }\n")
		return true
	}
	return false
}

// ---- K2: conversions ----

var fz5LD = fzType{name: "ld", cname: "long double", fl: 3}

func (f *fz5Fn) kConv() bool {
	for try := 0; try < 40; try++ {
		var t0 fzType
		switch f.pick(6) {
		case 0:
			t0 = fzFloat
		case 1:
			t0 = fzDouble
		default:
			t0 = f.intType(true)
		}
		cur := f.val(t0)
		if t0.isFloat() {
			cur = fzVal{t: t0, f: float64(f.pick(4000)-2000) / 16}
			if f.pick(3) == 0 {
				cur.f = float64(f.pick(1<<30)) + 0.5
			}
			cur.f = fzRoundFloat(cur.f, t0)
		}
		viaLD := false
		var sb strings.Builder
		fmt.Fprintf(&sb, "  { %s%s v0 = %s;\n", f.vol(), t0.cname, fz5Lit(cur))
		prev := "v0"
		ok := true
		stages := 2 + f.pick(3)
		for i := 1; i <= stages && ok; i++ {
			var t fzType
			switch f.pick(8) {
			case 0:
				t = fzFloat
			case 1:
				t = fzDouble
			case 2:
				t = fz5LD
				if i == stages {
					t = fzDouble
				}
			default:
				t = f.intType(true)
			}
			if t.fl == 3 {
				fmt.Fprintf(&sb, "  long double v%d = (long double)%s;\n", i, prev)
				viaLD = true
			} else {
				if viaLD && !t.isFloat() && !t.isBool && !cur.t.isFloat() && !fzInRange(cur.i, t) {
					// the integer went through long double: a floating to
					// integer conversion out of range is undefined
					ok = false
					break
				}
				viaLD = false
				nv, good := fzConv(cur, t)
				if !good {
					ok = false
					break
				}
				cur = nv
				if t.isFloat() && !t.isBool && f.pick(2) == 0 {
					fmt.Fprintf(&sb, "  %s v%d; v%d = %s;\n", t.cname, i, i, prev)
				} else {
					fmt.Fprintf(&sb, "  %s v%d = (%s)%s;\n", t.cname, i, t.cname, prev)
				}
			}
			prev = fmt.Sprintf("v%d", i)
		}
		if !ok {
			continue
		}
		f.body.WriteString(sb.String())
		f.hashV(prev, cur)
		f.body.WriteString("  }\n")
		return true
	}
	return false
}

// ---- K3: by-value passing and returning ----

type fz5Param struct {
	t   fzType
	dbl bool
	v   fzVal
	op  string
}

func (f *fz5Fn) kCall() bool {
	id := f.next()
	ta, tb := f.intType(false), f.intType(false)
	n := 1 + f.pick(11)
	if f.pick(3) == 0 {
		n = 6 + f.pick(8)
	}
	ps := make([]fz5Param, n)
	for i := range ps {
		if f.pick(6) == 0 {
			ps[i] = fz5Param{t: fzDouble, dbl: true, v: fzVal{t: fzDouble, f: float64(f.pick(2000)-1000) / 8}}
		} else {
			t := f.intType(true)
			ps[i] = fz5Param{t: t, v: f.val(t)}
		}
		ps[i].op = []string{"+", "-", "^"}[f.pick(3)]
	}
	// helper
	ua, ub := fz5Uns(ta), fz5Uns(tb)
	var h strings.Builder
	fmt.Fprintf(&h, "struct W%d { %s x; %s y; };\n", id, ta.cname, tb.cname)
	fmt.Fprintf(&h, "static struct W%d fn%d(struct W%d w", id, id, id)
	for i, p := range ps {
		fmt.Fprintf(&h, ", %s p%d", p.t.cname, i)
	}
	fmt.Fprintf(&h, ") {\n  %s ax = (%s)w.x; %s ay = (%s)w.y;\n", ua.cname, ua.cname, ub.cname, ub.cname)
	for i, p := range ps {
		if p.dbl {
			fmt.Fprintf(&h, "  ax = (%s)(ax %s (%s)(long long)p%d); ay = (%s)(ay %s (%s)(long long)p%d);\n", ua.cname, p.op, ua.cname, i, ub.cname, p.op, ub.cname, i)
		} else {
			fmt.Fprintf(&h, "  ax = (%s)(ax %s (%s)p%d); ay = (%s)(ay %s (%s)p%d);\n", ua.cname, p.op, ua.cname, i, ub.cname, p.op, ub.cname, i)
		}
	}
	fmt.Fprintf(&h, "  struct W%d r; r.x = (%s)ax; r.y = (%s)ay; return r;\n}\n", id, ta.cname, tb.cname)
	f.prefix.WriteString(h.String())
	apply := func(x, y *big.Int, ps []fz5Param) (*big.Int, *big.Int) {
		ax, ay := fzWrap(x, ua), fzWrap(y, ub)
		for _, p := range ps {
			var pv *big.Int
			if p.dbl {
				pv = big.NewInt(int64(p.v.f))
			} else {
				pv = p.v.i
			}
			apply1 := func(acc *big.Int, u fzType) *big.Int {
				w := fzWrap(pv, u)
				switch p.op {
				case "+":
					return fzWrap(new(big.Int).Add(acc, w), u)
				case "-":
					return fzWrap(new(big.Int).Sub(acc, w), u)
				}
				return fzWrap(new(big.Int).Xor(acc, w), u)
			}
			ax, ay = apply1(ax, ua), apply1(ay, ub)
		}
		return fzWrap(ax, ta), fzWrap(ay, tb)
	}
	args := func(ps []fz5Param) string {
		var s strings.Builder
		for _, p := range ps {
			s.WriteString(", " + fz5Lit(p.v))
		}
		return s.String()
	}
	w := fzVal{t: ta, i: f.val(ta).i}
	wy := f.val(tb).i
	fmt.Fprintf(&f.body, "  { struct W%d w = { %s, %s };\n", id, fz5Lit(w), fz5Lit(fzVal{t: tb, i: wy}))
	x, y := apply(w.i, wy, ps)
	call := fmt.Sprintf("fn%d", id)
	if f.pick(3) == 0 {
		fmt.Fprintf(&f.body, "  struct W%d (*fp)(struct W%d", id, id)
		for _, p := range ps {
			fmt.Fprintf(&f.body, ", %s", p.t.cname)
		}
		fmt.Fprintf(&f.body, ") = fn%d;\n", id)
		call = "fp"
	}
	if f.pick(2) == 0 {
		// nested: the result of one call is the record argument of the next
		ps2 := make([]fz5Param, len(ps))
		copy(ps2, ps)
		for i := range ps2 {
			if !ps2[i].dbl {
				ps2[i].v = f.val(ps2[i].t)
			}
		}
		x, y = apply(x, y, ps2)
		fmt.Fprintf(&f.body, "  struct W%d r = %s(%s(w%s)%s);\n", id, call, call, args(ps), args(ps2))
	} else {
		fmt.Fprintf(&f.body, "  struct W%d r = %s(w%s);\n", id, call, args(ps))
	}
	f.hashV("r.x", fzVal{t: ta, i: x})
	f.hashV("r.y", fzVal{t: tb, i: y})
	f.body.WriteString("  }\n")
	return true
}

// ---- K4: varargs ----

func (f *fz5Fn) kVarargs() bool {
	id := f.next()
	n := 1 + f.pick(10)
	type arg struct {
		t fzType
		v fzVal
	}
	var as []arg
	for i := 0; i < n; i++ {
		switch f.pick(8) {
		case 0:
			as = append(as, arg{fzDouble, fzVal{t: fzDouble, f: float64(f.pick(4000)-2000) / 16}})
		case 1:
			t := []fzType{fzInt, fzUInt, fzLong, fzULL}[f.pick(4)]
			as = append(as, arg{t, f.val(t)})
		default:
			t := f.bitType(true)
			as = append(as, arg{t, f.val(t)})
		}
	}
	var h strings.Builder
	fmt.Fprintf(&h, "static unsigned long long va%d(int n, ...) {\n  va_list ap; va_start(ap, n); unsigned long long h = 14695981039346656037ull;\n", id)
	for _, a := range as {
		if a.t.isFloat() {
			fmt.Fprintf(&h, "  { double x = va_arg(ap, double); h = h * 1099511628211ull + r5_hd(x); }\n")
		} else {
			fmt.Fprintf(&h, "  { %s x = va_arg(ap, %s); h = h * 1099511628211ull + (unsigned long long)x; }\n", a.t.cname, a.t.cname)
		}
	}
	h.WriteString("  va_end(ap); return h;\n}\n")
	f.prefix.WriteString(h.String())
	hh := uint64(14695981039346656037)
	var call strings.Builder
	for _, a := range as {
		call.WriteString(", " + fz5Lit(a.v))
		if a.t.isFloat() {
			hh = hh*1099511628211 + fzFloatBits(a.v.f)
		} else {
			hh = hh*1099511628211 + fzWrap(a.v.i, fzULL).Uint64()
		}
	}
	// the result is hashed as a 64-bit value
	fmt.Fprintf(&f.body, "  { unsigned long long r = va%d(%d%s);\n", id, n, call.String())
	f.hashV("r", fzVal{t: fzULL, i: new(big.Int).SetUint64(hh)})
	f.body.WriteString("  }\n")
	return true
}

// ---- K5: layout ----

func (f *fz5Fn) kLayout() bool {
	id := f.next()
	union := f.pick(4) == 0
	nm := 1 + f.pick(6)
	type mem struct {
		t    fzType
		n    int // 0 scalar
		name string
		v    []fzVal
	}
	var ms []mem
	for i := 0; i < nm; i++ {
		m := mem{t: f.intType(true), name: fmt.Sprintf("m%d", i)}
		if f.pick(3) == 0 {
			m.n = 1 + f.pick(5)
		}
		cnt := 1
		if m.n > 0 {
			cnt = m.n
		}
		for j := 0; j < cnt; j++ {
			m.v = append(m.v, f.val(m.t))
		}
		ms = append(ms, m)
	}
	kw := "struct"
	if union {
		kw = "union"
	}
	var d strings.Builder
	fmt.Fprintf(&d, "%s L%d {", kw, id)
	size, align := 0, 1
	offs := make([]int, nm)
	for i, m := range ms {
		sz := fz5Size(m.t)
		al := sz
		total := sz
		if m.n > 0 {
			total = sz * m.n
			fmt.Fprintf(&d, " %s %s[%d];", m.t.cname, m.name, m.n)
		} else {
			fmt.Fprintf(&d, " %s %s;", m.t.cname, m.name)
		}
		if al > align {
			align = al
		}
		if union {
			offs[i] = 0
			if total > size {
				size = total
			}
		} else {
			size = (size + al - 1) / al * al
			offs[i] = size
			size += total
		}
	}
	size = (size + align - 1) / align * align
	d.WriteString(" };\n")
	f.prefix.WriteString(d.String())
	fmt.Fprintf(&f.body, "  { %s L%d s = {0};\n", kw, id)
	f.hashInt(fmt.Sprintf("sizeof(%s L%d)", kw, id), int64(size))
	f.hashInt(fmt.Sprintf("_Alignof(%s L%d)", kw, id), int64(align))
	for i, m := range ms {
		f.hashInt(fmt.Sprintf("offsetof(%s L%d, %s)", kw, id, m.name), int64(offs[i]))
		if m.n > 0 {
			f.hashInt(fmt.Sprintf("sizeof s.%s", m.name), int64(fz5Size(m.t)*m.n))
			f.hashInt(fmt.Sprintf("(char *)&s.%s[%d] - (char *)&s.%s[0]", m.name, m.n-1, m.name), int64(fz5Size(m.t)*(m.n-1)))
		}
	}
	// stores, then reads (a union keeps only the last store of a member, so
	// stores and reads go member by member)
	for _, m := range ms {
		if m.n > 0 {
			for j, v := range m.v {
				fmt.Fprintf(&f.body, "  s.%s[%d] = %s;\n", m.name, j, fz5Lit(v))
			}
			for j, v := range m.v {
				f.hashV(fmt.Sprintf("s.%s[%d]", m.name, j), v)
			}
		} else {
			fmt.Fprintf(&f.body, "  s.%s = %s;\n", m.name, fz5Lit(m.v[0]))
			f.hashV("s."+m.name, m.v[0])
		}
	}
	f.body.WriteString("  }\n")
	return true
}

// ---- K6: bit-fields of _BitInt ----

func (f *fz5Fn) kBitfield() bool {
	id := f.next()
	type fld struct {
		t   fzType
		w   int
		cur *big.Int
	}
	var fs []fld
	var d strings.Builder
	fmt.Fprintf(&d, "struct B%d {", id)
	nf := 1 + f.pick(5)
	for i := 0; i < nf; i++ {
		t := f.bitType(true)
		if f.pick(5) == 0 {
			t = []fzType{fzInt, fzUInt}[f.pick(2)]
		}
		w := 1 + f.pick(t.bits)
		if t.signed && w < 2 {
			w = 2
		}
		if t.signed && !t.bit && w > t.bits {
			w = t.bits
		}
		fs = append(fs, fld{t: t, w: w, cur: big.NewInt(0)})
		fmt.Fprintf(&d, " %s f%d : %d;", t.cname, i, w)
		if f.pick(4) == 0 {
			fmt.Fprintf(&d, " int : %d;", 1+f.pick(5))
		}
	}
	d.WriteString(" };\n")
	f.prefix.WriteString(d.String())
	fmt.Fprintf(&f.body, "  { struct B%d s = {0};\n", id)
	ft := func(i int) fzType {
		t := fs[i].t
		t.bits = fs[i].w
		return t
	}
	for step := 0; step < 8+f.pick(10); step++ {
		i := f.pick(len(fs))
		fl := &fs[i]
		ftype := ft(i)
		switch f.pick(7) {
		case 0, 1:
			v := f.val(fl.t)
			fl.cur = fzWrap(v.i, ftype)
			fmt.Fprintf(&f.body, "  s.f%d = %s;\n", i, fz5Lit(v))
		case 2:
			k := int64(f.pick(100))
			op := []string{"^=", "|=", "&="}[f.pick(3)]
			var r *big.Int
			switch op {
			case "^=":
				r = new(big.Int).Xor(fl.cur, big.NewInt(k))
			case "|=":
				r = new(big.Int).Or(fl.cur, big.NewInt(k))
			default:
				r = new(big.Int).And(fl.cur, big.NewInt(k))
			}
			fl.cur = fzWrap(r, ftype)
			fmt.Fprintf(&f.body, "  s.f%d %s %d;\n", i, op, k)
		case 3:
			if fl.t.signed {
				continue
			}
			k := int64(f.pick(100))
			op := []string{"+=", "-="}[f.pick(2)]
			r := new(big.Int)
			if op == "+=" {
				r.Add(fl.cur, big.NewInt(k))
			} else {
				r.Sub(fl.cur, big.NewInt(k))
			}
			fl.cur = fzWrap(r, ftype)
			fmt.Fprintf(&f.body, "  s.f%d %s %du;\n", i, op, k)
		case 4:
			if fl.t.signed {
				continue
			}
			fl.cur = fzWrap(new(big.Int).Add(fl.cur, big.NewInt(1)), ftype)
			fmt.Fprintf(&f.body, "  s.f%d++;\n", i)
		case 5:
			// compare against a constant through the promoted value
			k := f.val(fzLL)
			res := fzBool01(fl.cur.Cmp(k.i) < 0)
			f.hashV(fmt.Sprintf("(long long)s.f%d < %s", i, fz5Lit(k)), res)
		default:
			f.hashV(fmt.Sprintf("s.f%d", i), fzVal{t: fl.t, i: fl.cur})
		}
	}
	for i := range fs {
		f.hashV(fmt.Sprintf("s.f%d", i), fzVal{t: fs[i].t, i: fs[i].cur})
	}
	f.body.WriteString("  }\n")
	return true
}

// ---- K7: atomics ----

func (f *fz5Fn) kAtomic() bool {
	id := f.next()
	t := f.bitType(true)
	cur := f.val(t).i
	fmt.Fprintf(&f.body, "  { _Atomic(%s) a%d = %s;\n", t.cname, id, fz5Lit(fzVal{t: t, i: cur}))
	wrap := func(x *big.Int) *big.Int { return fzWrap(x, t) }
	name := fmt.Sprintf("a%d", id)
	for step := 0; step < 4+f.pick(8); step++ {
		k := f.val(t)
		switch f.pick(11) {
		case 0:
			f.hashV(fmt.Sprintf("atomic_load(&%s)", name), fzVal{t: t, i: cur})
		case 1:
			fmt.Fprintf(&f.body, "  atomic_store(&%s, %s);\n", name, fz5Lit(k))
			cur = k.i
		case 2:
			f.hashV(fmt.Sprintf("atomic_exchange(&%s, %s)", name, fz5Lit(k)), fzVal{t: t, i: cur})
			cur = k.i
		case 3:
			f.hashV(fmt.Sprintf("atomic_fetch_add(&%s, %s)", name, fz5Lit(k)), fzVal{t: t, i: cur})
			cur = wrap(new(big.Int).Add(cur, k.i))
		case 4:
			f.hashV(fmt.Sprintf("atomic_fetch_sub(&%s, %s)", name, fz5Lit(k)), fzVal{t: t, i: cur})
			cur = wrap(new(big.Int).Sub(cur, k.i))
		case 5:
			f.hashV(fmt.Sprintf("atomic_fetch_xor(&%s, %s)", name, fz5Lit(k)), fzVal{t: t, i: cur})
			cur = wrap(new(big.Int).Xor(cur, k.i))
		case 6:
			f.hashV(fmt.Sprintf("atomic_fetch_or(&%s, %s)", name, fz5Lit(k)), fzVal{t: t, i: cur})
			cur = wrap(new(big.Int).Or(cur, k.i))
		case 7:
			f.hashV(fmt.Sprintf("atomic_fetch_and(&%s, %s)", name, fz5Lit(k)), fzVal{t: t, i: cur})
			cur = wrap(new(big.Int).And(cur, k.i))
		case 8:
			// compare-exchange, matching half of the time
			exp := k
			if f.pick(2) == 0 {
				exp = fzVal{t: t, i: cur}
			}
			nv := f.val(t)
			fmt.Fprintf(&f.body, "  { %s e = %s;\n", t.cname, fz5Lit(exp))
			ok := exp.i.Cmp(cur) == 0
			f.hashV(fmt.Sprintf("atomic_compare_exchange_strong(&%s, &e, %s)", name, fz5Lit(nv)), fzBool01(ok))
			old := cur
			if ok {
				cur = nv.i
			}
			// e holds the old value after a failure and is untouched (equal
			// to the old value) after a success
			f.hashV("e", fzVal{t: t, i: old})
			f.body.WriteString("  }\n")
		case 9:
			// operator forms (compound assignment, ++ on an atomic)
			if t.signed {
				continue
			}
			fmt.Fprintf(&f.body, "  %s++;\n", name)
			cur = wrap(new(big.Int).Add(cur, big.NewInt(1)))
		default:
			kk := int64(f.pick(50))
			fmt.Fprintf(&f.body, "  %s += %d;\n", name, kk)
			cur = wrap(new(big.Int).Add(cur, big.NewInt(kk)))
		}
	}
	f.hashV(name, fzVal{t: t, i: cur})
	f.body.WriteString("  }\n")
	return true
}

// ---- K8: _Generic and literal types ----

func (f *fz5Fn) kGeneric() bool {
	pool := []fzType{fzBool, fzChar, fzSChar, fzUChar, fzShort, fzUShort, fzInt, fzUInt, fzLong, fzULong, fzLL, fzULL, fzFloat, fzDouble}
	for i := 0; i < 6; i++ {
		pool = append(pool, f.bitType(true))
	}
	// dedupe
	seen := map[string]bool{}
	var assoc []fzType
	for _, t := range pool {
		if f.pick(3) == 0 && !seen[t.name] {
			seen[t.name] = true
			assoc = append(assoc, t)
		}
	}
	ctl := pool[f.pick(len(pool))]
	if f.pick(2) == 0 && len(assoc) > 0 {
		ctl = assoc[f.pick(len(assoc))]
	}
	quals := []string{"", "const ", "volatile ", "const volatile "}[f.pick(4)]
	hasDef := f.pick(2) == 0 || len(assoc) == 0
	// shuffle
	f.r.Shuffle(len(assoc), func(i, j int) { assoc[i], assoc[j] = assoc[j], assoc[i] })
	var sb strings.Builder
	want := int64(-1)
	for i, t := range assoc {
		spell := t.cname
		if t.bit && t.signed && f.pick(2) == 0 {
			spell = "signed " + spell
		}
		fmt.Fprintf(&sb, "%s: %d, ", spell, i+1)
		if t.name == ctl.name {
			want = int64(i + 1)
		}
	}
	if hasDef {
		sb.WriteString("default: 99, ")
		if want < 0 {
			want = 99
		}
	}
	if want < 0 {
		return false
	}
	expr := ""
	switch f.pick(3) {
	case 0:
		expr = fmt.Sprintf("(%s)0", ctl.cname)
	case 1:
		fmt.Fprintf(&f.body, "  { %s%s g = 0;\n", quals, ctl.cname)
		expr = "g"
	default:
		expr = fmt.Sprintf("(%s)0", ctl.cname)
	}
	open := strings.HasPrefix(expr, "g")
	f.hashInt(fmt.Sprintf("_Generic(%s, %s)", expr, strings.TrimSuffix(sb.String(), ", ")), want)
	if open {
		f.body.WriteString("  }\n")
	}
	return true
}

// literal suffix wb/uwb widths: a value v has width bitlen(v)+1 (signed) or
// bitlen(v) (unsigned, minimum 1).
func (f *fz5Fn) kLiteral() bool {
	var v *big.Int
	switch f.pick(3) {
	case 0:
		v = big.NewInt(int64(f.pick(300)))
	case 1:
		v = new(big.Int).Lsh(big.NewInt(1), uint(f.pick(63)))
		v.Sub(v, big.NewInt(int64(f.pick(2))))
	default:
		v = new(big.Int).Rand(f.r, new(big.Int).Lsh(big.NewInt(1), 63))
	}
	bl := v.BitLen()
	var spelled string
	switch f.pick(4) {
	case 0:
		spelled = v.String() + "wb"
	case 1:
		spelled = v.String() + "WB"
	case 2:
		spelled = v.String() + "uwb"
	default:
		spelled = "0x" + v.Text(16) + "UWB"
	}
	unsigned := strings.Contains(strings.ToLower(spelled), "u")
	w := bl + 1
	if w < 2 {
		w = 2
	}
	t := fzBitInt(w, true)
	if unsigned {
		w = bl
		if w == 0 {
			w = 1
		}
		t = fzBitInt(w, false)
	}
	if w > 64 {
		return false
	}
	f.hashInt(fmt.Sprintf("_Generic(%s, %s: 1, default: 0)", spelled, t.cname), 1)
	f.hashV(spelled, fzVal{t: t, i: v})
	return true
}

func (f *fz5Fn) statement() {
	kinds := []struct {
		name string
		fn   func() bool
		w    int
	}{{"bin", f.kBin, 6}, {"conv", f.kConv, 6}, {"call", f.kCall, 3}, {"varargs", f.kVarargs, 2}, {"layout", f.kLayout, 2}, {"bitfield", f.kBitfield, 3}, {"atomic", f.kAtomic, 2}, {"generic", f.kGeneric, 2}, {"literal", f.kLiteral, 1}}
	total := 0
	for _, k := range kinds {
		total += k.w
	}
	x := f.pick(total)
	for _, k := range kinds {
		if x < k.w {
			if k.fn() {
				f.checks[k.name]++
			}
			return
		}
		x -= k.w
	}
}

func (f *fz5Fn) build(name string, n int) (string, int32) {
	f.body.Reset()
	f.h = 14695981039346656037
	fmt.Fprintf(&f.body, "int %s(void) {\n  unsigned long long h = 14695981039346656037ull;\n", name)
	for i := 0; i < n; i++ {
		f.statement()
	}
	f.body.WriteString("  return (int)(h ^ (h >> 32));\n}\n")
	return f.body.String(), int32(f.h ^ (f.h >> 32))
}

var fz5BitIntChecks = map[string]int{}

func fz5Keep(t *testing.T, src string) string {
	if dir := os.Getenv("NYANCC_FUZZ_KEEP"); dir != "" {
		p := filepath.Join(dir, strings.ReplaceAll(t.Name(), "/", "_")+".c")
		os.WriteFile(p, []byte(src), 0o644)
		return "program saved to " + p
	}
	return "program:\n" + src
}

func TestFuzzBitInt(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	n := fuzzCount(12)
	base := fuzzSeedBase()
	programs := 0
	for seed := int64(0); seed < int64(n); seed++ {
		seed := seed + base
		programs++
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			r := rand.New(rand.NewSource(seed + 5000))
			f := &fz5Fn{r: r, g: &fzGen{r: r}, checks: map[string]int{}}
			var funcs strings.Builder
			var names []string
			var want []int32
			nfn := 5
			if os.Getenv("NYANCC_FUZZ_ONE") != "" {
				nfn = 60
			}
			for i := 0; i < nfn; i++ {
				name := fmt.Sprintf("f%d", i)
				cnt := 8 + f.pick(8)
				if os.Getenv("NYANCC_FUZZ_ONE") != "" {
					cnt = 1
				}
				src, w := f.build(name, cnt)
				funcs.WriteString(src)
				names = append(names, name)
				want = append(want, w)
			}
			// helpers are emitted before the functions that use them
			source := fz5Prelude + f.prefix.String() + funcs.String()
			b := fuzzBatch{source: source, names: names}
			for k, v := range f.checks {
				fz5BitIntChecks[k] += v
			}
			res, err := fzxNyancc(b)
			if err != nil {
				t.Errorf("nyancc: %v\n%s", err, fz5Keep(t, source))
				return
			}
			for flavor, got := range res {
				for i := range want {
					if i < len(got) && got[i] != want[i] {
						t.Errorf("nyancc(%s) %s = %d, model %d\n%s", flavor, names[i], got[i], want[i], fz5Keep(t, source))
						return
					}
				}
			}
		})
	}
	t.Logf("%d _BitInt programs, checks %v", programs, fz5BitIntChecks)
}

// TestFuzzBitIntDiag checks constraint violations that must be diagnosed and a
// few forms that must be accepted.
func TestFuzzBitIntDiag(t *testing.T) {
	requireJITHost(t)
	n := fuzzCount(12)
	base := fuzzSeedBase()
	r := rand.New(rand.NewSource(base + 77))
	f := &fz5Fn{r: r, g: &fzGen{r: r}, checks: map[string]int{}}
	count := 0
	compile := func(src string) error {
		prog, err := CompileProgram([]TranslationUnit{{Source: src, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
		if err == nil {
			prog.Close()
		}
		return err
	}
	for i := 0; i < n*4; i++ {
		t1 := f.bitType(true)
		t2 := f.bitType(true)
		std := []string{"int", "long", "unsigned", "long long", "unsigned char"}[f.pick(5)]
		bad := []struct{ name, src string }{
			{"ckd result", fmt.Sprintf("#include <stdckdint.h>\nint f(void){ %s r; %s a = 1; return ckd_add(&r, (%s)1, (%s)1) + (int)a; }\n", t1.cname, t1.cname, std, std)},
			{"ckd op2", fmt.Sprintf("#include <stdckdint.h>\nint f(void){ %s r; %s a = 1; return ckd_mul(&r, a, (%s)1); }\n", std, t1.cname, std)},
			{"ckd op3", fmt.Sprintf("#include <stdckdint.h>\nint f(void){ %s r; %s a = 1; return ckd_sub(&r, (%s)1, a); }\n", std, t1.cname, std)},
			{"dup generic", fmt.Sprintf("int f(void){ return _Generic(0, %s: 1, %s: 2, default: 3); }\n", t1.cname, t1.cname)},
			{"dup generic signed", fmt.Sprintf("int f(void){ return _Generic(0, _BitInt(%d): 1, signed _BitInt(%d): 2, default: 3); }\n", 2+f.pick(60), 0)},
			{"width zero", "int f(void){ _BitInt(0) x = 0; return (int)x; }\n"},
			{"signed width one", "int f(void){ _BitInt(1) x = 0; return (int)x; }\n"},
			{"too wide", "int f(void){ _BitInt(65) x = 0; return (int)x; }\n"},
			{"unsigned width zero", "int f(void){ unsigned _BitInt(0) x = 0; return (int)x; }\n"},
			{"bitfield too wide", fmt.Sprintf("struct S { %s a : %d; };\nint f(void){ return 0; }\n", t2.cname, t2.bits+1)},
			{"enum underlying", fmt.Sprintf("enum E : %s { A };\nint f(void){ return A; }\n", t2.cname)},
			{"bit-precise char", "int f(void){ signed _BitInt(8) char x = 0; return 0; }\n"},
			{"short bitint", "int f(void){ short _BitInt(8) x = 0; return 0; }\n"},
			{"case range", "int f(void){ return (int)_Generic(1wb, _BitInt(3): 1); }\n"},
		}
		for _, c := range bad {
			if c.name == "dup generic signed" {
				w := 2 + f.pick(60)
				c.src = fmt.Sprintf("int f(void){ return _Generic(0, _BitInt(%d): 1, signed _BitInt(%d): 2, default: 3); }\n", w, w)
			}
			count++
			if err := compile(c.src); err == nil {
				t.Errorf("%s: no diagnostic for\n%s", c.name, c.src)
			}
		}
		good := []string{
			fmt.Sprintf("#include <stdckdint.h>\nint f(void){ %s r; return ckd_add(&r, (%s)1, (%s)1); }\n", std, std, std),
			fmt.Sprintf("int f(void){ _BitInt(%d) a = 1; unsigned _BitInt(%d) b = 1; return _Generic(a, _BitInt(%d): 1, default: 0) + _Generic(b, unsigned _BitInt(%d): 1, default: 0); }\n", 2+t1.bits%62, t2.bits, 2+t1.bits%62, t2.bits),
			fmt.Sprintf("struct S { %s a : %d; };\nint f(void){ return sizeof(struct S) > 0; }\n", t2.cname, t2.bits),
			"int f(void){ return (int)_Generic(1wb, _BitInt(2): 1, default: 0); }\n",
		}
		for _, src := range good {
			count++
			if err := compile(src); err != nil {
				t.Errorf("rejected valid program: %v\n%s", err, src)
			}
		}
	}
	t.Logf("%d _BitInt diagnostic programs", count)
}

// ---- printf/scanf %wN against gcc ----

func (f *fz5Fn) printfFunc(name string) (gsrc, jsrc string) {
	var gb, jb strings.Builder
	for _, b := range []*strings.Builder{&gb, &jb} {
		fmt.Fprintf(b, "int %s(void) {\n  char buf[600]; unsigned long long h = 14695981039346656037ull; int n;\n", name)
	}
	for k := 0; k < 3+f.pick(4); k++ {
		var fm strings.Builder
		var gargs, jargs []string
		for j := 0; j < 1+f.pick(3); j++ {
			fm.WriteString([]string{"", "<", " [", "|"}[f.pick(4)])
			fm.WriteString("%")
			for _, fl := range "-+ 0#" {
				if f.pick(4) == 0 {
					fm.WriteRune(fl)
				}
			}
			if f.pick(2) == 0 {
				fmt.Fprintf(&fm, "%d", 1+f.pick(24))
			}
			if f.pick(3) == 0 {
				fmt.Fprintf(&fm, ".%d", f.pick(12))
			}
			w := []int{8, 16, 32, 64}[f.pick(4)]
			fast := f.pick(4) == 0
			conv := "diuoxXbB"[f.pick(8)]
			if fast {
				fmt.Fprintf(&fm, "wf%d%c", w, conv)
			} else {
				fmt.Fprintf(&fm, "w%d%c", w, conv)
			}
			signed := conv == 'd' || conv == 'i'
			ty := fzBitInt(w, signed)
			v := f.val(ty)
			if f.pick(3) == 0 {
				v = fzVal{t: ty, i: fzWrap(big.NewInt(int64(f.pick(300)-100)), ty)}
			}
			// gcc: the matching stdint type
			var st fzType
			switch {
			case w == 8 && signed:
				st = fzSChar
			case w == 8:
				st = fzUChar
			case w == 16 && signed:
				st = fzShort
			case w == 16:
				st = fzUShort
			case w == 32 && signed:
				st = fzInt
			case w == 32:
				st = fzUInt
			case signed:
				st = fzLL
			default:
				st = fzULL
			}
			if fast {
				// fastest types: pass the value as the type the library reads,
				// which glibc takes from <stdint.h>
				ft := map[int]string{8: "int_fast8_t", 16: "int_fast16_t", 32: "int_fast32_t", 64: "int_fast64_t"}[w]
				if !signed {
					ft = "u" + ft
				}
				gargs = append(gargs, fmt.Sprintf("(%s)%s", ft, fz5Lit(fzVal{t: st, i: v.i})))
				jargs = append(jargs, fmt.Sprintf("(%s)%s", ft, fz5Lit(v)))
				continue
			}
			gargs = append(gargs, fz5Lit(fzVal{t: st, i: v.i}))
			jargs = append(jargs, fmt.Sprintf("(%s)%s", ty.cname, fz5Lit(v)))
		}
		for i, b := range []*strings.Builder{&gb, &jb} {
			args := gargs
			if i == 1 {
				args = jargs
			}
			fmt.Fprintf(b, "  n = snprintf(buf, sizeof buf, \"%s\", %s);\n  h = h * 1099511628211ull + (unsigned long long)n;\n  for (int i = 0; buf[i]; i++) h = h * 1099511628211ull + (unsigned char)buf[i];\n", fm.String(), strings.Join(args, ", "))
		}
	}
	// a printed value read back with the matching scanf conversion
	{
		w := []int{8, 16, 32, 64}[f.pick(4)]
		conv := "dxuob"[f.pick(5)]
		signed := conv == 'd'
		ty := fzBitInt(w, signed)
		v := f.val(ty)
		sty := map[int]string{8: "int8_t", 16: "int16_t", 32: "int32_t", 64: "int64_t"}[w]
		if !signed {
			sty = "u" + sty
		}
		for i, b := range []*strings.Builder{&gb, &jb} {
			lit := fz5Lit(v)
			if i == 0 {
				lit = fz5Lit(fzVal{t: map[int]fzType{8: fzSChar, 16: fzShort, 32: fzInt, 64: fzLL}[w], i: v.i})
				if !signed {
					lit = fz5Lit(fzVal{t: map[int]fzType{8: fzUChar, 16: fzUShort, 32: fzUInt, 64: fzULL}[w], i: v.i})
				}
			}
			fmt.Fprintf(b, "  { %s y = 0; snprintf(buf, sizeof buf, \"%%w%d%c\", (%s)%s);\n    n = sscanf(buf, \"%%w%d%c\", &y); h = h * 1099511628211ull + (unsigned long long)n + (unsigned long long)y; }\n", sty, w, conv, sty, lit, w, conv)
		}
	}
	for _, b := range []*strings.Builder{&gb, &jb} {
		b.WriteString("  return (int)(h ^ (h >> 32));\n}\n")
	}
	return gb.String(), jb.String()
}

func TestFuzzBitIntPrintf(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	if gccErr != nil {
		t.Skip("no gcc")
	}
	n := fuzzCount(6)
	base := fuzzSeedBase()
	st := &fzxStats{}
	defer func() { st.report(t, "bitint-printf") }()
	defer func() { fzxNyanccOverride = "" }()
	for seed := int64(0); seed < int64(n); seed++ {
		seed := seed + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			r := rand.New(rand.NewSource(seed + 9000))
			f := &fz5Fn{r: r, g: &fzGen{r: r}, checks: map[string]int{}}
			var gs, js strings.Builder
			pre := "#include <stdio.h>\n#include <stdint.h>\n"
			gs.WriteString(pre)
			js.WriteString(pre)
			var names []string
			for i := 0; i < 4; i++ {
				name := fmt.Sprintf("f%d", i)
				g, j := f.printfFunc(name)
				gs.WriteString(g)
				js.WriteString(j)
				names = append(names, name)
			}
			fzxNyanccOverride = js.String()
			fzxCompare(t, st, fuzzBatch{source: gs.String(), names: names}, "")
			fzxNyanccOverride = ""
		})
	}
}
