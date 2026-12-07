package nyancc

// Round 5 fuzzer for _Generic. Valid programs pick a controlling expression
// whose type the generator knows (variables with every qualifier combination,
// address-of, arrays and functions that decay, arithmetic, literals, strings,
// compound literals, enum constants and objects, nullptr) and a random
// association list written with random spellings of the types; the selected
// association (and the size and type of the selected expression) is compared
// with gcc. A second family compares accept/reject with gcc for lists that
// contain duplicates (including different spellings of one type), missing or
// repeated default, incomplete, function, void and variably modified types.

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

type fgBase struct {
	key    string
	spells []string
	cplx   bool
	typ    fzType // for the arithmetic model; zero value for non-modelled
	model  bool
}

var fgBases = []fgBase{
	{key: "char", spells: []string{"char"}},
	{key: "schar", spells: []string{"signed char", "char signed"}},
	{key: "uchar", spells: []string{"unsigned char", "char unsigned", "uchar_t"}},
	{key: "short", spells: []string{"short", "short int", "signed short", "signed short int", "short signed", "sshort_t"}},
	{key: "ushort", spells: []string{"unsigned short", "unsigned short int", "short unsigned", "ushort_t"}},
	{key: "int", spells: []string{"int", "signed", "signed int", "int signed", "sint_t"}},
	{key: "uint", spells: []string{"unsigned", "unsigned int", "int unsigned", "uint_t"}},
	{key: "long", spells: []string{"long", "long int", "signed long", "long signed int", "slong_t", "ptrdiff_t"}},
	{key: "ulong", spells: []string{"unsigned long", "long unsigned", "unsigned long int", "ulong_t", "size_t"}},
	{key: "ll", spells: []string{"long long", "long long int", "signed long long", "sll_t"}},
	{key: "ull", spells: []string{"unsigned long long", "long long unsigned", "ull_t"}},
	{key: "float", spells: []string{"float", "float_t2"}},
	{key: "double", spells: []string{"double", "double_t2"}},
	{key: "ldouble", spells: []string{"long double", "ld_t"}},
	{key: "bool", spells: []string{"bool", "_Bool", "bool_t"}},
	{key: "cfloat", spells: []string{"float _Complex", "_Complex float", "cfloat_t"}, cplx: true},
	{key: "cdouble", spells: []string{"double _Complex", "_Complex double", "cdouble_t"}, cplx: true},
	{key: "cldouble", spells: []string{"long double _Complex", "_Complex long double", "cldouble_t"}, cplx: true},
}

var fgModelType = map[string]fzType{"char": fzChar, "schar": fzSChar, "uchar": fzUChar, "short": fzShort, "ushort": fzUShort, "int": fzInt, "uint": fzUInt, "long": fzLong, "ulong": fzULong, "ll": fzLL, "ull": fzULL, "float": fzFloat, "double": fzDouble, "bool": fzBool}

var fgKeyOfType = func() map[string]string {
	m := map[string]string{}
	for k, t := range fgModelType {
		m[t.name] = k
	}
	return m
}()

const fgPrelude = `#include <stddef.h>
#include <uchar.h>
#include <stdbool.h>
typedef signed char schar_t; typedef unsigned char uchar_t; typedef short sshort_t; typedef unsigned short ushort_t;
typedef int sint_t; typedef unsigned uint_t; typedef long slong_t; typedef unsigned long ulong_t;
typedef long long sll_t; typedef unsigned long long ull_t;
typedef float float_t2; typedef double double_t2; typedef long double ld_t; typedef bool bool_t;
typedef float _Complex cfloat_t; typedef double _Complex cdouble_t; typedef long double _Complex cldouble_t;
struct S { int m; double d; };
union U { int i; float f; };
enum ES : short { ES_A, ES_B };
enum EU : unsigned char { EU_A, EU_B };
static int fn(int x) { return x; }
static int fn0(void) { return 0; }
static int cnt;
static int poison(void) { cnt++; return 1; }
`

// fgType is a type known to the generator: a canonical key plus a way to spell
// it.
type fgType struct {
	key string
	// spell returns a random spelling usable in an association
	spell func(r *rand.Rand) string
}

func fgSpellBase(b fgBase) func(r *rand.Rand) string {
	return func(r *rand.Rand) string { return b.spells[r.Intn(len(b.spells))] }
}

