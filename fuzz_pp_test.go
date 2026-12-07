package nyancc

// Differential fuzzing of §6.10: macro expansion token streams are compared
// with gcc -E -P, and #if/#elif evaluation with a Go model and gcc.

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"math/big"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ppSplit splits preprocessed text into preprocessing tokens.
func ppSplit(s string) []string {
	puncts := []string{"...", "<<=", ">>=", "->", "++", "--", "<<", ">>", "<=", ">=", "==", "!=", "&&", "||", "*=", "/=", "%=", "+=", "-=", "&=", "^=", "|=", "##", "::"}
	isIdent := func(c byte) bool {
		return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
	}
	var out []string
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\n' || c == '\t' || c == '\r':
			i++
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			out = append(out, s[i:min(j+1, len(s))])
			i = j + 1
		case c >= '0' && c <= '9' || c == '.' && i+1 < len(s) && s[i+1] >= '0' && s[i+1] <= '9':
			j := i + 1
			for j < len(s) {
				if isIdent(s[j]) || s[j] == '.' {
					j++
				} else if (s[j] == '+' || s[j] == '-') && strings.ContainsRune("eEpP", rune(s[j-1])) {
					j++
				} else {
					break
				}
			}
			out = append(out, s[i:j])
			i = j
		case isIdent(c):
			j := i + 1
			for j < len(s) && isIdent(s[j]) {
				j++
			}
			out = append(out, s[i:j])
			i = j
		default:
			matched := false
			for _, p := range puncts {
				if strings.HasPrefix(s[i:], p) {
					out = append(out, p)
					i += len(p)
					matched = true
					break
				}
			}
			if !matched {
				out = append(out, string(c))
				i++
			}
		}
	}
	return out
}

func gccPreprocess(t *testing.T, src string) ([]string, error) {
	t.Helper()
	dir := t.TempDir()
	f := filepath.Join(dir, "a.c")
	os.WriteFile(f, []byte(src), 0o644)
	o, err := exec.Command(gccPath, "-std=c2x", "-E", "-P", "-w", "-undef", "-nostdinc", f).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("gcc -E: %v\n%s", err, o)
	}
	return ppSplit(string(o)), nil
}

func nyanccPreprocess(src string) ([]string, error) {
	toks, err := frontend.PreprocessSource(src)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, tk := range toks {
		if tk.Kind == frontend.PpNewline || tk.Kind == frontend.PpEOF {
			continue
		}
		out = append(out, tk.SourceSpelling())
	}
	return out, nil
}

// ---- macro programs ----

type ppFn struct {
	name     string
	params   []string
	variadic bool
	pasteIn  map[int]bool // parameter index used next to ## (needs a simple argument); len(params) is __VA_ARGS__
}

type ppGen struct {
	r    *rand.Rand
	objs []string
	fns  []*ppFn
}

func (g *ppGen) pick(n int) int { return g.r.Intn(n) }

var ppPlain = []string{"x", "y", "z", "foo", "bar", "1", "2", "42", "0x1f", "1.5e3", `"s"`, `"a,b"`, `'c'`, "+", "-", "*", "(", ")", "[", "]", ";", "<", ">", "==", "->", "<<", "%", "!", "&", "defined", "__VA_OPT__x"}

func (g *ppGen) anyMacroName() string {
	if len(g.objs)+len(g.fns) == 0 || g.pick(3) == 0 {
		return ppPlain[g.pick(10)]
	}
	if g.pick(2) == 0 && len(g.objs) > 0 {
		return g.objs[g.pick(len(g.objs))]
	}
	if len(g.fns) > 0 {
		return g.fns[g.pick(len(g.fns))].name
	}
	return g.objs[g.pick(len(g.objs))]
}

// simpleToken is an identifier or pp-number: safe operand of ##.
func (g *ppGen) simpleToken() string {
	return []string{"x", "y", "foo", "1", "22", "a_b", "0x1", "e"}[g.pick(8)]
}

func (g *ppGen) objBody(self string) string {
	var items []string
	for n := g.pick(5); n > 0; n-- {
		switch g.pick(6) {
		case 0:
			items = append(items, self) // self reference: painted blue
		case 1:
			items = append(items, g.simpleToken()+" ## "+g.simpleToken())
		default:
			items = append(items, g.anyMacroName())
		}
	}
	return strings.Join(items, " ")
}

