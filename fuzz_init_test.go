package nyancc

// Differential fuzzing of §6.7.10 initializers: nested aggregates, unions,
// designators (including nested and anonymous-member paths), brace elision,
// partial initializers, string literals into character arrays, unsized
// arrays, compound literals and constexpr. No model: nyancc must hash every
// member of the initialized object to the same value as gcc -std=c2x.

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
)

type fiType struct {
	kind   int // 0 scalar, 1 array, 2 struct, 3 union
	scalar string
	elem   *fiType
	n      int
	fields []fiField
	tag    string
	chars  bool // character array that may take a string literal
}

type fiField struct {
	name string
	t    *fiType
	anon bool
}

type fiGen struct {
	r       *rand.Rand
	defs    strings.Builder
	ntags   int
	nnames  int
	trace   bool // debugging: print each member instead of hashing it
	static  bool // initializers must be constant expressions
	constxp bool
}

func (g *fiGen) pick(n int) int { return g.r.Intn(n) }

var fiScalars = []string{"int", "unsigned char", "short", "long long", "unsigned", "float", "double", "bool", "unsigned long", "signed char", "unsigned short", "char"}

func (g *fiGen) scalar() *fiType {
	return &fiType{scalar: fiScalars[g.pick(len(fiScalars))]}
}

// gen builds a random type; unions are restricted to equal-size no-padding
// members so that every member may be read whichever one was initialized.
func (g *fiGen) gen(depth int) *fiType {
	if depth <= 0 {
		return g.scalar()
	}
	switch g.pick(8) {
	case 0, 1:
		n := 1 + g.pick(4)
		e := g.gen(depth - 1)
		if e.kind == 0 && (e.scalar == "char" || e.scalar == "unsigned char" || e.scalar == "signed char") {
			return &fiType{kind: 1, elem: e, n: n + g.pick(5), chars: true}
		}
		return &fiType{kind: 1, elem: e, n: n}
	case 2, 3, 4:
		return g.genStruct(depth)
	case 5:
		return g.genUnion()
	}
	return g.scalar()
}

func (g *fiGen) genStruct(depth int) *fiType {
	t := &fiType{kind: 2}
	nf := 1 + g.pick(4)
	for i := 0; i < nf; i++ {
		ft := g.gen(depth - 1)
		f := fiField{name: g.fname(), t: ft}
		if ft.kind >= 2 && g.pick(4) == 0 {
			f.anon = true
			f.name = ""
		}
		t.fields = append(t.fields, f)
	}
	g.declare(t)
	return t
}

func (g *fiGen) genUnion() *fiType {
	t := &fiType{kind: 3}
	sc := func(s string) *fiType { return &fiType{scalar: s} }
	mk := func(fs ...*fiType) *fiType {
		st := &fiType{kind: 2}
		for _, f := range fs {
			st.fields = append(st.fields, fiField{name: g.fname(), t: f})
		}
		g.declare(st)
		return st
	}
	var members []*fiType
	if g.pick(2) == 0 {
		members = []*fiType{sc("int"), sc("unsigned"), {kind: 1, elem: sc("short"), n: 2}, {kind: 1, elem: sc("unsigned char"), n: 4}, mk(sc("short"), sc("short"))}
	} else {
		members = []*fiType{sc("long long"), sc("unsigned long"), {kind: 1, elem: sc("int"), n: 2}, mk(sc("int"), sc("int")), {kind: 1, elem: sc("unsigned short"), n: 4}}
	}
	g.r.Shuffle(len(members), func(i, j int) { members[i], members[j] = members[j], members[i] })
	members = members[:1+g.pick(len(members))]
	for _, m := range members {
		f := fiField{name: g.fname(), t: m}
		if m.kind >= 2 && g.pick(4) == 0 {
			// anonymous member: all of its fields are then reachable by name
			f.anon, f.name = true, ""
		}
		t.fields = append(t.fields, f)
	}
	g.declare(t)
	return t
}

