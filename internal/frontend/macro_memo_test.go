package frontend

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// The template cache must be invisible: the same tokens, with the same
// positions, locations, flags, spacing and expansion chains, and the same
// errors and warnings, with it off, built on first sight and built on second.

type memoRun struct {
	tokens   []PpToken
	files    *sourceMap
	err      error
	warnings []string
}

func runWithMemo(source string, options SourceOptions, target Target, memo *macroMemo) memoRun {
	var r memoRun
	options.Warning = func(s string) { r.warnings = append(r.warnings, s) }
	options.IncludeObserver = nil
	r.tokens, r.files, r.err = preprocessSourceMemo(source, options, target, memo)
	return r
}

// describe renders everything observable about a run.
func (r memoRun) describe() string {
	var b strings.Builder
	if r.err != nil {
		fmt.Fprintf(&b, "error: %v\n", r.err)
	}
	for _, w := range r.warnings {
		fmt.Fprintf(&b, "warning: %s\n", w)
	}
	ids := map[*Expansion]int{}
	var id func(e *Expansion) int
	id = func(e *Expansion) int {
		if e == nil {
			return -1
		}
		if n, ok := ids[e]; ok {
			return n
		}
		id(e.parent)
		ids[e] = len(ids)
		return ids[e]
	}
	for _, t := range r.tokens {
		fmt.Fprintf(&b, "%d %q sp=%q pos=%d:%d:%q space=%v pack=%d flags=%d loc=%v exp=%d", t.Kind, t.Text, t.spelling, t.Pos.Line, t.Pos.column, t.Pos.Name, t.Space, t.pack, t.flags, t.loc, id(t.Exp))
		for e := t.Exp; e != nil; e = e.parent {
			fmt.Fprintf(&b, " [%s %v ^%d files=%v]", e.macro, e.call, id(e.parent), e.files == r.files)
		}
		b.WriteString(t.ExpansionNote())
		b.WriteByte('\n')
	}
	return b.String()
}

func eagerMemo() *macroMemo {
	m := newMacroMemo()
	m.admit = 1
	return m
}

// compareMemo preprocesses with the cache off, built on first sight and built
// on the default second sight. It returns the cache-off description.
func compareMemo(t testing.TB, name, source string, options SourceOptions) string {
	t.Helper()
	target := HostTarget()
	off := runWithMemo(source, options, target, nil).describe()
	for _, mode := range []struct {
		name string
		memo *macroMemo
	}{{"eager", eagerMemo()}, {"default", newMacroMemo()}} {
		if got := runWithMemo(source, options, target, mode.memo).describe(); got != off {
			t.Fatalf("%s: cache %s differs from cache off\nsource:\n%s\noff:\n%s\non:\n%s", name, mode.name, source, off, got)
		}
	}
	return off
}