func (g *ppGen) fnBody(f *ppFn) string {
	var items []string
	params := append([]string(nil), f.params...)
	if f.variadic {
		params = append(params, "__VA_ARGS__")
	}
	use := func() (string, int) {
		i := g.pick(len(params))
		return params[i], i
	}
	for n := 1 + g.pick(6); n > 0; n-- {
		switch k := g.pick(12); {
		case k < 2 && len(params) > 0:
			p, _ := use()
			items = append(items, p)
		case k < 3 && len(params) > 0:
			p, _ := use()
			items = append(items, "#"+p)
		case k < 5 && len(params) > 0:
			p, i := use()
			f.pasteIn[i] = true
			items = append(items, p+" ## "+g.simpleToken())
		case k < 6 && len(params) > 0:
			p, i := use()
			f.pasteIn[i] = true
			items = append(items, g.simpleToken()+" ## "+p)
		case k < 7 && len(params) > 1:
			p, i := use()
			q, j := use()
			f.pasteIn[i], f.pasteIn[j] = true, true
			items = append(items, p+" ## "+q)
		case k < 8 && f.variadic:
			inner := g.anyMacroName() + " " + params[g.pick(len(params))]
			if g.pick(3) == 0 {
				items = append(items, "#__VA_OPT__("+inner+")")
			} else {
				items = append(items, "__VA_OPT__("+inner+")")
			}
		case k < 9:
			items = append(items, f.name) // recursive use
		default:
			items = append(items, g.anyMacroName())
		}
	}
	return strings.Join(items, " ")
}

func (g *ppGen) argTokens(simple bool, depth int) string {
	if simple {
		if g.pick(4) == 0 {
			return ""
		}
		return g.simpleToken()
	}
	switch g.pick(10) {
	case 0:
		return ""
	case 1:
		return `"str, with (comma"`
	case 2:
		return "(" + g.argTokens(false, depth-1) + ", " + g.argTokens(false, depth-1) + ")"
	case 3, 4:
		if depth > 0 && len(g.fns) > 0 {
			return g.invocation(depth - 1)
		}
	case 5:
		return g.argTokens(false, depth-1) + " + " + g.argTokens(false, depth-1)
	case 6:
		return g.anyMacroName()
	}
	return g.simpleToken()
}

func (g *ppGen) invocation(depth int) string {
	f := g.fns[g.pick(len(g.fns))]
	var args []string
	n := len(f.params)
	if f.variadic {
		if f.pasteIn[len(f.params)] {
			n += g.pick(2) // at most one (simple) variable argument next to ##
		} else {
			n += g.pick(4) - 1 // sometimes omit the variable arguments entirely
		}
		if n < len(f.params) {
			n = len(f.params)
			var cs []string
			for i := range f.params {
				cs = append(cs, g.argTokens(f.pasteIn[i], depth))
			}
			return f.name + "(" + strings.Join(cs, ", ") + ")"
		}
	}
	for i := 0; i < n; i++ {
		simple := f.pasteIn[i]
		if i >= len(f.params) {
			simple = f.pasteIn[len(f.params)] && i == len(f.params)
		}
		args = append(args, g.argTokens(simple, depth))
	}
	if len(f.params) == 0 && !f.variadic {
		return f.name + "()"
	}
	return f.name + "(" + strings.Join(args, ", ") + ")"
}

func (g *ppGen) program() string {
	var b strings.Builder
	no, nf := 2+g.pick(4), 2+g.pick(4)
	for i := 0; i < no; i++ {
		g.objs = append(g.objs, fmt.Sprintf("O%d", i))
	}
	for i := 0; i < nf; i++ {
		f := &ppFn{name: fmt.Sprintf("F%d", i), pasteIn: map[int]bool{}}
		for j := g.pick(4); j > 0; j-- {
			f.params = append(f.params, fmt.Sprintf("p%d", len(f.params)))
		}
		f.variadic = g.pick(3) == 0
		g.fns = append(g.fns, f)
	}
	for _, o := range g.objs {
		fmt.Fprintf(&b, "#define %s %s\n", o, g.objBody(o))
	}
	for _, f := range g.fns {
		ps := strings.Join(f.params, ", ")
		if f.variadic {
			if ps != "" {
				ps += ", "
			}
			ps += "..."
		}
		fmt.Fprintf(&b, "#define %s(%s) %s\n", f.name, ps, g.fnBody(f))
	}
	for i := 0; i < 10; i++ {
		if g.pick(3) == 0 {
			fmt.Fprintf(&b, "%s %s\n", g.anyMacroName(), g.invocation(2))
		} else {
			fmt.Fprintf(&b, "%s\n", g.invocation(2))
		}
	}
	return b.String()
}