type fgGen struct {
	r       *rand.Rand
	decls   strings.Builder
	nvars   int
	extras  []fgType
	noConst bool
}

func (g *fgGen) pick(n int) int { return g.r.Intn(n) }

func init() {
	if wcharKey == "" {
		wcharKey = "int"
	}
}

func fgBaseByKey(k string) fgBase {
	for _, b := range fgBases {
		if b.key == k {
			return b
		}
	}
	panic("base " + k)
}

func fgQualSpell(q int, name string) string {
	var p []string
	if q&1 != 0 {
		p = append(p, "const")
	}
	if q&2 != 0 {
		p = append(p, "volatile")
	}
	p = append(p, name)
	return strings.Join(p, " ")
}

// ptrTo returns the type "pointer to q base".
func (g *fgGen) ptrTo(base string, q int) fgType {
	b := fgBaseByKey(base)
	return fgType{key: fmt.Sprintf("p%d:%s", q, base), spell: func(r *rand.Rand) string {
		return fgQualSpell(q, fgSpellBase(b)(r)) + " *"
	}}
}

func (g *fgGen) baseType(k string) fgType {
	b := fgBaseByKey(k)
	return fgType{key: k, spell: fgSpellBase(b)}
}

// ctl returns a controlling expression, its type and the spelling of an
// equivalent type-name for typeof.
func (g *fgGen) ctl() (string, fgType) {
	b := fgBases[g.pick(len(fgBases))]
	q := g.pick(4)
	atomic := !b.cplx && g.pick(4) == 0
	g.nvars++
	name := fmt.Sprintf("v%d", g.nvars)
	if atomic {
		q = 0
	}
	spell := fgQualSpell(q, b.spells[g.pick(len(b.spells))])
	if atomic {
		spell = fmt.Sprintf("_Atomic %s", spell)
	}
	switch g.pick(22) {
	case 0, 1, 2:
		fmt.Fprintf(&g.decls, "static %s %s;\n", spell, name)
		return name, g.baseType(b.key)
	case 3:
		fmt.Fprintf(&g.decls, "static %s %s;\n", spell, name)
		if atomic {
			return "&" + name, fgType{key: "pa:" + b.key, spell: func(r *rand.Rand) string { return "_Atomic(" + fgQualSpell(q, fgSpellBase(b)(r)) + ") *" }}
		}
		return "&" + name, g.ptrTo(b.key, q)
	case 4:
		fmt.Fprintf(&g.decls, "static %s %s[3];\n", fgQualSpell(q, b.spells[0]), name)
		return name, g.ptrTo(b.key, q)
	case 5:
		fmt.Fprintf(&g.decls, "static %s %s[3];\n", fgQualSpell(q, b.spells[0]), name)
		return "&" + name, fgType{key: fmt.Sprintf("pa3:%d:%s", q, b.key), spell: func(r *rand.Rand) string {
			return fgQualSpell(q, fgSpellBase(b)(r)) + " (*)[3]"
		}}
	case 6:
		fmt.Fprintf(&g.decls, "static %s %s[3];\n", fgQualSpell(q, b.spells[0]), name)
		// the element of a qualified array: an lvalue of qualified type
		return name + "[1]", g.baseType(b.key)
	case 7:
		fmt.Fprintf(&g.decls, "static %s *%s = 0;\n", fgQualSpell(q, b.spells[0]), name)
		return "*" + name, g.baseType(b.key)
	case 8:
		return "&fn", fgType{key: "fnp", spell: func(r *rand.Rand) string {
			return []string{"int (*)(int)", "int (*)(int x)", "sint_t (*)(sint_t)"}[r.Intn(3)]
		}}
	case 9:
		return []string{"fn", "*fn", "**fn"}[g.pick(3)], fgType{key: "fnp", spell: func(r *rand.Rand) string { return "int (*)(int)" }}
	case 10:
		return "fn0", fgType{key: "fnp0", spell: func(r *rand.Rand) string { return []string{"int (*)(void)", "int (*)()"}[r.Intn(2)] }}
	case 11:
		lits := []struct {
			s string
			k string
		}{{"1", "int"}, {"1u", "uint"}, {"1l", "long"}, {"1ul", "ulong"}, {"1ll", "ll"}, {"1ull", "ull"}, {"1.0f", "float"}, {"1.0", "double"}, {"1.0L", "ldouble"},
			{"'a'", "int"}, {"u8'a'", "uchar"}, {"u'a'", "ushort"}, {"U'a'", "uint"}, {"L'a'", wcharKey}, {"0x7fffffff", "int"}, {"2147483648", "long"}, {"0xffffffff", "uint"},
			{"4294967296", "long"}, {"0b101", "int"}, {"1'000", "int"}, {"true", "bool"}, {"(1 < 2)", "int"}, {"sizeof(int)", "ulong"}, {"alignof(double)", "ulong"},
			{"9223372036854775807", "long"}, {"0x8000000000000000", "ulong"}, {"1.5e3", "double"}, {"0x1p3", "double"}, {"1e1f", "float"}}
		l := lits[g.pick(len(lits))]
		return l.s, g.baseType(l.k)
	case 12:
		strs := []struct {
			s string
			k fgType
		}{{`"abc"`, g.ptrTo("char", 0)}, {`u"ab"`, g.ptrTo("ushort", 0)}, {`U"ab"`, g.ptrTo("uint", 0)}, {`L"ab"`, g.ptrTo(wcharKey, 0)}, {`u8"ab"`, g.ptrTo("uchar", 0)}}
		x := strs[g.pick(len(strs))]
		return x.s, x.k
	case 13:
		return "nullptr", fgType{key: "nullptr_t", spell: func(r *rand.Rand) string { return "nullptr_t" }}
	case 14:
		fmt.Fprintf(&g.decls, "static struct S %s;\n", name)
		return name, fgType{key: "S", spell: func(r *rand.Rand) string { return "struct S" }}
	case 15:
		fmt.Fprintf(&g.decls, "static union U %s;\n", name)
		return "&" + name, fgType{key: "pU", spell: func(r *rand.Rand) string { return "union U *" }}
	case 16:
		fmt.Fprintf(&g.decls, "static enum ES %s;\n", name)
		return name, fgType{key: "short", spell: func(r *rand.Rand) string { return []string{"short", "enum ES"}[r.Intn(2)] }}
	case 17:
		fmt.Fprintf(&g.decls, "static const enum EU %s = EU_B;\n", name)
		return name, fgType{key: "uchar", spell: func(r *rand.Rand) string { return []string{"unsigned char", "enum EU"}[r.Intn(2)] }}
	case 18:
		return "(const volatile int)3", g.baseType("int")
	case 19:
		fmt.Fprintf(&g.decls, "static const void *%s;\n", name)
		return name, fgType{key: "cvoidp", spell: func(r *rand.Rand) string { return "const void *" }}
	case 20:
		return "ES_A", fgType{key: "short", spell: func(r *rand.Rand) string { return []string{"short", "enum ES"}[r.Intn(2)] }}
	}
	// arithmetic of two modelled types
	t1, t2 := fgModelKeys[g.pick(len(fgModelKeys))], fgModelKeys[g.pick(len(fgModelKeys))]
	n1, n2 := g.newVar(t1), g.newVar(t2)
	a, c := fgModelType[t1], fgModelType[t2]
	switch g.pick(8) {
	case 0:
		return fmt.Sprintf("(%s + %s)", n1, n2), g.baseType(fgKeyOfType[fzUAC(a, c).name])
	case 1:
		return fmt.Sprintf("(%s * %s)", n1, n2), g.baseType(fgKeyOfType[fzUAC(a, c).name])
	case 2:
		return fmt.Sprintf("(%s < %s)", n1, n2), g.baseType("int")
	case 3:
		return fmt.Sprintf("(%s ? %s : %s)", n1, n1, n2), g.baseType(fgKeyOfType[fzUAC(a, c).name])
	case 4:
		g.noConst = true
		return fmt.Sprintf("(%s, %s)", n1, n2), g.baseType(fgKeyOfType[c.name])
	case 5:
		return fmt.Sprintf("(-%s)", n1), g.baseType(fgKeyOfType[fzPromote(a).name])
	case 6:
		return fmt.Sprintf("(%s %s %s)", n1, "&&", n2), g.baseType("int")
	}
	return fmt.Sprintf("((%s)%s)", fgBaseByKey(t2).spells[0], n1), g.baseType(t2)
}