var memoCases = map[string]string{
	"constant": "#define N 100\nint a[N], b[N]; int c = N + N;\n",
	"chain": `#define A1 1
#define A2 (A1+1)
#define A3 (A2+A1)
#define A4 (A3+A2)
int x = A4, y = A4, z = A3 + A4;
`,
	"redefine between uses":      "#define N 1\nN N\n#undef N\n#define N 2\nN N\n#undef N\nN\n#define N 3 4\nN N\n",
	"undef then reuse":           "#define A B\n#define B 1\nA A\n#undef B\nA A\n#define B 2\nA A\n",
	"redefine inner":             "#define A B\n#define B 1\nA A A\n#undef B\n#define B 7 8\nA A A\n",
	"function-like tail":         "#define F(x) [x]\n#define G F\nG(1) G(2) G (3) G\n(4) G G(5)\n",
	"function-like tail end":     "#define F(x) [x]\n#define G F\nG\n",
	"function-like inside":       "#define F(x) [x]\n#define G F(1)\nG G G\n",
	"function-like unterminated": "#define F(x) [x]\n#define G F(1\nG) G)\n",
	"self reference":             "#define A A\nA A A\n#define B B + 1\nB B\n",
	"mutual":                     "#define A B\n#define B A\nA B A B\n#define C D + 1\n#define D C * 2\nC D C D\n",
	"mutual deep":                "#define A B 1\n#define B C 2\n#define C A 3\nA B C A\n",
	"in arguments":               "#define N 5\n#define ID(x) x\n#define F(x) (x N)\nID(N) F(N) ID(ID(N)) F(F(N)) N F(N) ID(N N)\n",
	"in arguments hidden":        "#define A ID(A) B\n#define B 1\n#define ID(x) x\nA A ID(B) ID(A)\n",
	"line chain":                 "#define L __LINE__\n#define M L\n#define N (M+L)\nN\nN\nM L N\n",
	"file chain":                 "#define L __FILE__\n#define M L\nM L\n#line 50 \"zz.c\"\nM L\n",
	"pragma":                     "#define P _Pragma(\"omp x\")\n#define Q P\nint a; Q int b; Q P\n",
	"pragma tail":                "#define P _Pragma\nP(\"foo\") int a; P (\"bar\") int b;\n",
	"has_include tail":           "#define H __has_include\n#if H(<nofile.h>)\nyes\n#else\nno\n#endif\n#if H(<nofile.h>)\nyes\n#else\nno\n#endif\n",
	"stringify":                  "#define N 100\n#define V (N+1)\n#define S(x) #x\n#define XS(x) S(x)\nXS(N) XS(V) S(N) XS(V) XS(V)\n",
	"paste":                      "#define N 12\n#define CAT(a,b) a##b\n#define X CAT(N,3)\nCAT(N,N) CAT(N,3) X CAT(x,N) X\n",
	"paste in object":            "#define X a ## b\n#define Y 1 ## 2\nX Y X Y\n",
	"paste bad in object":        "#define X + ## -\nX\n",
	"empty":                      "#define E\n#define F E\n#define G E E\nE E F F G G x E y F z\n[E] [F]\n[ E F G ]\n",
	"empty stringified":          "#define E\n#define S(x) #x\n#define XS(x) S(x)\nXS(a E b) XS(a E) XS(E a) XS( E ) XS(a E F)\n",
	"leading space":              "#define A  B\n#define B   +\n#define C A\nx A C y\nx A,C y\n#define S(x) #x\n#define XS(x) S(x)\nXS(A) XS(+A) XS(1A) XS(1 A)\n",
	"space propagation":          "#define E\n#define A E x\n#define B E E\n#define C x E\n#define D x B\n[A][B][C][D]\n[ A][ B][ C][ D]\n[A ][B ][C ][D ]\n",
	"if chain":                   "#define A1 1\n#define A2 (A1+1)\n#define A3 (A2+A1)\n#if A3 == 3\nok\n#endif\n#if A3 == 3 && A2 == 2\nok\n#endif\n#if A3 != 3\nbad\n#else\nok\n#endif\n#elif A3\n",
	"if defined":                 "#define D 1\n#define E defined(D)\n#if E\nok\n#endif\n#if E && D\nok\n#endif\n",
	"if error note":              "#define A1 \"s\"\n#define A2 (A1+1)\n#define A3 (A2)\n#if A3\n#endif\n",
	"if error note 2":            "#define Z 1 +\n#define Y Z\n#if Y\n#endif\n",
	"error in chain":             "#define Z 08\n#define Y Z\nint x = Y; int y = Y;\n#if Y\n#endif\n",
	"builtins":                   "#define V __STDC_VERSION__\n#define W V\n#define D __DATE__\nV W D __STDC__ __STDC_HOSTED__ V W D\n",
	"counter-like":               "#define V __LINE__ __FILE__ __STDC_VERSION__\nV\nV\n",
	"growth":                     "#define A0 x\n#define A1 A0 A0\n#define A2 A1 A1\n#define A3 A2 A2\n#define A4 A3 A3\n#define A5 A4 A4\n#define A6 A5 A5\nA6 A6 A5\n",
	"hidden in object":           "#define A (B)\n#define B (A)\nA B A B\n#define ID(x) x\nID(A) ID(B) ID(ID(A)) A\n",
	"redefine in expansion":      "#define A 1\n#define B A\nB\n#undef A\n#define A 2\nB\n",
	"cmdline-like":               "#define N 1\n#undef N\n#define N 2\nN\n#undef N\nN\n",
	"newline arg":                "#define N 1\n#define F(x) x\nF(N\nN\nN) N\n",
	"noexpand fn name":           "#define f(x) x\n#define A f\n#define B A\nB(1) B (2) A\n(3)\nB\n",
	"fn name hidden":             "#define f(x) x f\n#define A f(1)\nA(2) A\n",
	"fn name fed":                "#define f(x) x\n#define A f(\n#define B f(1)(2)\nA 3) B f(f)\n",
	"embed":                      "#define N 3\n#define F f(N)\nint x = N; N N N;\n",
	"ellipsis args":              "#define N 1\n#define V(...) __VA_ARGS__ N\nV(N, N) V(N)\n",
	"unicode":                    "#define \\u00c0 1\n#define B \\u00c0 \\u00c0\nB B\n",
	"strings":                    "#define S \"a\" \"b\"\n#define T L\"c\"\nS T S T\n",
	"stdc embed":                 "#define E __STDC_EMBED_FOUND__\n#define F E\nE F E F\n",
	"has attr":                   "#define A 1\n#if __has_c_attribute(nodiscard) && A\nok\n#endif\n#if __has_c_attribute(nodiscard) && A\nok\n#endif\n",
}