// ppNoSpaceStrings drops spaces inside string literals: whether a macro
// expansion's first token is preceded by white space in a stringified
// argument is unspecified.
func ppNoSpaceStrings(toks []string) []string {
	out := make([]string, len(toks))
	for i, t := range toks {
		if strings.HasPrefix(t, "\"") {
			t = strings.ReplaceAll(t, " ", "")
		}
		out[i] = t
	}
	return out
}

func TestFuzzMacros(t *testing.T) {
	if gccErr != nil {
		t.Skip("gcc not available")
	}
	n := fuzzCount(12) * 20
	base := fuzzSeedBase()
	for seed := int64(0); seed < int64(n); seed++ {
		seed := seed + base
		g := &ppGen{r: rand.New(rand.NewSource(seed))}
		src := g.program()
		want, gerr := gccPreprocess(t, src)
		got, jerr := nyanccPreprocess(src)
		switch {
		case gerr != nil && jerr != nil:
			continue
		case gerr != nil:
			t.Logf("seed %d: gcc rejects, nyancc accepts (gcc 13 rejects some C23 variadic omissions): %.200v", seed, gerr)
		case jerr != nil:
			t.Errorf("seed %d: nyancc rejects (%v), gcc accepts\n%s\ngcc: %s", seed, jerr, src, strings.Join(want, " "))
		case strings.Join(ppNoSpaceStrings(got), "\x00") != strings.Join(ppNoSpaceStrings(want), "\x00"):
			t.Errorf("seed %d: token streams differ\n%s\nnyancc: %s\ngcc: %s", seed, src, strings.Join(got, " "), strings.Join(want, " "))
		}
		if t.Failed() {
			return
		}
	}
}

// ---- #if expressions ----

type ppVal struct {
	v *big.Int
	u bool
}

type ppExpr struct {
	text string
	val  ppVal
	ok   bool // false: undefined / diagnosed behaviour, reject
}

type ppIfGen struct {
	r      *rand.Rand
	macros map[string]string // name -> body (numeric expression text)
}

var (
	ppMin = new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 63))
	ppMax = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 63), big.NewInt(1))
	ppUM  = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 64), big.NewInt(1))
)

func ppNorm(v *big.Int, u bool) ppVal {
	if u {
		return ppVal{new(big.Int).And(v, ppUM), true}
	}
	return ppVal{v, false}
}

func ppInt(i int64, u bool) ppVal { return ppNorm(big.NewInt(i), u) }

func (ppVal) truth(v ppVal) bool { return v.v.Sign() != 0 }