// wcharKey is the key of wchar_t: unsigned int on aarch64, int on amd64.
var wcharKey = map[string]string{"arm64": "uint"}[runtime.GOARCH]

var fgModelKeys = []string{"char", "schar", "uchar", "short", "ushort", "int", "uint", "long", "ulong", "ll", "ull", "float", "double", "bool"}

func (g *fgGen) newVar(k string) string {
	g.nvars++
	name := fmt.Sprintf("v%d", g.nvars)
	fmt.Fprintf(&g.decls, "static %s %s;\n", fgBaseByKey(k).spells[0], name)
	return name
}

// poolTypes is the pool of types drawn into association lists.
func (g *fgGen) pool() []fgType {
	var ts []fgType
	for _, b := range fgBases {
		ts = append(ts, g.baseType(b.key))
		ts = append(ts, g.ptrTo(b.key, 0), g.ptrTo(b.key, 1), g.ptrTo(b.key, 3))
	}
	ts = append(ts,
		fgType{key: "fnp", spell: func(r *rand.Rand) string { return "int (*)(int)" }},
		fgType{key: "fnp0", spell: func(r *rand.Rand) string { return "int (*)(void)" }},
		fgType{key: "S", spell: func(r *rand.Rand) string { return "struct S" }},
		fgType{key: "U", spell: func(r *rand.Rand) string { return "union U" }},
		fgType{key: "pU", spell: func(r *rand.Rand) string { return "union U *" }},
		fgType{key: "nullptr_t", spell: func(r *rand.Rand) string { return "nullptr_t" }},
		fgType{key: "voidp", spell: func(r *rand.Rand) string { return "void *" }},
		fgType{key: "cvoidp", spell: func(r *rand.Rand) string { return "const void *" }},
		fgType{key: "arr3", spell: func(r *rand.Rand) string { return "int[3]" }},
		fgType{key: "arr4", spell: func(r *rand.Rand) string { return "int[4]" }},
		fgType{key: "constint", spell: func(r *rand.Rand) string { return "const int" }},
		fgType{key: "p0:int", spell: func(r *rand.Rand) string { return "int *" }},
		fgType{key: "cintc", spell: func(r *rand.Rand) string { return "int *const" }},
		fgType{key: "atomicint", spell: func(r *rand.Rand) string { return "_Atomic(int)" }},
		fgType{key: "pa3:0:int", spell: func(r *rand.Rand) string { return "int (*)[3]" }},
		fgType{key: "pa3:1:int", spell: func(r *rand.Rand) string { return "const int (*)[3]" }},
	)
	return ts
}