func TestMemoDifferentialCases(t *testing.T) {
	for name, source := range memoCases {
		compareMemo(t, name, source, SourceOptions{Name: "t.c", Hosted: true})
	}
}

func TestMemoDifferentialIncludeAndOptions(t *testing.T) {
	files := fstest.MapFS{
		"h.h":  {Data: []byte("#define H1 1\n#define H2 (H1+1)\n#define H3 (H2+H1)\n")},
		"h2.h": {Data: []byte("#undef H2\n#define H2 20\n")},
	}
	source := "#include \"h.h\"\nint a = H3, b = H3, c = H3;\n#include \"h2.h\"\nint d = H3, e = H3, f = H3;\n#define F(x) x\nF(H3) H3 F(H3)\n#undef H1\nH3 H3 H3\n"
	options := SourceOptions{Name: "t.c", IncludeFS: files, Hosted: true, Macros: []MacroOption{
		DefineMacro("CMD=(H1+1)"), UndefineMacro("H3"), DefineMacro("CMD2=CMD")}}
	compareMemo(t, "include", source+"CMD CMD2 CMD CMD2\n", options)
	options.ForcedIncludes = []string{"h.h"}
	compareMemo(t, "forced", "H3 H3 H3 CMD\n", options)
	compareMemo(t, "redefine option", "CMD CMD CMD\n", SourceOptions{Macros: []MacroOption{DefineMacro("CMD=1"), DefineMacro("CMD=2"), UndefineMacro("CMD"), DefineMacro("CMD=3")}})
}

// The generator writes programs rich in object-like chains that are used
// repeatedly, with redefinitions, function-like macros, directives and errors.
type memoGen struct {
	r       *rand.Rand
	objects []string
	funcs   []string
	b       bytes.Buffer
}

func (g *memoGen) atom(depth int) string {
	switch g.r.Intn(14) {
	case 0:
		return strconv.Itoa(g.r.Intn(9))
	case 1, 2, 3, 4:
		if len(g.objects) != 0 {
			return g.objects[g.r.Intn(len(g.objects))]
		}
	case 5:
		return "(" + g.atom(depth+1) + "+" + g.atom(depth+1) + ")"
	case 6:
		if depth < 3 && len(g.funcs) != 0 {
			return g.funcs[g.r.Intn(len(g.funcs))] + "(" + g.atom(depth+1) + ")"
		}
	case 7:
		return g.funcs[g.r.Intn(len(g.funcs))] // function-like name, maybe followed by (
	case 8:
		return []string{"__LINE__", "__FILE__", "_Pragma", "E0", "__STDC_VERSION__", "x", "y"}[g.r.Intn(7)]
	case 9:
		return "(" + g.atom(depth+1) + ")"
	case 10:
		return "a ## b"
	case 11:
		return ""
	}
	return "x"
}