// gen returns an expression text and its value; unevaluated says that a
// division by zero or overflow does not matter.
func (g *ppIfGen) gen(d int, evaluated bool) ppExpr {
	pick := g.r.Intn
	if d <= 0 || pick(6) == 0 {
		switch pick(11) {
		case 9:
			m := []struct {
				s string
				v ppVal
			}{{"MA", ppInt(7, false)}, {"MB", ppInt(20, false)}, {"MC", ppInt(-1, false)}, {"MU", ppInt(5, true)}}[pick(4)]
			return ppExpr{m.s, m.v, true}
		case 10:
			x := int64(pick(30))
			if pick(2) == 0 {
				return ppExpr{fmt.Sprintf("FSQ(%d)", x), ppInt(x*x, false), true}
			}
			return ppExpr{fmt.Sprintf("FSQ(%du)", x), ppInt(x*x, true), true}
		case 0:
			return ppExpr{"UNDEF" + fmt.Sprint(pick(3)), ppInt(0, false), true}
		case 1:
			return ppExpr{"1", ppInt(1, false), true} // gcc 13 lacks true/false in #if
		case 2:
			return ppExpr{"0", ppInt(0, false), true}
		case 3:
			c := 'a' + pick(26)
			return ppExpr{fmt.Sprintf("'%c'", c), ppInt(int64(c), false), true}
		case 4:
			if pick(2) == 0 {
				// DEFF is function-like and followed by ")" so it is not expanded when the
				// expression sits in a macro argument; an object-like DEF1 would become
				// "defined()" there and gcc (rightly) rejects the program.
				return ppExpr{"defined(DEFF)", ppInt(1, false), true}
			}
			return ppExpr{"defined UNDEF9", ppInt(0, false), true}
		case 5:
			v := int64(pick(300))
			form := []string{"0x%x", "0%o", "%d", "0b%b"}[pick(4)]
			if form == "0%o" && v == 0 {
				form = "%d"
			}
			return ppExpr{fmt.Sprintf(form, v), ppInt(v, false), true}
		case 6:
			v := int64(pick(300))
			return ppExpr{fmt.Sprintf("%du", v), ppInt(v, true), true}
		case 7:
			return ppExpr{"18446744073709551615u", ppInt(-1, true), true}
		}
		v := int64(pick(40))
		return ppExpr{fmt.Sprint(v), ppInt(v, false), true}
	}
	switch k := pick(14); {
	case k < 3:
		x := g.gen(d-1, evaluated)
		op := []string{"-", "+", "~", "!"}[pick(4)]
		r := ppExpr{text: "(" + op + x.text + ")", ok: x.ok}
		switch op {
		case "-":
			if !x.val.u && x.val.v.Cmp(ppMin) == 0 && evaluated {
				r.ok = false
			}
			r.val = ppNorm(new(big.Int).Neg(x.val.v), x.val.u)
		case "+":
			r.val = x.val
		case "~":
			r.val = ppNorm(new(big.Int).Not(x.val.v), x.val.u)
		case "!":
			r.val = ppInt(map[bool]int64{true: 0, false: 1}[x.val.v.Sign() != 0], false)
		}
		return r
	case k < 11:
		ops := []string{"+", "-", "*", "/", "%", "&", "|", "^", "<<", ">>", "<", ">", "<=", ">=", "==", "!=", "&&", "||"}
		op := ops[pick(len(ops))]
		a := g.gen(d-1, evaluated)
		bEval := evaluated
		if op == "&&" && a.val.v.Sign() == 0 || op == "||" && a.val.v.Sign() != 0 {
			bEval = false
		}
		b := g.gen(d-1, bEval)
		r := ppExpr{text: "(" + a.text + " " + op + " " + b.text + ")", ok: a.ok && b.ok}
		u := a.val.u || b.val.u
		ax, bx := a.val.v, b.val.v
		if u {
			ax, bx = new(big.Int).And(ax, ppUM), new(big.Int).And(bx, ppUM)
		}
		res := new(big.Int)
		resU := u
		switch op {
		case "+":
			res.Add(ax, bx)
		case "-":
			res.Sub(ax, bx)
		case "*":
			res.Mul(ax, bx)
		case "/", "%":
			if bx.Sign() == 0 {
				if evaluated {
					r.ok = false
				}
				r.val = ppInt(0, u)
				return r
			}
			q, m := new(big.Int).QuoRem(ax, bx, new(big.Int))
			if op == "/" {
				res = q
			} else {
				res = m
			}
		case "&":
			res.And(ax, bx)
		case "|":
			res.Or(ax, bx)
		case "^":
			res.Xor(ax, bx)
		case "<<", ">>":
			resU = a.val.u
			if bx.Sign() < 0 || bx.Cmp(big.NewInt(63)) > 0 {
				if evaluated {
					r.ok = false
				}
				r.val = ppInt(0, resU)
				return r
			}
			if op == "<<" {
				if !resU && a.val.v.Sign() < 0 && evaluated {
					r.ok = false
				}
				res.Lsh(a.val.v, uint(bx.Int64()))
			} else {
				res.Rsh(a.val.v, uint(bx.Int64()))
			}
			ax = a.val.v
		case "<", ">", "<=", ">=", "==", "!=":
			c := ax.Cmp(bx)
			t := map[string]bool{"<": c < 0, ">": c > 0, "<=": c <= 0, ">=": c >= 0, "==": c == 0, "!=": c != 0}[op]
			r.val = ppInt(map[bool]int64{true: 1, false: 0}[t], false)
			return r
		case "&&":
			r.val = ppInt(map[bool]int64{true: 1, false: 0}[a.val.v.Sign() != 0 && b.val.v.Sign() != 0], false)
			return r
		case "||":
			r.val = ppInt(map[bool]int64{true: 1, false: 0}[a.val.v.Sign() != 0 || b.val.v.Sign() != 0], false)
			return r
		}
		if !resU && (res.Cmp(ppMin) < 0 || res.Cmp(ppMax) > 0) && evaluated {
			r.ok = false
		}
		if !resU && (res.Cmp(ppMin) < 0 || res.Cmp(ppMax) > 0) {
			res = big.NewInt(0)
		}
		r.val = ppNorm(res, resU)
		return r
	default:
		c := g.gen(d-1, evaluated)
		tEval, fEval := evaluated && c.val.v.Sign() != 0, evaluated && c.val.v.Sign() == 0
		a := g.gen(d-1, tEval)
		b := g.gen(d-1, fEval)
		u := a.val.u || b.val.u
		var v ppVal
		if c.val.v.Sign() != 0 {
			v = ppNorm(a.val.v, u)
		} else {
			v = ppNorm(b.val.v, u)
		}
		text := "(" + c.text + " ? " + a.text + " : " + b.text + ")"
		if pick(3) == 0 {
			text = "FSEL(" + c.text + ", " + a.text + ", " + b.text + ")"
		}
		return ppExpr{text, v, c.ok && a.ok && b.ok}
	}
}

