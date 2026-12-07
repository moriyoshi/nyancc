package nyancc

// _Atomic and thread_local fuzzer (single thread): every atomic operation of
// <stdatomic.h> and the operator forms on integers, bool, floating types,
// pointers and records (including 16-byte records, which need a lock or
// libatomic), with all memory orders, plus thread-local objects of every
// storage form. gcc 13 (-latomic) is the oracle.

import (
	"fmt"
	"math/rand"
	"runtime"
	"strings"
	"testing"
)

type faKind int

const (
	faInt faKind = iota
	faBool
	faFloat
	faPtr
	faRec
	faFlag
)

type faVar struct {
	name  string
	kind  faKind
	ctype string // element type (int types, floating) or record tag
	uns   bool
	idx   int // pointer index model
	decl  string
	fl    int // 1 float 2 double 3 long double (floating)
}

var faIntTypes = []struct {
	c   string
	uns bool
}{{"signed char", false}, {"unsigned char", true}, {"short", false}, {"unsigned short", true}, {"int", false}, {"unsigned", true}, {"long", false}, {"unsigned long", true}, {"long long", false}, {"unsigned long long", true}, {"size_t", true}, {"intptr_t", false}, {"uint_least16_t", true}}

type faGen struct {
	r     *rand.Rand
	uid   int
	vars  []*faVar
	out   strings.Builder
	order bool
	tl    int
}

func (g *faGen) pick(a ...string) string { return a[g.r.Intn(len(a))] }

func (g *faGen) lit(v *faVar) string {
	switch v.kind {
	case faBool:
		return fmt.Sprint(g.r.Intn(2))
	case faFloat:
		return fmt.Sprintf("(%s)%d.%d", v.ctype, g.r.Intn(1000), g.r.Intn(4)*25)
	}
	return fmt.Sprintf("(%s)%dul", v.ctype, g.r.Int63n(1<<40))
}

func (g *faGen) recLit(v *faVar) string {
	switch v.ctype {
	case "struct R2":
		return fmt.Sprintf("((struct R2){%d, %d})", g.r.Intn(100), g.r.Intn(100))
	case "struct R3":
		return fmt.Sprintf("((struct R3){%d, %d, %d})", g.r.Intn(100), g.r.Intn(100), g.r.Intn(100))
	case "struct R16":
		return fmt.Sprintf("((struct R16){%dl, %dl})", g.r.Intn(100), g.r.Intn(100))
	case "struct RC":
		return fmt.Sprintf("((struct RC){{%d, %d, %d}})", g.r.Intn(100), g.r.Intn(100), g.r.Intn(100))
	}
	return fmt.Sprintf("((struct RF){%d.5f, %d.25f})", g.r.Intn(100), g.r.Intn(100))
}

func (g *faGen) hash(v *faVar, e string) string {
	switch v.kind {
	case faFloat:
		return fmt.Sprintf("h = h * 31ul + fh((double)(%s));\n", e)
	case faRec:
		return fmt.Sprintf("{ %s t = %s; %s }\n", v.ctype, e, fold(v.ctype, "t"))
	case faPtr:
		return fmt.Sprintf("{ int *t = %s; h = h * 31ul + (unsigned long)(t - parr) + (unsigned long)*t; }\n", e)
	}
	return fmt.Sprintf("h = h * 31ul + (unsigned long)(%s);\n", e)
}

func fold(ct, e string) string {
	switch ct {
	case "struct R2":
		return fmt.Sprintf("h = h * 31ul + (unsigned long)%s.a; h = h * 31ul + (unsigned long)%s.b;", e, e)
	case "struct R3":
		return fmt.Sprintf("h = h * 31ul + (unsigned long)%s.a; h = h * 31ul + (unsigned long)%s.b; h = h * 31ul + (unsigned long)%s.c;", e, e, e)
	case "struct R16":
		return fmt.Sprintf("h = h * 31ul + (unsigned long)%s.a; h = h * 31ul + (unsigned long)%s.b;", e, e)
	case "struct RC":
		return fmt.Sprintf("h = h * 31ul + (unsigned long)%s.c[0]; h = h * 31ul + (unsigned long)%s.c[1]; h = h * 31ul + (unsigned long)%s.c[2];", e, e, e)
	}
	return fmt.Sprintf("h = h * 31ul + fh(%s.x); h = h * 31ul + fh(%s.y);", e, e)
}

