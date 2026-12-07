package nyancc

// Round 5 attribute fuzzer. Random [[attributes]] are placed on random
// declarations, statements and labels; a model of N3220 6.7.13 (which
// entities each standard attribute may appertain to, which argument clauses
// are allowed, that unknown attributes are ignored) decides whether the
// translation unit must be accepted or diagnosed, and nyancc must agree. gcc does
// not diagnose most of these (it warns), so it is not the oracle here.

import (
	"math/rand"
	"strings"
	"testing"
)

type faAttr struct {
	text   string
	std    string // normalised standard name, empty for vendor or unknown
	syntax bool   // false when the argument clause or token is malformed
}

type faSite struct {
	entity string
}

// which standard attributes may appertain to which entities
var faAllowed = map[string]map[string]bool{
	"deprecated":   {"obj": true, "func": true, "tag": true, "member": true, "enumerator": true, "typedef": true, "param": true},
	"maybe_unused": {"obj": true, "func": true, "tag": true, "member": true, "enumerator": true, "typedef": true, "label": true, "param": true},
	"nodiscard":    {"func": true, "tag": true},
	"noreturn":     {"func": true},
	"unsequenced":  {"ftype": true},
	"reproducible": {"ftype": true},
	"fallthrough":  {"switchnull": true},
}

func (g *fdGen) attr() faAttr {
	pick := func(a ...faAttr) faAttr { return a[g.pick(len(a))] }
	s := func(text, std string) faAttr { return faAttr{text, std, true} }
	bad := func(text, std string) faAttr { return faAttr{text, std, false} }
	return pick(
		s("deprecated", "deprecated"), s("deprecated(\"why\")", "deprecated"), s("deprecated(\"a\" \"b\")", "deprecated"), s("__deprecated__", "deprecated"), s("__deprecated__(\"x\")", "deprecated"),
		bad("deprecated(1)", "deprecated"), bad("deprecated(x)", "deprecated"), bad("deprecated()", "deprecated"), bad("deprecated(\"a\", \"b\")", "deprecated"),
		s("maybe_unused", "maybe_unused"), s("__maybe_unused__", "maybe_unused"), bad("maybe_unused(\"x\")", "maybe_unused"), bad("maybe_unused()", "maybe_unused"),
		s("nodiscard", "nodiscard"), s("nodiscard(\"use\")", "nodiscard"), s("__nodiscard__", "nodiscard"), bad("nodiscard(2)", "nodiscard"),
		s("noreturn", "noreturn"), s("_Noreturn", "noreturn"), s("__noreturn__", "noreturn"), bad("noreturn(1)", "noreturn"), bad("_Noreturn(\"x\")", "noreturn"),
		s("unsequenced", "unsequenced"), s("reproducible", "reproducible"), s("__unsequenced__", "unsequenced"), bad("reproducible(1)", "reproducible"),
		s("fallthrough", "fallthrough"), s("__fallthrough__", "fallthrough"), bad("fallthrough(1)", "fallthrough"),
		s("gnu::unused", ""), s("gnu::unknown_attr", ""), s("vendor::thing(1, (2, [3]), {4})", ""), s("gnu::__unused__", ""), s("__gnu__::unused", ""), s("gnu::noinline", ""), s("gnu::deprecated", ""), s("gnu::noreturn", ""),
		bad("unknown_plain", ""), bad("unknown_plain(1 2 3)", ""), bad("__x__", ""), // 6.7.13.2p2: an unprefixed token must be a standard attribute
		bad("gnu::", ""), bad("::x", ""), bad("a::b::c", ""), bad("vendor::t(", ""), bad("1abc", ""),
	)
}

// site describes where an attribute sits and the entity it appertains to.
type faCtx struct {
	name string
	// build returns the declaration and body text for the attributes given and
	// the entities in order of the attributes
	n        int
	entities []string
	decl     string // with %s for each attribute list "[[...]]"
	body     string
	switchOK bool
}