// spell returns the type specifier and declarator suffix.
func (t *fiType) spell() (string, string) {
	switch t.kind {
	case 0:
		return t.scalar, ""
	case 1:
		p, s := t.elem.spell()
		return p, fmt.Sprintf("[%d]", t.n) + s
	case 2:
		return "struct " + t.tag, ""
	}
	return "union " + t.tag, ""
}

func (g *fiGen) declare(t *fiType) {
	g.ntags++
	t.tag = fmt.Sprintf("T%d", g.ntags)
	kw := "struct"
	if t.kind == 3 {
		kw = "union"
	}
	fmt.Fprintf(&g.defs, "%s %s {\n", kw, t.tag)
	for _, f := range t.fields {
		if f.anon {
			// anonymous members must be defined inline: re-spell the type body
			fmt.Fprintf(&g.defs, "  %s;\n", g.inline(f.t))
			continue
		}
		p, s := f.t.spell()
		fmt.Fprintf(&g.defs, "  %s %s%s;\n", p, f.name, s)
	}
	g.defs.WriteString("};\n")
}

// inline spells an anonymous struct/union member body.
func (g *fiGen) inline(t *fiType) string {
	kw := "struct"
	if t.kind == 3 {
		kw = "union"
	}
	var b strings.Builder
	b.WriteString(kw + " { ")
	for _, f := range t.fields {
		if f.anon {
			b.WriteString(g.inline(f.t) + "; ")
			continue
		}
		p, s := f.t.spell()
		fmt.Fprintf(&b, "%s %s%s; ", p, f.name, s)
	}
	b.WriteString("}")
	return b.String()
}

// ---- initializer text ----

func (g *fiGen) scalarExpr(t *fiType, depth int) string {
	small := func() int { return g.pick(100) }
	switch t.scalar {
	case "float", "double":
		s := fmt.Sprintf("%d.%s", g.pick(50), []string{"0", "5", "25", "125"}[g.pick(4)])
		if t.scalar == "float" && g.pick(2) == 0 {
			s += "f"
		}
		if g.pick(6) == 0 {
			return fmt.Sprintf("(%s + %d)", s, g.pick(9))
		}
		return s
	case "bool":
		if g.constxp {
			return []string{"0", "1", "true", "false"}[g.pick(4)]
		}
		return []string{"0", "1", "true", "false", "!0", "(2 > 1)", "(5)"}[g.pick(7)]
	}
	switch g.pick(10) {
	case 0:
		return fmt.Sprintf("(%d + %d * %d)", small(), small()%7, small()%5)
	case 1:
		return fmt.Sprintf("(%d ? %d : %d)", g.pick(2), small(), small())
	case 2:
		return fmt.Sprintf("sizeof(%s)", []string{"int", "short", "long", "double", "char"}[g.pick(5)])
	case 3:
		return []string{"EA", "EB", "EC"}[g.pick(3)]
	case 4:
		return fmt.Sprintf("'%c'", 'a'+g.pick(26))
	case 5:
		if !g.static && depth > 0 {
			return g.compoundLiteralScalar(depth - 1)
		}
	}
	return fmt.Sprint(small())
}

// compoundLiteralScalar is an rvalue read from a freshly built compound literal.
func (g *fiGen) compoundLiteralScalar(depth int) string {
	t := g.genStruct(1)
	path, leaf := g.leafPath(t, "")
	return fmt.Sprintf("((%s %s){ %s })%s", "struct", t.tag, g.items(t, depth), path) + func() string {
		_ = leaf
		return ""
	}()
}

func (g *fiGen) leafPath(t *fiType, p string) (string, *fiType) {
	switch t.kind {
	case 0:
		return p, t
	case 1:
		return g.leafPath(t.elem, p+fmt.Sprintf("[%d]", g.pick(t.n)))
	case 3:
		f := t.fields[0]
		if f.anon {
			return g.leafPath(f.t, p)
		}
		return g.leafPath(f.t, p+"."+f.name)
	}
	f := t.fields[g.pick(len(t.fields))]
	if f.anon {
		return g.leafPath(f.t, p)
	}
	return g.leafPath(f.t, p+"."+f.name)
}

