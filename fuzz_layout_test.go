package nyancc

// Round 5 layout fuzzer: random struct and union declarations (every scalar
// type, arrays, nested and anonymous records, bit-fields of several types
// including unnamed and zero-width, flexible array members, _Alignas members,
// #pragma pack) are dumped as sizeof, _Alignof, offsetof and the byte image of
// each bit-field set to all ones; the dump hash must equal gcc's.

import (
	"fmt"
	"math/rand"
	"os"
	"strings"
	"testing"
)

type flMember struct {
	decl   string // declaration text without the trailing semicolon
	name   string // empty for unnamed bit-fields and anonymous records
	bits   int    // bit-field width, -1 when not a bit-field
	signed bool
	flex   bool
	anon   *flRec // anonymous struct/union member
	typ    string // base type for sizeof of a named member
	arr    int
}

type flRec struct {
	name    string
	union   bool
	mem     []flMember
	pack    int // 0: none
	hasFlex bool
}

var flScalars = []string{"char", "signed char", "unsigned char", "short", "unsigned short", "int", "unsigned", "long", "unsigned long", "long long", "unsigned long long", "float", "double", "long double", "bool", "void *", "int *", "double _Complex", "float _Complex", "enum FS", "enum FU", "wchar_t", "unsigned __int128"}
var flBitTypes = []string{"int", "unsigned", "signed char", "unsigned char", "char", "short", "unsigned short", "long", "unsigned long", "long long", "unsigned long long", "bool", "enum FS", "enum FU"}
var flBitWidth = map[string]int{"int": 32, "unsigned": 32, "signed char": 8, "unsigned char": 8, "char": 8, "short": 16, "unsigned short": 16, "long": 64, "unsigned long": 64, "long long": 64, "unsigned long long": 64, "bool": 1, "enum FS": 16, "enum FU": 8}

type flGen struct {
	r      *rand.Rand
	recs   []*flRec
	out    strings.Builder
	uid    int
	nested int
}

func (g *flGen) pick(n int) int { return g.r.Intn(n) }

func (g *flGen) scalar() string {
	for {
		s := flScalars[g.pick(len(flScalars))]
		if s == "unsigned __int128" || s == "wchar_t" && g.pick(2) == 0 {
			continue
		}
		return s
	}
}

func (g *flGen) alignas() string {
	// explicit alignments may only raise the natural alignment
	return []string{"_Alignas(16) ", "alignas(long double) ", "_Alignas(32) ", "alignas(16) "}[g.pick(4)]
}

func (g *flGen) newRec(depth int, union bool, anonymous bool) *flRec {
	g.uid++
	r := &flRec{name: fmt.Sprintf("R%d", g.uid), union: union}
	n := 1 + g.pick(6)
	for i := 0; i < n; i++ {
		g.uid++
		name := fmt.Sprintf("m%d", g.uid)
		switch k := g.pick(14); {
		case k < 5:
			t := g.scalar()
			if g.pick(5) == 0 && r.pack == 0 {
				a := g.alignas()
				// alignas on a member of a packed record behaves per gcc; keep it
				r.mem = append(r.mem, flMember{decl: a + t + " " + name, name: name, bits: -1, typ: t})
				continue
			}
			r.mem = append(r.mem, flMember{decl: t + " " + name, name: name, bits: -1, typ: t})
		case k < 7:
			t := g.scalar()
			n := 1 + g.pick(5)
			r.mem = append(r.mem, flMember{decl: fmt.Sprintf("%s %s[%d]", t, name, n), name: name, bits: -1, typ: t, arr: n})
		case k < 11:
			t := flBitTypes[g.pick(len(flBitTypes))]
			w := flBitWidth[t]
			bits := 1 + g.pick(w)
			if t == "bool" {
				bits = 1
			}
			signed := !strings.Contains(t, "unsigned") && t != "bool" && t != "char" && t != "enum FU" && t != "unsigned"
			if t == "int" || t == "short" || t == "long" || t == "long long" || t == "signed char" || t == "enum FS" {
				signed = true
			}
			if signed && bits < 1 {
				bits = 1
			}
			switch g.pick(8) {
			case 0: // unnamed
				r.mem = append(r.mem, flMember{decl: fmt.Sprintf("%s : %d", t, bits), bits: bits, typ: t})
			case 1: // zero width
				r.mem = append(r.mem, flMember{decl: fmt.Sprintf("%s : 0", t), bits: 0, typ: t})
			default:
				r.mem = append(r.mem, flMember{decl: fmt.Sprintf("%s %s : %d", t, name, bits), name: name, bits: bits, signed: signed, typ: t})
			}
		case k < 12 && depth > 0:
			var inner *flRec
			if len(g.recs) > 0 && g.pick(2) == 0 {
				for tries := 0; tries < 5; tries++ {
					c := g.recs[g.pick(len(g.recs))]
					if !c.hasFlex {
						inner = c
						break
					}
				}
			}
			if inner == nil {
				g.nested++
				inner = g.newRec(depth-1, g.pick(3) == 0, false)
				g.nested--
			}
			kw := "struct"
			if inner.union {
				kw = "union"
			}
			r.mem = append(r.mem, flMember{decl: fmt.Sprintf("%s %s %s", kw, inner.name, name), name: name, bits: -1})
		case k < 13 && depth > 0:
			// anonymous struct or union member
			g.nested++
			inner := g.newRec(depth-1, g.pick(2) == 0, true)
			g.nested--
			r.mem = append(r.mem, flMember{bits: -1, anon: inner})
		default:
			t := g.scalar()
			r.mem = append(r.mem, flMember{decl: t + " " + name, name: name, bits: -1, typ: t})
		}
	}
	named := false
	for _, m := range r.mem {
		if m.name != "" || m.anon != nil {
			named = true
		}
	}
	if !named {
		g.uid++
		name := fmt.Sprintf("m%d", g.uid)
		r.mem = append(r.mem, flMember{decl: "int " + name, name: name, bits: -1, typ: "int"})
	}
	if !union && !anonymous && g.nested == 0 && g.pick(5) == 0 && len(r.mem) > 0 {
		hasNamed := false
		for _, m := range r.mem {
			if m.name != "" || m.anon != nil {
				hasNamed = true
			}
		}
		if hasNamed {
			g.uid++
			r.mem = append(r.mem, flMember{decl: fmt.Sprintf("%s fl%d[]", g.scalar(), g.uid), name: fmt.Sprintf("fl%d", g.uid), bits: -1, flex: true})
			r.hasFlex = true
		}
	}
	if !anonymous {
		g.recs = append(g.recs, r)
	}
	return r
}