var faContexts = []faCtx{
	{name: "var-before", n: 1, entities: []string{"obj"}, decl: "%s int v;\n"},
	{name: "var-after", n: 1, entities: []string{"obj"}, decl: "int v %s;\n"},
	{name: "func-before", n: 1, entities: []string{"func"}, decl: "%s void fn(void);\n"},
	{name: "func-ftype", n: 1, entities: []string{"ftype"}, decl: "void fn(void) %s;\n"},
	{name: "func-declid", n: 1, entities: []string{"func"}, decl: "void fn %s (void) { }\n"},
	{name: "func-def-before", n: 1, entities: []string{"func"}, decl: "%s void fn(void) { }\n"},
	{name: "struct", n: 3, entities: []string{"tag", "member", "member"}, decl: "struct %s S { int a %s; %s int b; };\n"},
	{name: "enum", n: 3, entities: []string{"tag", "enumerator", "enumerator"}, decl: "enum %s E { A %s, B %s = 3 };\n"},
	{name: "typedef-before", n: 1, entities: []string{"typedef"}, decl: "%s typedef int T;\n"},
	{name: "typedef-type", n: 1, entities: []string{"type"}, decl: "typedef int %s T;\n"},
	{name: "type-spec", n: 1, entities: []string{"type"}, decl: "int %s v;\n"},
	{name: "param", n: 1, entities: []string{"param"}, decl: "int fn(%s int p) { return p; }\n"},
	{name: "switch-null", n: 1, entities: []string{"switchnull"}, body: "  switch (1) { case 1: H(1); %s; case 2: H(2); }\n"},
	{name: "switch-null-default", n: 1, entities: []string{"switchnull"}, body: "  switch (1) { case 1: H(1); %s; default: H(2); }\n"},
	{name: "null-stmt", n: 1, entities: []string{"attrdecl"}, body: "  %s ;\n"},
	{name: "expr-stmt", n: 1, entities: []string{"stmt"}, body: "  %s H(1);\n"},
	{name: "block-stmt", n: 1, entities: []string{"stmt"}, body: "  %s { H(1); }\n"},
	{name: "if-stmt", n: 1, entities: []string{"stmt"}, body: "  %s if (1) H(2);\n"},
	{name: "loop-stmt", n: 1, entities: []string{"stmt"}, body: "  %s for (;0;) ;\n"},
	{name: "label", n: 1, entities: []string{"label"}, body: "  goto L;\n  %s L: H(1);\n"},
	{name: "local-var", n: 2, entities: []string{"obj", "obj"}, body: "  int x %s = 1; %s int y = 2; H(x + y);\n"},
	{name: "union-tag", n: 2, entities: []string{"tag", "type"}, decl: "union %s U { int a; } %s u;\n"},
	{name: "multi-decl", n: 2, entities: []string{"obj", "obj"}, decl: "int v1 %s, v2 %s;\n"},
	{name: "empty", n: 0, entities: nil, decl: "[[]] int e; int [[]] f; [[]] [[]] int g;\n%s%s", body: ""},
	{name: "array", n: 1, entities: []string{"type"}, body: "  int arr[3] %s; H(sizeof arr);\n"},
	{name: "ptr-decl", n: 1, entities: []string{"type"}, decl: "int * %s p;\n"},
}

func faValid(a faAttr, entity string) bool {
	if !a.syntax {
		return false
	}
	if a.std == "" {
		return true
	}
	if entity == "any" {
		return false
	}
	return faAllowed[a.std][entity]
}

func TestFuzzAttributes(t *testing.T) {
	requireJITHost(t)
	n := fuzzCount(12)
	base := fuzzSeedBase()
	g := &fdGen{r: rand.New(rand.NewSource(base + 160000))}
	count, accepted := 0, 0
	for i := 0; i < n*12; i++ {
		ctx := faContexts[g.pick(len(faContexts))]
		var attrs []faAttr
		var lists []any
		valid := true
		for k := 0; k < ctx.n; k++ {
			var list []string
			na := g.pick(3)
			if na == 0 && g.pick(3) != 0 {
				na = 1
			}
			for j := 0; j < na; j++ {
				a := g.attr()
				attrs = append(attrs, a)
				list = append(list, a.text)
				if !faValid(a, ctx.entities[k]) {
					valid = false
				}
			}
			lists = append(lists, "[["+strings.Join(list, ", ")+"]]")
		}
		src := fdPrelude
		decl := strings.ReplaceAll(ctx.decl, "%s", "\x00")
		if ctx.name == "empty" {
			decl = "[[]] int e; int [[]] f; [[]] [[]] int g;\n"
		}
		var di, bi int
		fill := func(tmpl string, from *int) string {
			var b strings.Builder
			for _, c := range tmpl {
				if c == 0 {
					b.WriteString(lists[*from].(string))
					*from++
				} else {
					b.WriteRune(c)
				}
			}
			return b.String()
		}
		src += fill(decl, &di)
		body := strings.ReplaceAll(ctx.body, "%s", "\x00")
		src += "int f0(void) {\n  unsigned long long h = 1;\n" + fill(body, &bi) + "  return (int)h;\n}\n"
		if strings.Contains(ctx.name, "label") {
			// the label needs the goto's function; already inside
		}
		count++
		err := fgCompileNyancc(src)
		if valid && err != nil {
			t.Errorf("%s: valid program rejected: %v\n%s", ctx.name, err, src)
		}
		if !valid && err == nil {
			t.Errorf("%s: invalid program accepted (attrs %v)\n%s", ctx.name, attrs, src)
		}
		if err == nil {
			accepted++
		}
	}
	t.Logf("%d attribute programs, %d accepted", count, accepted)
}