func fiStringLit(r *rand.Rand, maxLen int) string {
	n := r.Intn(maxLen + 1)
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < n; i++ {
		switch r.Intn(8) {
		case 0:
			b.WriteString(`\n`)
		case 1:
			b.WriteString(`\x41`)
			b.WriteByte(byte('g' + r.Intn(20))) // not a hex digit
		case 2:
			b.WriteString(`\101`)
		case 3:
			b.WriteString(`\\`)
		default:
			b.WriteByte(byte('a' + r.Intn(26)))
		}
	}
	b.WriteByte('"')
	return b.String()
}

// strLenOf counts the characters in a literal produced by fiStringLit.
func fiStringLen(s string) int {
	s = s[1 : len(s)-1]
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			if s[i+1] == 'x' {
				i += 3
			} else if s[i+1] >= '0' && s[i+1] <= '7' {
				i += 3
			} else {
				i++
			}
		}
		n++
	}
	return n
}

// flat returns items that fill t completely without braces around t itself.
func (g *fiGen) flat(t *fiType, depth int) []string {
	switch t.kind {
	case 0:
		return []string{g.scalarExpr(t, depth)}
	case 1:
		if t.chars && g.pick(3) == 0 {
			return []string{g.strFor(t)}
		}
		var out []string
		for i := 0; i < t.n; i++ {
			out = append(out, g.elemItem(t.elem, depth)...)
		}
		return out
	case 2:
		var out []string
		for _, f := range t.fields {
			out = append(out, g.elemItem(f.t, depth)...)
		}
		return out
	}
	return g.elemItem(t.fields[0].t, depth)
}

func (g *fiGen) strFor(t *fiType) string {
	for {
		s := fiStringLit(g.r, t.n)
		if fiStringLen(s) <= t.n {
			return s
		}
	}
}

// elemItem is one element of an enclosing aggregate: a scalar, a braced
// sub-initializer, or an elided complete sub-initializer.
func (g *fiGen) elemItem(t *fiType, depth int) []string {
	if t.kind == 0 {
		return []string{g.scalarExpr(t, depth)}
	}
	if t.kind == 1 && t.chars && g.pick(3) == 0 {
		return []string{g.strFor(t)}
	}
	if g.pick(2) == 0 {
		items := g.flat(t, depth)
		if len(items) > 0 && !strings.HasPrefix(items[0], "{") {
			return items
		}
		return []string{"{ " + strings.Join(items, ", ") + " }"}
	}
	return []string{"{ " + g.items(t, depth) + " }"}
}

// designate returns the designator path text to reach field/element idx, whether it
// is a nested path (so the next item must be designated too), and the type of the
// designated object.
func (g *fiGen) designate(t *fiType, idx int) (string, bool, *fiType) {
	var path string
	var ft *fiType
	nested := false
	if t.kind == 1 {
		path, ft = fmt.Sprintf("[%d]", idx), t.elem
	} else {
		f := t.fields[idx]
		if !f.anon {
			path, ft = "."+f.name, f.t
		} else {
			// name a member inside the anonymous aggregate
			ft = f.t
			nested = true
			for {
				in := ft.fields[g.pick(len(ft.fields))]
				if in.anon {
					ft = in.t
					continue
				}
				path, ft = "."+in.name, in.t
				break
			}
		}
	}
	// extend through aggregates: .a.b[1].c
	for ft.kind != 0 && !(ft.kind == 1 && ft.chars) && g.pick(3) == 0 {
		nested = true
		var sub string
		if ft.kind == 1 {
			i := g.pick(ft.n)
			sub, ft = fmt.Sprintf("[%d]", i), ft.elem
		} else {
			f := ft.fields[g.pick(len(ft.fields))]
			if f.anon {
				break
			}
			sub, ft = "."+f.name, f.t
		}
		path += sub
	}
	return path, nested, ft
}