func (g *memoGen) line() {
	w := &g.b
	switch g.r.Intn(12) {
	case 0, 1, 2:
		name := "O" + strconv.Itoa(g.r.Intn(8))
		if g.r.Intn(3) == 0 {
			fmt.Fprintf(w, "#undef %s\n", name)
		}
		var body strings.Builder
		for i, n := 0, g.r.Intn(4); i < n; i++ {
			if i != 0 || g.r.Intn(2) == 0 {
				body.WriteByte(' ')
			}
			body.WriteString(g.atom(0))
		}
		fmt.Fprintf(w, "#define %s %s\n", name, body.String())
		if g.r.Intn(2) == 0 {
			g.objects = append(g.objects, name)
		}
	case 3:
		fmt.Fprintf(w, "#undef O%d\n", g.r.Intn(8))
	case 4:
		fmt.Fprintf(w, "#if %s\n%s\n#else\n%s\n#endif\n", g.atom(1), g.use(true), g.use(true))
	case 5:
		fmt.Fprintf(w, "#define S%d(x) #x\n", g.r.Intn(2))
	case 6:
		fmt.Fprintf(w, "S0(%s) S1(%s)\n", g.use(false), g.use(false))
	case 7:
		fmt.Fprintf(w, "F0(%s) F1(%s, %s)\n", g.use(false), g.use(false), g.use(false))
	default:
		fmt.Fprintf(w, "%s\n", g.use(true))
	}
}

func (g *memoGen) use(punctuation bool) string {
	var s []string
	for i, n := 0, 1+g.r.Intn(4); i < n; i++ {
		s = append(s, g.atom(0))
		if punctuation && g.r.Intn(4) == 0 {
			s = append(s, ",", "(", ")")
		}
	}
	return strings.Join(s, " ")
}

func (g *memoGen) program() string {
	g.objects = []string{"O0", "O1", "O2", "O3", "O4", "O5", "O6", "O7"}
	g.funcs = []string{"F0", "F1", "F2", "FID"}
	g.b.Reset()
	g.b.WriteString("#define E0\n#define F0(x) [x]\n#define F1(x, y) x y O1\n#define F2 F0\n#define FID(x) x\n")
	// Keep a line only when the program still preprocesses (one in eight
	// lines that do not ends it, so error paths are compared as well).
	for i, n := 0, 6+g.r.Intn(30); i < n; i++ {
		before := g.b.Len()
		g.line()
		if runWithMemo(g.b.String(), SourceOptions{Name: "t.c"}, HostTarget(), nil).err != nil {
			if g.r.Intn(8) == 0 {
				break
			}
			g.b.Truncate(before)
		}
	}
	return g.b.String()
}

func memoFuzzCount() int {
	if s := os.Getenv("NYANCC_FUZZ_N"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 {
			return n
		}
	}
	return 300
}

func TestMemoDifferentialGenerated(t *testing.T) {
	base := int64(0)
	if s := os.Getenv("NYANCC_FUZZ_SEED"); s != "" {
		base, _ = strconv.ParseInt(s, 10, 64)
	}
	g := &memoGen{}
	errors := 0
	for seed := int64(0); seed < int64(memoFuzzCount()); seed++ {
		g.r = rand.New(rand.NewSource(seed + base))
		src := g.program()
		if out := compareMemo(t, fmt.Sprintf("seed %d", seed+base), src, SourceOptions{Name: "t.c", Hosted: true}); strings.HasPrefix(out, "error") {
			errors++
		}
	}
	t.Logf("%d programs, %d rejected", memoFuzzCount(), errors)
}

// A chain deep enough to matter, used between redefinitions of its tail.
func TestMemoDifferentialDeepChain(t *testing.T) {
	var b strings.Builder
	b.WriteString("#define A0 1\n")
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&b, "#define A%d (A%d+1)\n", i, i-1)
	}
	for round := 0; round < 3; round++ {
		for i := 0; i < 40; i++ {
			fmt.Fprintf(&b, "int v%d_%d = A30 + A%d;\n", round, i, i%31)
		}
		fmt.Fprintf(&b, "#undef A0\n#define A0 %d\n", round+7)
	}
	compareMemo(t, "deep", b.String(), SourceOptions{Name: "t.c"})
}