func (r *flRec) def(b *strings.Builder, indent string, tag bool) {
	kw := "struct"
	if r.union {
		kw = "union"
	}
	if tag {
		fmt.Fprintf(b, "%s%s %s {\n", indent, kw, r.name)
	} else {
		fmt.Fprintf(b, "%s%s {\n", indent, kw)
	}
	for _, m := range r.mem {
		if m.anon != nil {
			m.anon.def(b, indent+"  ", false)
			b.WriteString(indent + "  ;\n")
			continue
		}
		fmt.Fprintf(b, "%s  %s;\n", indent, m.decl)
	}
	fmt.Fprintf(b, "%s}", indent)
}

// members lists the accessible named members, flattening anonymous records.
func (r *flRec) members() []flMember {
	var out []flMember
	for _, m := range r.mem {
		if m.anon != nil {
			out = append(out, m.anon.members()...)
			continue
		}
		out = append(out, m)
	}
	return out
}

func (g *flGen) dump(r *flRec, b *strings.Builder) {
	kw := "struct"
	if r.union {
		kw = "union"
	}
	t := kw + " " + r.name
	fmt.Fprintf(b, "  h = hb(h, sizeof(%s)); h = hb(h, _Alignof(%s));\n", t, t)
	for _, m := range r.members() {
		if m.name == "" || m.bits == 0 && m.name == "" {
			continue
		}
		if m.bits >= 0 {
			// the byte image with only this field set to all ones, and the
			// value read back
			// -1 sets every bit of the field whatever its signedness
			fmt.Fprintf(b, "  { %s x; memset(&x, 0, sizeof x); x.%s = -1; h = hbytes(h, &x, sizeof x); h = hb(h, (unsigned long long)(long long)x.%s); }\n", t, m.name, m.name)
			continue
		}
		fmt.Fprintf(b, "  h = hb(h, offsetof(%s, %s));\n", t, m.name)
		if !m.flex {
			fmt.Fprintf(b, "  h = hb(h, sizeof(((%s *)0)->%s)); h = hb(h, _Alignof(typeof(((%s *)0)->%s)));\n", t, m.name, t, m.name)
		}
	}
}

func TestFuzzLayout(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	n := fuzzCount(8)
	base := fuzzSeedBase()
	st := &fzxStats{}
	for seed := int64(0); seed < int64(n); seed++ {
		seed := seed + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			g := &flGen{r: rand.New(rand.NewSource(seed + 120000))}
			var defs strings.Builder
			defs.WriteString(`#include <stddef.h>
#include <string.h>
#include <stdbool.h>
#include <stdalign.h>
enum FS : short { FS_A, FS_B };
enum FU : unsigned char { FU_A, FU_B };
static unsigned long long hb(unsigned long long h, unsigned long long v) { return h * 1099511628211ull + v; }
static unsigned long long hbytes(unsigned long long h, const void *p, size_t n) { const unsigned char *c = p; for (size_t i = 0; i < n; i++) h = hb(h, c[i]); return h; }
`)
			var names []string
			var fns strings.Builder
			emitted := 0
			nfn, nrec := 5, 3
			if os.Getenv("NYANCC_FUZZ_ONE") != "" {
				nfn, nrec = 40, 1
			}
			for i := 0; i < nfn; i++ {
				var body strings.Builder
				for k := 0; k < nrec; k++ {
					top := g.newRec(2, g.pick(4) == 0, false)
					for _, r := range g.recs[emitted:] {
						pack := 0
						if g.pick(4) == 0 {
							pack = []int{1, 2, 4, 8}[g.pick(4)]
						}
						if pack != 0 {
							if g.pick(2) == 0 {
								fmt.Fprintf(&defs, "#pragma pack(push, %d)\n", pack)
							} else {
								fmt.Fprintf(&defs, "#pragma pack(push)\n#pragma pack(%d)\n", pack)
							}
						}
						r.def(&defs, "", true)
						defs.WriteString(";\n")
						if pack != 0 {
							defs.WriteString("#pragma pack(pop)\n")
						}
					}
					emitted = len(g.recs)
					g.dump(top, &body)
				}
				name := fmt.Sprintf("f%d", i)
				fmt.Fprintf(&fns, "int %s(void) {\n  unsigned long long h = 14695981039346656037ull;\n%s  return (int)(h ^ (h >> 32));\n}\n", name, body.String())
				names = append(names, name)
			}
			src := defs.String() + fns.String()
			fzxCompare(t, st, fuzzBatch{source: src, names: names}, "")
		})
	}
	st.report(t, "layout")
}