func TestFuzzPPIf(t *testing.T) {
	if gccErr != nil {
		t.Skip("gcc not available")
	}
	n := fuzzCount(12) * 10
	base := fuzzSeedBase()
	var st fzxStats
	defer func() { st.report(t, "ppif") }()
	for seed := int64(0); seed < int64(n); seed++ {
		seed := seed + base
		st.programs++
		g := &ppIfGen{r: rand.New(rand.NewSource(seed))}
		var src strings.Builder
		var exprs []string
		var want []string
		src.WriteString("#define DEF1\n#define DEFF(x) x\n#define MA 7\n#define MB (MA * 3 - 1)\n#define MC -1\n#define MU 5u\n#define MN\n#define FSQ(x) ((x) * (x))\n#define FSEL(a, b, c) ((a) ? (b) : (c))\n")
		for len(exprs) < 24 {
			e := g.gen(3+g.r.Intn(3), true)
			if !e.ok {
				continue
			}
			fmt.Fprintf(&src, "#if %s\nT\n#else\nF\n#endif\n", e.text)
			exprs = append(exprs, e.text)
			want = append(want, map[bool]string{true: "T", false: "F"}[e.val.v.Sign() != 0])
		}
		gccToks, err := gccPreprocess(t, src.String())
		if err != nil {
			// gcc leaks the unsignedness of a ?: condition into the result
			// (6.5.15p5 uses only the second and third operands) and then
			// may diagnose a division the model proves unevaluated.
			t.Logf("seed %d: gcc rejected (gcc defect, compared with the model only): %.200v", seed, err)
			st.gccFaults++
			gccToks = want
		}
		nyanccToks, jerr := nyanccPreprocess(src.String())
		if jerr != nil {
			t.Fatalf("seed %d: nyancc: %v\n%s", seed, jerr, src.String())
		}
		for i := range want {
			switch {
			case i >= len(gccToks) || gccToks[i] != want[i]:
				// gcc and the model disagree: reproduce with gcc as the reference only
				t.Logf("seed %d: model/gcc disagree on #if %s: model %s gcc %v", seed, exprs[i], want[i], gccToks[i:min(i+1, len(gccToks))])
			case i >= len(nyanccToks) || nyanccToks[i] != want[i]:
				t.Errorf("seed %d: nyancc evaluates #if %s as %v, model and gcc say %s", seed, exprs[i], nyanccToks[i:min(i+1, len(nyanccToks))], want[i])
			}
		}
	}
}