// selection returns a generic selection and the index of the selected
// association (99 for default). constOK is false when the controlling
// operand contains a comma operator, which a constant expression forbids.
func (g *fgGen) selection(depth int) (text string, want int, constOK bool, ok bool) {
	g.noConst = false
	ctl, ct := g.ctl()
	constOK = !g.noConst
	pool := g.pool()
	g.r.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	seen := map[string]bool{}
	var assoc []fgType
	n := 1 + g.pick(7)
	withTrue := g.pick(4) != 0
	seen[ct.key] = true
	if withTrue {
		assoc = append(assoc, ct)
	}
	for _, t := range pool {
		if len(assoc) >= n {
			break
		}
		if seen[t.key] {
			continue
		}
		seen[t.key] = true
		assoc = append(assoc, t)
	}
	g.r.Shuffle(len(assoc), func(i, j int) { assoc[i], assoc[j] = assoc[j], assoc[i] })
	hasDef := !withTrue || g.pick(3) == 0
	for i, t := range assoc {
		if t.key == ct.key && withTrue {
			want = i + 1
		}
	}
	if hasDef && want == 0 {
		want = 99
	}
	if want == 0 {
		return "", 0, false, false
	}
	var parts []string
	for i, t := range assoc {
		parts = append(parts, fmt.Sprintf("%s: %s", t.spell(g.r), g.arm(depth, i+1, want == i+1)))
	}
	if hasDef {
		at := g.pick(len(parts) + 1)
		d := "default: " + g.arm(depth, 99, want == 99)
		parts = append(parts[:at], append([]string{d}, parts[at:]...)...)
	}
	return fmt.Sprintf("_Generic(%s, %s)", ctl, strings.Join(parts, ", ")), want, constOK, true
}