// A hit must not allocate more than the normal path.
func TestMemoHitAllocatesLess(t *testing.T) {
	var b strings.Builder
	b.WriteString("#define A0 1\n")
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&b, "#define A%d (A%d+1)\n", i, i-1)
	}
	for i := 0; i < 300; i++ {
		b.WriteString("A30\n")
	}
	source := b.String()
	measure := func(newMemo func() *macroMemo) float64 {
		return testing.AllocsPerRun(5, func() {
			if _, _, err := preprocessSourceMemo(source, SourceOptions{}, HostTarget(), newMemo()); err != nil {
				t.Fatal(err)
			}
		})
	}
	off := measure(func() *macroMemo { return nil })
	on := measure(newMacroMemo)
	t.Logf("allocations per run: off %.0f, on %.0f", off, on)
	if on*2 > off {
		t.Errorf("cache on allocates %.0f, off %.0f: expected at least a 2x reduction", on, off)
	}
}

func TestMemoTemplateShape(t *testing.T) {
	// The cache is exercised through the preprocessor: after the second use
	// of A the entry holds a template, and a redefinition makes it stale.
	source := "#define A B\n#define B 1 C\n#define C\nA A A\n#undef C\n#define C 2\nA A A\n"
	memo := newMacroMemo()
	if _, _, err := preprocessSourceMemo(source, SourceOptions{}, HostTarget(), memo); err != nil {
		t.Fatal(err)
	}
	live := 0
	for _, e := range memo.entries {
		if e.gen == memo.gen && e.tpl != nil {
			live++
		}
	}
	if live == 0 {
		t.Errorf("no live template after repeated use")
	}
	if memo.gen == 0 {
		t.Errorf("generation was not bumped by #define")
	}
}

// NYANCC_MEMO_CROSSCHECK=1 makes every PreprocessSourceMap call of the test
// run compare the cache off, eager and default, so the whole suite becomes
// part of the corpus: go test -count=1 ./internal/frontend.
func init() {
	if os.Getenv("NYANCC_MEMO_CROSSCHECK") == "" {
		return
	}
	memoCrossCheck = func(source string, options SourceOptions, target Target) ([]PpToken, *sourceMap, error) {
		// The default path runs first, as it does without the cross-check.
		// A small source can still expand to millions of tokens
		// (TestAuditR4DeepMacroNesting) and rendering or re-running that
		// three times needs gigabytes, which once OOM-killed the machine's
		// session; only results of modest size are compared.
		tokens, files, err := preprocessSourceMemo(source, options, target, newMacroMemo())
		if len(tokens) > 20000 || len(source) > 8<<10 {
			return tokens, files, err
		}
		off := runWithMemo(source, options, target, nil).describe()
		for _, memo := range []*macroMemo{eagerMemo(), newMacroMemo()} {
			if got := runWithMemo(source, options, target, memo).describe(); got != off {
				panic(fmt.Sprintf("macro memo differs from the normal path\nsource:\n%s\noff:\n%s\non:\n%s", source, off, got))
			}
		}
		return tokens, files, err
	}
}

// Defining a macro no cached expansion looked up keeps the templates; one it
// did look up discards them.
func TestMemoInvalidationIsByName(t *testing.T) {
	memo := eagerMemo()
	source := "#define A 1\nA A\n#define UNRELATED 2\nA A\n"
	if _, _, err := preprocessSourceMemo(source, SourceOptions{}, HostTarget(), memo); err != nil {
		t.Fatal(err)
	}
	if memo.gen != 0 {
		t.Errorf("an unrelated #define bumped the generation to %d", memo.gen)
	}
	source = "#define A 1\nA A\n#undef A\n#define A 3\nA A\n"
	memo = eagerMemo()
	if _, _, err := preprocessSourceMemo(source, SourceOptions{}, HostTarget(), memo); err != nil {
		t.Fatal(err)
	}
	if memo.gen == 0 {
		t.Errorf("redefining a macro with a template did not bump the generation")
	}
}