const faPrelude = `#include <stdatomic.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
struct R2 { int a, b; };
struct R3 { int a, b, c; };
struct R16 { long a, b; };
struct RC { char c[3]; };
struct RF { float x, y; };
static unsigned long fh(double x) { x *= 8; return x < 1e15 && x > -1e15 ? (unsigned long)(long)x : 7ul; }
static int parr[16] = {1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16};
`

func (g *faGen) newVar(global bool) *faVar {
	g.uid++
	v := &faVar{name: fmt.Sprintf("a%d", g.uid)}
	spell := func(t string) string {
		if g.r.Intn(2) == 0 {
			return "_Atomic(" + t + ")"
		}
		return "_Atomic " + t
	}
	switch g.r.Intn(12) {
	case 0:
		v.kind, v.ctype = faBool, "bool"
	case 1, 2:
		v.kind, v.fl = faFloat, 1+g.r.Intn(3)
		v.ctype = []string{"", "float", "double", "long double"}[v.fl]
	case 3:
		v.kind, v.ctype = faPtr, "int *"
	case 4, 5:
		v.kind, v.ctype = faRec, []string{"struct R2", "struct R3", "struct R16", "struct RC", "struct RF"}[g.r.Intn(5)]
	case 6:
		v.kind, v.ctype = faFlag, "atomic_flag"
	default:
		it := faIntTypes[g.r.Intn(len(faIntTypes))]
		v.kind, v.ctype, v.uns = faInt, it.c, it.uns
	}
	switch v.kind {
	case faFlag:
		v.decl = fmt.Sprintf("atomic_flag %s = ATOMIC_FLAG_INIT;", v.name)
	case faPtr:
		v.idx = 4
		v.decl = fmt.Sprintf("_Atomic(int *) %s = &parr[4];", v.name)
	case faRec:
		v.decl = fmt.Sprintf("%s %s = %s;", spell(v.ctype), v.name, g.recLit(v))
	default:
		v.decl = fmt.Sprintf("%s %s = %s;", spell(v.ctype), v.name, g.lit(v))
	}
	if g.r.Intn(8) == 0 && v.kind != faFlag {
		v.decl = strings.Replace(v.decl, v.name+" =", "volatile "+v.name+" =", 1)
		_ = v
	}
	return v
}

func (g *faGen) mo(kinds ...string) string {
	return g.pick(kinds...)
}