// arm is the expression of an association. An association that is not
// selected must not be evaluated: it calls poison() or divides by zero.
func (g *fgGen) arm(depth, idx int, selected bool) string {
	if !selected {
		switch g.pick(4) {
		case 0:
			return fmt.Sprintf("(poison(), %d)", idx)
		case 1:
			return fmt.Sprintf("(%d / (cnt - cnt))", idx)
		case 2:
			return fmt.Sprintf("(*(int *)0 + %d)", idx)
		}
		return fmt.Sprint(idx)
	}
	if depth > 0 && g.pick(3) == 0 {
		if s, w, _, ok := g.selection(depth - 1); ok {
			return fmt.Sprintf("(%s + %d * 0 + %d)", s, w, idx-w)
		}
	}
	return fmt.Sprint(idx)
}

func TestFuzzGeneric(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	n := fuzzCount(12)
	base := fuzzSeedBase()
	st := &fzxStats{}
	count := 0
	for seed := int64(0); seed < int64(n); seed++ {
		seed := seed + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			g := &fgGen{r: rand.New(rand.NewSource(seed + 70000))}
			var fns strings.Builder
			var names []string
			var want []int32
			nfn, nst := 6, 8
			if os.Getenv("NYANCC_FUZZ_ONE") != "" {
				nfn, nst = 60, 1
			}
			for i := 0; i < nfn; i++ {
				name := fmt.Sprintf("f%d", i)
				fmt.Fprintf(&fns, "int %s(void) {\n  unsigned long long h = 1469598103934665603ull;\n", name)
				var expect uint64 = 1469598103934665603
				for k := 0; k < nst; k++ {
					s, w, constOK, ok := g.selection(1)
					if !ok {
						continue
					}
					count++
					// the selected expression's value, its size when it is an
					// array bound, and a constant-expression use
					fmt.Fprintf(&fns, "  h = h * 1099511628211ull + (unsigned long long)(%s);\n", s)
					expect = expect*1099511628211 + uint64(w)
					if constOK && g.pick(4) == 0 {
						fmt.Fprintf(&fns, "  { int a[%s]; h = h * 1099511628211ull + sizeof a; }\n", s)
						expect = expect*1099511628211 + uint64(w)*4
					}
					if constOK && g.pick(6) == 0 {
						fmt.Fprintf(&fns, "  switch (%d) { case %s: h += 1; break; default: break; }\n", w, s)
						expect += 1
					}
				}
				fmt.Fprintf(&fns, "  return (int)(h ^ (h >> 32)) + (cnt != 0 ? 1000 : 0);\n}\n")
				names = append(names, name)
				want = append(want, int32(expect^(expect>>32)))
			}
			src := fgPrelude + g.decls.String() + fns.String()
			b := fuzzBatch{source: src, names: names}
			// the model's expected side-effect count is zero: arms are not evaluated
			if gccErr == nil {
				got, err := runGccBatch(t, b)
				if err != nil {
					st.gccFaults++
					t.Logf("gcc fault (skipped): %.300v", err)
					return
				}
				for i := range want {
					if got[i] != want[i] {
						t.Errorf("MODEL vs gcc %s: model %d gcc %d\n%s", names[i], want[i], got[i], fz5Keep(t, src))
						return
					}
				}
			}
			st.programs++
			res, err := fzxNyancc(b)
			if err != nil {
				t.Errorf("nyancc: %v\n%s", err, fz5Keep(t, src))
				return
			}
			for flavor, got := range res {
				for i := range want {
					if i < len(got) && got[i] != want[i] {
						t.Errorf("nyancc(%s) %s = %d, want %d\n%s", flavor, names[i], got[i], want[i], fz5Keep(t, src))
						return
					}
				}
			}
		})
	}
	t.Logf("%d generic selections", count)
	st.report(t, "generic")
}

// ---- accept/reject agreement with gcc ----

var fgBadTypes = []string{"void", "int(void)", "int[]", "struct Inc", "int[n]", "int (*)[n]", "char[]", "_Atomic(int[3])"}