// items generates the contents of a braced initializer list for aggregate t.
func (g *fiGen) items(t *fiType, depth int) string {
	var out []string
	count := t.n
	if t.kind != 1 {
		count = len(t.fields)
	}
	if t.kind == 3 {
		// union: one undesignated item, or designated members (last wins)
		if g.pick(3) == 0 {
			return strings.Join(g.elemItem(t.fields[0].t, depth), ", ")
		}
		for k := 1 + g.pick(2); k > 0; k-- {
			idx := g.pick(count)
			d, _, ft := g.designate(t, idx)
			out = append(out, d+" = "+g.designatedValue(ft, depth))
		}
		return strings.Join(out, ", ")
	}
	if g.pick(8) == 0 {
		return "" // {} (C23) or zero-length partial
	}
	cursor, mustDesignate := 0, false
	limit := count
	if g.pick(2) == 0 {
		limit = g.pick(count + 1) // partial
	}
	for steps := 0; steps < 2*count+2; steps++ {
		if cursor >= count && !mustDesignate {
			break
		}
		if !mustDesignate && cursor >= limit && g.pick(3) > 0 {
			break
		}
		if mustDesignate || cursor >= count || g.pick(4) == 0 {
			// Designators move forward only (or stay on the element a nested
			// designator just named). gcc 13 mishandles brace-elided
			// initializers that re-initialize subobjects already initialized
			// earlier in the same list, so such overrides are not generated;
			// a backward designator is allowed only as the last item.
			lo := cursor
			if mustDesignate && cursor > 0 {
				lo = cursor - 1
			}
			last := false
			if lo >= count {
				lo, last = 0, true
			} else if g.pick(12) == 0 {
				lo, last = 0, true
			}
			idx := lo + g.pick(count-lo)
			d, nested, ft := g.designate(t, idx)
			out = append(out, d+" = "+g.designatedValue(ft, depth))
			cursor, mustDesignate = idx+1, nested
			if last || g.pick(3) == 0 && cursor >= count {
				break
			}
			continue
		}
		out = append(out, g.itemAt(t, cursor, depth)...)
		cursor++
	}
	return strings.Join(out, ", ")
}

func (g *fiGen) itemAt(t *fiType, idx int, depth int) []string {
	if t.kind == 1 {
		return g.elemItem(t.elem, depth)
	}
	return g.elemItem(t.fields[idx].t, depth)
}

func (g *fiGen) designatedValue(t *fiType, depth int) string {
	if t.kind == 0 {
		return g.scalarExpr(t, depth)
	}
	if t.kind == 1 && t.chars && g.pick(2) == 0 {
		return g.strFor(t)
	}
	return "{ " + g.items(t, depth) + " }"
}

// ---- hashing ----

func (g *fiGen) hash(b *strings.Builder, t *fiType, path string) {
	switch t.kind {
	case 0:
		if g.trace {
			fmt.Fprintf(b, "  printf(\"%s = %%g\\n\", (double)(%s));\n", strings.ReplaceAll(path, "\"", ""), path)
			return
		}
		if t.scalar == "float" || t.scalar == "double" {
			fmt.Fprintf(b, "  h = h * 1099511628211ull + fz_hd(%s);\n", path)
		} else {
			fmt.Fprintf(b, "  h = h * 1099511628211ull + (unsigned long long)%s;\n", path)
		}
	case 1:
		for i := 0; i < t.n; i++ {
			g.hash(b, t.elem, fmt.Sprintf("%s[%d]", path, i))
		}
	default:
		for _, f := range t.fields {
			if f.anon {
				g.hash(b, f.t, path)
			} else {
				g.hash(b, f.t, path+"."+f.name)
			}
		}
	}
}

func fiScalarSize(s string) int {
	switch s {
	case "char", "signed char", "unsigned char", "bool":
		return 1
	case "short", "unsigned short":
		return 2
	case "int", "unsigned", "float":
		return 4
	}
	return 8
}

const fiPrelude = `enum { EA = 3, EB = 9, EC = 27 };
static unsigned long long fz_hd(double d) { if (d == 0) d = 0; union { double d; unsigned long long u; } x; x.d = d; return x.u; }
`