func (g *faGen) opsFor(v *faVar) string {
	n := v.name
	ldo := func() string {
		if g.r.Intn(2) == 0 {
			return fmt.Sprintf("atomic_load(&%s)", n)
		}
		return fmt.Sprintf("atomic_load_explicit(&%s, %s)", n, g.mo("memory_order_relaxed", "memory_order_acquire", "memory_order_seq_cst", "memory_order_consume"))
	}
	stm := func(val string) string {
		if g.r.Intn(2) == 0 {
			return fmt.Sprintf("atomic_store(&%s, %s);", n, val)
		}
		return fmt.Sprintf("atomic_store_explicit(&%s, %s, %s);", n, val, g.mo("memory_order_relaxed", "memory_order_release", "memory_order_seq_cst"))
	}
	rmwo := func() string {
		return g.mo("memory_order_relaxed", "memory_order_acquire", "memory_order_release", "memory_order_acq_rel", "memory_order_seq_cst")
	}
	switch v.kind {
	case faFlag:
		switch g.r.Intn(3) {
		case 0:
			return g.hash(&faVar{}, fmt.Sprintf("atomic_flag_test_and_set(&%s)", n))
		case 1:
			return fmt.Sprintf("atomic_flag_clear(&%s);\n", n)
		default:
			return g.hash(&faVar{}, fmt.Sprintf("atomic_flag_test_and_set_explicit(&%s, %s)", n, rmwo()))
		}
	case faPtr:
		switch g.r.Intn(8) {
		case 0:
			return g.hash(v, ldo())
		case 1:
			k := g.r.Intn(16)
			v.idx = k
			return stm(fmt.Sprintf("&parr[%d]", k))
		case 2:
			k := g.r.Intn(16)
			s := g.hash(v, fmt.Sprintf("atomic_exchange(&%s, &parr[%d])", n, k))
			v.idx = k
			return s
		case 3:
			if v.idx < 15 {
				v.idx++
				return g.hash(v, fmt.Sprintf("%s += 1", n))
			}
			v.idx--
			return g.hash(v, fmt.Sprintf("%s -= 1", n))
		case 4:
			if v.idx > 0 {
				v.idx--
				return g.hash(v, fmt.Sprintf("%s -= 1", n))
			}
			v.idx++
			return g.hash(v, fmt.Sprintf("%s += 1", n))
		case 5:
			if v.idx < 15 {
				v.idx++
				return g.hash(v, fmt.Sprintf("++%s", n))
			}
			v.idx--
			return g.hash(v, fmt.Sprintf("%s--", n))
		case 6:
			k, e := g.r.Intn(16), g.r.Intn(16)
			if g.r.Intn(2) == 0 {
				e = v.idx
			}
			if e == v.idx {
				v.idx = k
			}
			return fmt.Sprintf("{ int *e = &parr[%d]; _Bool ok = atomic_compare_exchange_strong(&%s, &e, &parr[%d]); h = h * 31ul + ok + (unsigned long)(e - parr); }\n", e, n, k)
		default:
			return g.hash(v, ldo())
		}
	case faRec:
		switch g.r.Intn(5) {
		case 0:
			return g.hash(v, ldo())
		case 1:
			return stm(g.recLit(v))
		case 2:
			return g.hash(v, fmt.Sprintf("atomic_exchange(&%s, %s)", n, g.recLit(v)))
		case 3:
			return fmt.Sprintf("{ %s e = atomic_load(&%s); _Bool ok = atomic_compare_exchange_strong(&%s, &e, %s); h = h * 31ul + ok; %s }\n", v.ctype, n, n, g.recLit(v), fold(v.ctype, "e"))
		default:
			return fmt.Sprintf("{ %s e = %s; _Bool ok = atomic_compare_exchange_strong_explicit(&%s, &e, %s, %s, %s); h = h * 31ul + ok; %s }\n", v.ctype, g.recLit(v), n, g.recLit(v), "memory_order_seq_cst", "memory_order_relaxed", fold(v.ctype, "e"))
		}
	case faBool:
		switch g.r.Intn(5) {
		case 0:
			return g.hash(v, ldo())
		case 1:
			return stm(g.lit(v))
		case 2:
			return g.hash(v, fmt.Sprintf("atomic_exchange(&%s, %s)", n, g.lit(v)))
		case 3:
			return fmt.Sprintf("{ bool e = %s; _Bool ok = atomic_compare_exchange_weak(&%s, &e, %s); h = h * 31ul + e; (void)ok; }\n", g.lit(v), n, g.lit(v))
		default:
			return g.hash(v, fmt.Sprintf("atomic_exchange(&%s, %s)", n, g.lit(v)))
		}
	case faFloat:
		switch g.r.Intn(8) {
		case 0:
			return g.hash(v, ldo())
		case 1:
			return stm(g.lit(v))
		case 2:
			return g.hash(v, fmt.Sprintf("atomic_exchange(&%s, %s)", n, g.lit(v)))
		case 3:
			return g.hash(v, fmt.Sprintf("%s %s= %s", n, g.pick("+", "-", "*"), g.lit(v))) + g.hash(v, ldo())
		case 4:
			return g.hash(v, fmt.Sprintf("%s%s", n, g.pick("++", "--")))
		case 5:
			s := fmt.Sprintf("{ %s e = %s; _Bool ok = atomic_compare_exchange_strong(&%s, &e, %s); h = h * 31ul + ok; %s }\n", v.ctype, ldo(), n, g.lit(v), g.hash(v, "e"))
			return faX87Padding(v, s)
		case 6:
			s := fmt.Sprintf("{ %s e = %s; while (!atomic_compare_exchange_weak(&%s, &e, e + %s)) {} }\n", v.ctype, ldo(), n, g.lit(v)) + g.hash(v, ldo())
			return faX87Padding(v, s)
		default:
			return g.hash(v, fmt.Sprintf("%s = %s", n, g.lit(v)))
		}
	}
	// integers
	ops := []string{"add", "sub", "or", "and", "xor"}
	switch g.r.Intn(14) {
	case 0:
		return g.hash(v, ldo())
	case 1:
		return stm(g.lit(v))
	case 2:
		return g.hash(v, fmt.Sprintf("atomic_exchange(&%s, %s)", n, g.lit(v)))
	case 3, 4, 5:
		op := ops[g.r.Intn(5)]
		if g.r.Intn(2) == 0 {
			return g.hash(v, fmt.Sprintf("atomic_fetch_%s(&%s, %s)", op, n, g.lit(v))) + g.hash(v, ldo())
		}
		return g.hash(v, fmt.Sprintf("atomic_fetch_%s_explicit(&%s, %s, %s)", op, n, g.lit(v), rmwo())) + g.hash(v, ldo())
	case 6:
		return fmt.Sprintf("{ %s e = %s; _Bool ok = atomic_compare_exchange_strong(&%s, &e, %s); h = h * 31ul + ok; h = h * 31ul + (unsigned long)e; }\n", v.ctype, g.pick(ldo(), g.lit(v)), n, g.lit(v))
	case 7:
		return fmt.Sprintf("{ %s e = %s; while (!atomic_compare_exchange_weak_explicit(&%s, &e, (%s)(e + %s), memory_order_acq_rel, memory_order_relaxed)) {} h = h * 31ul + (unsigned long)e; }\n", v.ctype, ldo(), n, v.ctype, g.lit(v))
	case 8:
		if v.uns {
			return g.hash(v, fmt.Sprintf("%s %s= %s", n, g.pick("+", "-", "*", "^", "|", "&"), g.lit(v))) + g.hash(v, ldo())
		}
		return g.hash(v, fmt.Sprintf("atomic_fetch_xor(&%s, %s)", n, g.lit(v)))
	case 9:
		if v.uns {
			return g.hash(v, fmt.Sprintf("%s%s", n, g.pick("++", "--"))) + g.hash(v, fmt.Sprintf("%s%s", g.pick("++", "--"), n))
		}
		return g.hash(v, fmt.Sprintf("atomic_fetch_sub(&%s, %s)", n, g.lit(v)))
	case 10:
		return g.pick("atomic_thread_fence(memory_order_seq_cst);\n", "atomic_signal_fence(memory_order_acq_rel);\n", "atomic_thread_fence(memory_order_acquire);\n") + g.hash(v, fmt.Sprintf("kill_dependency(%s)", ldo()))
	case 11:
		return g.hash(v, fmt.Sprintf("%s = %s", n, g.lit(v)))
	case 12:
		return g.hash(v, fmt.Sprintf("(%s)(%s + %s)", v.ctype, n, g.lit(v)))
	default:
		return g.hash(v, fmt.Sprintf("atomic_load(&%s) > %s", n, g.lit(v)))
	}
}