func fgCompileNyancc(src string) error {
	prog, err := CompileProgram([]TranslationUnit{{Source: src, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
	if err == nil {
		prog.Close()
	}
	return err
}

func fgCompileGcc(t *testing.T, src string) (bool, string) {
	dir := t.TempDir()
	p := dir + "/a.c"
	os.WriteFile(p, []byte(src), 0o644)
	o, err := exec.Command(gccPath, "-std=c2x", "-fsyntax-only", "-pedantic-errors", "-w", p).CombinedOutput()
	return err == nil, string(o)
}

func TestFuzzGenericDiag(t *testing.T) {
	requireJITHost(t)
	if gccErr != nil {
		t.Skip("no gcc")
	}
	n := fuzzCount(12)
	base := fuzzSeedBase()
	r := rand.New(rand.NewSource(base + 123))
	g := &fgGen{r: r}
	pool := g.pool()
	var progs int
	disagree := 0
	check := func(name, src string) {
		progs++
		gok, out := fgCompileGcc(t, src)
		jerr := fgCompileNyancc(src)
		if gok != (jerr == nil) {
			disagree++
			t.Errorf("%s: gcc accepts=%v, nyancc error=%v\n%s\ngcc: %.300s", name, gok, jerr, src, out)
		}
	}
	for i := 0; i < n*10; i++ {
		ctl, ct := g.ctl()
		var list []string
		kind := g.pick(9)
		spell := func(t fgType) string { return t.spell(r) }
		switch kind {
		case 0: // duplicate with different spellings of one type
			b := fgBases[g.pick(len(fgBases))]
			a1, a2 := b.spells[g.pick(len(b.spells))], b.spells[g.pick(len(b.spells))]
			list = []string{a1 + ": 1", a2 + ": 2", "default: 3"}
		case 1: // no match, no default
			t1 := pool[g.pick(len(pool))]
			list = []string{spell(t1) + ": 1"}
			if t1.key == ct.key {
				list = nil
			}
		case 2: // two defaults
			list = []string{"int: 1", "default: 2", "default: 3"}
		case 3: // a bad type name
			list = []string{fgBadTypes[g.pick(len(fgBadTypes))] + ": 1", "default: 2"}
		case 4: // qualified variants are different types
			list = []string{"const int: 1", "int: 2", "volatile int: 3", "const volatile int: 4", "_Atomic(int): 5", "default: 6"}
		case 5: // arrays of different sizes, compatible arrays
			sz := []string{"int[3]: 1", "int[4]: 2", "int[3]: 3"}
			list = []string{sz[g.pick(2)], sz[g.pick(3)], "default: 9"}
		case 6: // function pointer spellings
			fp := []string{"int (*)(int)", "int (*)(int x)", "int (*)(void)", "int (*)()", "int (*)(int, ...)", "void (*)(int)"}
			list = []string{fp[g.pick(len(fp))] + ": 1", fp[g.pick(len(fp))] + ": 2", "default: 3"}
		case 7: // typedef and typeof duplicates
			list = []string{"int: 1", []string{"sint_t", "typeof(int)", "typeof_unqual(const int)", "typeof(0)", "typeof(fn(1))"}[g.pick(5)] + ": 2", "default: 3"}
		default: // random list, maybe invalid
			k := 1 + g.pick(5)
			for j := 0; j < k; j++ {
				list = append(list, spell(pool[g.pick(len(pool))])+fmt.Sprintf(": %d", j+1))
			}
			if g.pick(2) == 0 {
				list = append(list, "default: 0")
			}
		}
		if list == nil {
			continue
		}
		src := fgPrelude + g.decls.String() + fmt.Sprintf("struct Inc;\nint f(int n) { return _Generic(%s, %s); }\n", ctl, strings.Join(list, ", "))
		check(fmt.Sprintf("kind%d", kind), src)
		g.decls.Reset()
	}
	// controlling operand forms
	forms := []string{"int", "(void)0", "int x", "struct S", "(int)", "int, int", "int : 1", "typeof(int)", ""}
	for _, f := range forms {
		src := fgPrelude + fmt.Sprintf("int f(void) { return _Generic(%s, int: 1, default: 2); }\n", f)
		check("control "+f, src)
	}
	t.Logf("%d generic accept/reject programs, %d disagreements", progs, disagree)
}