// genFunc emits one function that defines, initializes and hashes an object.
func (g *fiGen) genFunc(name string) string {
	var body strings.Builder
	g.static = g.pick(3) == 0
	g.constxp = g.pick(5) == 0
	if g.constxp {
		g.static = true
	}
	t := g.gen(3)
	if t.kind == 0 {
		t = &fiType{kind: 1, elem: t, n: 1 + g.pick(4)}
	}
	unsized := t.kind == 1 && g.pick(3) == 0
	p, s := t.spell()
	storage := ""
	switch {
	case g.constxp:
		storage = "constexpr "
	case g.static:
		storage = "static "
	}
	var init string
	switch {
	case t.kind == 1 && t.chars && g.pick(2) == 0:
		// string literal for the whole array
		str := ""
		for {
			str = fiStringLit(g.r, t.n)
			if fiStringLen(str) <= t.n {
				break
			}
		}
		if unsized {
			init = str
			t = &fiType{kind: 1, elem: t.elem, n: fiStringLen(str) + 1, chars: true}
			p, s = t.spell()
			s = "[]"
		} else {
			init = str
		}
	default:
		its := g.items(t, 2)
		for unsized && its == "" {
			its = g.items(t, 2)
		}
		init = "{ " + its + " }"
		if unsized {
			// the element count of an unsized array is determined by the
			// initializer; take it from the generator's own array type by
			// declaring the object sized and measuring with sizeof in C
			s = "[]" + strings.TrimPrefix(s, fmt.Sprintf("[%d]", t.n))
		}
	}
	if g.constxp && t.kind == 1 && t.chars {
		// constexpr arrays of char with string literals are fine; nothing to do
	}
	fmt.Fprintf(&body, "int %s(void) {\n  %s%s%s x%s = %s;\n  unsigned long long h = 14695981039346656037ull;\n", name, storage, map[bool]string{true: "const ", false: ""}[false], p, s, init)
	if unsized {
		// hash through sizeof so the inferred length is checked
		var inner strings.Builder
		g.hash(&inner, t.elem, "x[i]")
		fmt.Fprintf(&body, "  for (unsigned long i = 0; i < sizeof x / sizeof x[0]; i++) {\n  h = h * 31 + i;\n%s  }\n", inner.String())
		fmt.Fprintf(&body, "  h = h * 1099511628211ull + sizeof x;\n")
	} else {
		g.hash(&body, t, "x")
		fmt.Fprintf(&body, "  h = h * 1099511628211ull + sizeof x;\n")
	}
	if (t.kind == 2 || t.kind == 3) && !g.constxp {
		// reassign from a compound literal of the same type, hash again
		sp, _ := t.spell()
		fmt.Fprintf(&body, "  x = (%s){ %s };\n", sp, g.items(t, 1))
		g.hash(&body, t, "x")
		fmt.Fprintf(&body, "  { %s y = x; y = (%s){ %s };\n", sp, sp, g.items(t, 1))
		g.hash(&body, t, "y")
		body.WriteString("  }\n")
	}
	body.WriteString("  return (int)(h ^ (h >> 32));\n}\n")
	return body.String()
}

func TestFuzzInitializers(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	n := fuzzCount(12)
	base := fuzzSeedBase()
	for seed := int64(0); seed < int64(n); seed++ {
		seed := seed + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			g := &fiGen{r: rand.New(rand.NewSource(seed))}
			var funcs strings.Builder
			var names, fi []string
			for i := 0; i < 8; i++ {
				name := fmt.Sprintf("g%d", i)
				src := g.genFunc(name)
				funcs.WriteString(src)
				fi = append(fi, src)
				names = append(names, name)
			}
			batch := fuzzBatch{source: fiPrelude + g.defs.String() + funcs.String(), names: names, prefix: fiPrelude + g.defs.String(), funcs: fi}
			fuzzCompare(t, batch)
		})
	}
}