func (g *faGen) genFunc(name string) string {
	g.vars = nil
	var decls, body strings.Builder
	nv := 2 + g.r.Intn(5)
	for i := 0; i < nv; i++ {
		v := g.newVar(false)
		g.vars = append(g.vars, v)
		decls.WriteString("  " + v.decl + "\n")
	}
	// thread-local objects
	var tlGlobal strings.Builder
	ntl := 1 + g.r.Intn(4)
	var tlnames []string
	for i := 0; i < ntl; i++ {
		g.tl++
		tn := fmt.Sprintf("%s_tl%d", name, g.tl)
		spec := g.pick("thread_local", "_Thread_local", "static thread_local", "static _Thread_local")
		switch g.r.Intn(6) {
		case 0:
			fmt.Fprintf(&tlGlobal, "%s int %s = %d;\n", spec, tn, g.r.Intn(100))
			body.WriteString(fmt.Sprintf("  %s += %d; h = h * 31ul + %s;\n", tn, g.r.Intn(9), tn))
		case 1:
			fmt.Fprintf(&tlGlobal, "%s long %s[5] = {1, 2, 3};\n", spec, tn)
			body.WriteString(fmt.Sprintf("  for (int i = 0; i < 5; i++) { %s[i] += i * %d; h = h * 31ul + %s[i]; }\n", tn, g.r.Intn(9), tn))
		case 2:
			fmt.Fprintf(&tlGlobal, "%s struct R2 %s = {7, 9};\n", spec, tn)
			body.WriteString(fmt.Sprintf("  %s.a ^= %d; { struct R2 *p = &%s; p->b += p->a; h = h * 31ul + p->b + %s.a; }\n", tn, g.r.Intn(50), tn, tn))
		case 3:
			fmt.Fprintf(&tlGlobal, "%s int *%s = &parr[3];\n", spec, tn)
			body.WriteString(fmt.Sprintf("  *%s += 5; %s += 2; h = h * 31ul + *%s + (unsigned long)(%s - parr);\n", tn, tn, tn, tn))
		case 4:
			fmt.Fprintf(&tlGlobal, "%s _Atomic(int) %s = 3;\n", spec, tn)
			body.WriteString(fmt.Sprintf("  atomic_fetch_add(&%s, %d); h = h * 31ul + atomic_load(&%s);\n", tn, g.r.Intn(9), tn))
		default:
			body.WriteString(fmt.Sprintf("  { static thread_local unsigned %s = %du; %s = %s * 5u + %d; h = h * 31ul + %s; }\n", tn, g.r.Intn(50), tn, tn, g.r.Intn(9), tn))
		}
		tlnames = append(tlnames, tn)
	}
	// interleave atomic ops and tl code
	nops := 12 + g.r.Intn(18)
	var ops []string
	for i := 0; i < nops; i++ {
		v := g.vars[g.r.Intn(len(g.vars))]
		ops = append(ops, g.opsFor(v))
	}
	bl := strings.Split(strings.TrimRight(body.String(), "\n"), "\n")
	for _, l := range bl {
		p := g.r.Intn(len(ops) + 1)
		ops = append(ops[:p], append([]string{l + "\n"}, ops[p:]...)...)
	}
	var fn strings.Builder
	fn.WriteString(tlGlobal.String())
	fmt.Fprintf(&fn, "int %s(void) {\n  unsigned long h = %d;\n%s", name, g.r.Intn(100), decls.String())
	for _, o := range ops {
		fn.WriteString("  " + o)
	}
	for _, v := range g.vars {
		if v.kind == faFlag {
			continue
		}
		fn.WriteString("  " + g.hash(v, fmt.Sprintf("atomic_load(&%s)", v.name)))
	}
	fn.WriteString("  return (int)(h ^ (h >> 32));\n}\n")
	return fn.String()
}

func faProgram(seed int64) fuzzBatch {
	g := &faGen{r: rand.New(rand.NewSource(seed))}
	var b strings.Builder
	b.WriteString(faPrelude)
	names := fzxNames(6)
	for _, n := range names {
		b.WriteString(g.genFunc(n))
	}
	return fuzzBatch{source: b.String(), names: names}
}

func TestFuzzAtomicThreadLocal(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	n := fuzzCount(12)
	base := fuzzSeedBase()
	var st fzxStats
	for i := int64(0); i < int64(n); i++ {
		seed := i + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			fzxCompare(t, &st, faProgram(seed), "", "-latomic")
		})
	}
	st.report(t, "atomic")
}

// faX87Padding drops compare-exchange on an x86 `long double` from the program.
// The object has six padding bytes and gcc 13 compares them (and so fails
// whenever they differ from the expected value's), while nyancc compares the
// value; N3220 7.17.7.4 leaves padding unspecified. The statement is replaced
// after generation so the random stream, and the program text elsewhere, stays
// the same on every target.
func faX87Padding(v *faVar, stmt string) string {
	if runtime.GOARCH == "amd64" && v.ctype == "long double" {
		return ";\n"
	}
	return stmt
}