// fuzzCompare runs gcc and nyancc (both ABIs) on the batch and compares per function.
// When gcc rejects the batch (it mishandles some valid C23 initializer
// overrides), the functions are retried one by one and only those gcc accepts
// are compared; the rest are counted in fuzzGccRejected.
func fuzzCompare(t *testing.T, b fuzzBatch) {
	t.Helper()
	if gccErr != nil {
		t.Skip("gcc not available")
	}
	want, err := runGccBatch(t, b)
	ok := make([]bool, len(b.names))
	if err == nil {
		for i := range ok {
			ok[i] = true
		}
	} else {
		if b.funcs == nil {
			t.Fatalf("gcc rejected the generated program (generator bug or gcc defect): %v\n%s", err, b.source)
		}
		want = make([]int32, len(b.names))
		for i := range b.names {
			one := fuzzBatch{source: b.prefix + b.funcs[i], names: b.names[i : i+1]}
			w, err := runGccBatch(t, one)
			if err != nil {
				fuzzGccRejected++
				t.Logf("gcc rejects %s (not compared): %.300v", b.names[i], err)
				continue
			}
			want[i], ok[i] = w[0], true
		}
	}
	res, err := runNyanccBatch(t, b)
	if err != nil {
		t.Fatalf("nyancc: %v\n%s", err, b.source)
	}
	for flavor, got := range res {
		for i := range want {
			if ok[i] && got[i] != want[i] {
				t.Fatalf("nyancc(%s) %s = %d, gcc %d\n%s", flavor, b.names[i], got[i], want[i], b.source)
			}
		}
	}
}

var fuzzGccRejected int

func (g *fiGen) fname() string {
	g.nnames++
	return fmt.Sprintf("m%d", g.nnames)
}

// gcc 13 rejects an elided string literal that re-initializes a subobject
// already initialized by an earlier designator ("excess elements in char
// array initializer"); N3220 6.7.10 allows the override and the string
// initializes the next row. The expected value is worked out by hand.
func TestFuzzInitOverrideWithElidedString(t *testing.T) {
	auditRun(t, `struct T { signed char a[1]; signed char b[4][4]; };
int f(void) {
  struct T x = { .b = { "ab", "cd", "ef", { 1, 2, 3, 4 } }, .a = {}, 90, 54, 64, 4, "gh", "ij", 7, 8, 9, 10 };
  return x.b[0][0] + x.b[0][3] + x.b[1][0] + x.b[1][1] * 100 + x.b[1][2] + x.b[2][1] + x.b[3][3] + x.a[0];
}
`, 90+4+'g'+'h'*100+0+'j'+10+0)
}

// gcc 13 (but not nyancc) loses brace-elided scalars and strings that
// re-initialize subobjects initialized earlier in the same list. N3220
// 6.7.10p19 makes the later initializer win; the expected values are worked
// out by hand from the cursor rules.
func TestFuzzInitOverrideByElision(t *testing.T) {
	auditRun(t, `unsigned char x[3][3][5] = { [1] = { "\nt", { [3] = 70, 30 }, 66, 97, 1, 82, 82 },
  [0][2] = { 94, [4] = 39 }, [0] = { { 69, 34, 14, 8, 'o' } },
  9, 54, 21, 3, 73, 0, 'd', 66, 73, 101, "AA", {} };
int f(void) {
  return x[1][0][0] == 9 && x[1][1][0] == 0 && x[1][1][1] == 100 && x[1][1][4] == 101 &&
         x[1][2][0] == 65 && x[1][2][1] == 65 && x[1][2][2] == 0 && x[0][2][0] == 0 && x[0][2][4] == 0 &&
         x[0][0][4] == 'o' && x[2][0][0] == 0;
}
`, 1)
	auditRun(t, `int f(void) {
  signed char m[4][2] = { "", "", { [0] = 93, 3 }, [0] = "\n", 22, 93, 30, 48, "\na" };
  return m[0][0] == 10 && m[0][1] == 0 && m[1][0] == 22 && m[1][1] == 93 &&
         m[2][0] == 30 && m[2][1] == 48 && m[3][0] == 10 && m[3][1] == 97;
}
`, 1)
}
