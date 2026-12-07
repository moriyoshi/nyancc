package cparse

import (
	"context"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nyanjit/nyancc/frontend/ctypes"
)

func parse(t *testing.T, src string, cfg Config) *Unit {
	t.Helper()
	u, err := Parse(context.Background(), "t.c", []byte(src), cfg)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestCodeTable(t *testing.T) {
	codes := map[string]string{}
	for _, r := range Codes() {
		if prev, dup := codes[r.Code]; dup {
			t.Errorf("code %s is used by %s and %s", r.Code, prev, r.Name)
		}
		codes[r.Code] = r.Name
	}
	for _, r := range errorRules {
		if got := CodeOf(r.Example); got != r.Code {
			t.Errorf("rule %s (%s): example %q is classified %s", r.Code, r.Name, r.Example, got)
		}
	}
	for _, r := range warningRules {
		if got := WarningCodeOf(r.Example); got != r.Code {
			t.Errorf("rule %s (%s): example %q is classified %s", r.Code, r.Name, r.Example, got)
		}
		// The code of a warning follows the -W name of ClassifyWarning.
		if got := ClassifyWarning(r.Example); got != r.Name {
			t.Errorf("rule %s: ClassifyWarning(%q) = %q, want %q", r.Code, r.Example, got, r.Name)
		}
	}
	if CodeOf("something nobody wrote a rule for") != CodeUnclassified || WarningCodeOf("odd") != CodeUnclassifiedWarning {
		t.Error("unknown messages must get the generic codes")
	}
	t.Logf("%d codes", len(Codes()))
}

func TestSymbols(t *testing.T) {
	src := `
#define N 4
typedef unsigned long size_t;
typedef size_t len_t;
enum Color { RED, GREEN = 5, BLUE };
struct P { char c; long long x; int b : 3; int tail[]; };
const int answer = 6 * 7;
static double pi = 3.5;
char greeting[] = "hello";
extern int counter;
int add(int a, int b);
static inline int twice(int x) { return x * 2; }
[[noreturn]] void die(const char *msg, ...);
int array[N];
_Thread_local int tls;
`
	u := parse(t, src, Config{NoStandardHeaders: true, Standard: GNU23})
	if len(u.Diagnostics) != 0 || !u.Complete {
		t.Fatalf("diagnostics: %v", u.Diagnostics)
	}
	byName := func(name string) Symbol {
		s, ok := u.Lookup(name)
		if !ok {
			s, ok = u.LookupTag(name)
		}
		if !ok {
			t.Fatalf("no symbol %q", name)
		}
		return s
	}
	if s := byName("len_t"); s.Kind != TypedefSymbol || s.TypedefOf != "size_t" || s.Type.Kind() != ctypes.ULong {
		t.Errorf("len_t: %+v", s)
	}
	if s := byName("Color"); s.Kind != TagSymbol || s.Type.Kind() != ctypes.Enum || len(s.Type.Constants()) != 3 || s.Type.Constants()[2].Value.Int64() != 6 {
		t.Errorf("Color: %+v", s)
	}
	if s := byName("GREEN"); s.Kind != EnumeratorSymbol || s.Const == nil || s.Const.Int.Int64() != 5 || s.Enum.Tag() != "Color" {
		t.Errorf("GREEN: %+v", s)
	}
	if s := byName("P"); s.Type.Size() != 24 || !s.Type.HasFlexibleArray() || !s.Type.Members()[3].Flexible {
		t.Errorf("P: %v size %d members %+v", s.Type, s.Type.Size(), s.Type.Members())
	}
	if s := byName("answer"); s.Const == nil || s.Const.Int.Int64() != 42 || !s.HasInitializer || !s.Defined {
		t.Errorf("answer: %+v", s)
	}
	if s := byName("pi"); s.Storage != StorageStatic || s.Linkage != InternalLinkage || s.Const.FloatBits != 53 {
		t.Errorf("pi: %+v", s)
	}
	if s := byName("greeting"); s.Const == nil || s.Const.String != "hello" || s.Type.String() != "char [6]" {
		t.Errorf("greeting: %+v", s)
	}
	if s := byName("counter"); s.Defined || s.Storage != StorageExtern {
		t.Errorf("counter: %+v", s)
	}
	if s := byName("add"); s.Defined || s.Func == nil || s.Func.Params[1].Name != "b" || s.Type.String() != "int (int, int)" {
		t.Errorf("add: %+v", s)
	}
	if s := byName("twice"); !s.Defined || !s.Func.Inline || s.Storage != StorageStatic || !s.Func.DefinitionPos.IsValid() {
		t.Errorf("twice: %+v", s)
	}
	if s := byName("die"); !s.Func.Noreturn || !s.Func.Variadic || len(s.Attributes) != 1 || s.Attributes[0].Name != "noreturn" {
		t.Errorf("die: %+v", s)
	}
	if s := byName("tls"); !s.ThreadLocal {
		t.Errorf("tls: %+v", s)
	}
	if s := byName("array"); s.Type.String() != "int [4]" {
		t.Errorf("array: %v", s.Type)
	}
	// Translation order: the symbols are in source order.
	var lines []int
	for _, s := range u.Symbols() {
		lines = append(lines, s.Pos.Line)
	}
	if !sort.IntsAreSorted(lines) {
		t.Errorf("symbols are not in source order: %v", lines)
	}
	var fns []string
	for f := range u.Functions() {
		fns = append(fns, f.Name)
	}
	if strings.Join(fns, " ") != "add twice die" {
		t.Errorf("Functions() = %v", fns)
	}
	// Macros and tokens.
	macros := u.Macros()
	var found bool
	for _, m := range macros {
		if m.Name == "N" {
			found = !m.Predefined && m.Body == "4" && m.Pos.Line == 2
		}
		if m.Name == "__linux__" && !m.Predefined {
			t.Error("__linux__ must be predefined")
		}
	}
	if !found {
		t.Error("macro N not found with its position")
	}
	var arrayTok *Token
	toks := u.Tokens()
	for i := range toks {
		if toks[i].Text == "4" && toks[i].Pos.Line == 14 {
			arrayTok = &toks[i]
		}
	}
	if arrayTok == nil || len(arrayTok.Expansion) != 1 || arrayTok.Expansion[0].Macro != "N" || arrayTok.Expansion[0].Pos.Line != 14 {
		t.Errorf("expansion of N: %+v", arrayTok)
	}
}

func TestDiagnostics(t *testing.T) {
	inc := fstest.MapFS{"inner.h": {Data: []byte("#include \"nothere.h\"\n")}}
	for _, tc := range []struct {
		name, src string
		code      string
		line      int
		message   string
		note      string
	}{
		{"syntax", "int ok;\nint bad = ;\n", "E0504", 2, `expected an expression`, ""},
		{"unknown identifier", "int f(void) { return nope; }", "E0303", 1, `unknown identifier "nope"`, ""},
		{"conflict", "int f(int);\nlong f(int);\n", "E0301", 2, `conflicting`, ""},
		{"include", "#include \"inner.h\"\n", "E0201", 1, `include file "nothere.h" not found`, "in file included from"},
		{"macro note", "#define BAD [[noreturn]]\nBAD int obj;\n", "E0801", 2, "noreturn attribute", "in expansion of macro BAD"},
		{"static assert", "_Static_assert(sizeof(int) == 8, \"int is not 8\");", "E0703", 1, "static assertion failed: int is not 8", ""},
		{"directive", "#if 1\n", "E0203", 1, "unterminated conditional group", ""},
		{"error directive", "#error stop here\n", "E0204", 1, "#error stop here", ""},
	} {
		u := parse(t, tc.src, Config{NoStandardHeaders: true, SourceDir: inc})
		if u.Complete || !u.HasErrors() {
			t.Errorf("%s: no error: %v", tc.name, u.Diagnostics)
			continue
		}
		d := u.Diagnostics[len(u.Diagnostics)-1]
		if d.Severity != Error || d.Code != tc.code || d.Pos.Line != tc.line || !strings.Contains(d.Message, tc.message) {
			t.Errorf("%s: %v (want %s at line %d containing %q)", tc.name, d, tc.code, tc.line, tc.message)
		}
		if strings.Contains(d.Message, "integer function") {
			t.Errorf("%s: internal prefix in %q", tc.name, d.Message)
		}
		if tc.note != "" {
			var ok bool
			for _, n := range d.Notes {
				ok = ok || strings.Contains(n.Message, tc.note)
			}
			if !ok {
				t.Errorf("%s: no note %q in %+v", tc.name, tc.note, d.Notes)
			}
		}
	}
	// Warnings, with the policy.
	src := "#warning careful\n[[deprecated(\"use new\")]] int old;\nint use = sizeof(old);\nint f(void) { return old; }\n"
	u := parse(t, src, Config{NoStandardHeaders: true})
	var codes []string
	for _, d := range u.Diagnostics {
		codes = append(codes, fmt.Sprintf("%s:%s:%s", d.Severity, d.Code, d.Option))
	}
	if got := strings.Join(codes, " "); got != "warning:W0101:cpp warning:W0102:deprecated-declarations warning:W0102:deprecated-declarations" {
		t.Errorf("warnings: %s\n%v", got, u.Diagnostics)
	}
	u = parse(t, src, Config{NoStandardHeaders: true, Warnings: WarningPolicy{Error: true}})
	if !u.HasErrors() || u.Diagnostics[0].Severity != Error || u.Diagnostics[0].Code != "W0101" {
		t.Errorf("-Werror: %v", u.Diagnostics)
	}
	u = parse(t, src, Config{NoStandardHeaders: true, Warnings: WarningPolicy{Suppress: true}})
	if len(u.Diagnostics) != 0 {
		t.Errorf("-w: %v", u.Diagnostics)
	}
	var streamed []Diagnostic
	u = parse(t, src, Config{NoStandardHeaders: true, Warn: func(d Diagnostic) { streamed = append(streamed, d) }})
	if len(streamed) != len(u.Diagnostics) || len(streamed) == 0 {
		t.Errorf("Warn callback saw %d of %d", len(streamed), len(u.Diagnostics))
	}
}

func TestIncludeRoots(t *testing.T) {
	src := fstest.MapFS{"local.h": {Data: []byte("int from_source_dir;\n#include \"sibling.h\"\n")}, "sub/deep.h": {Data: []byte("int deep; \n#include \"../local.h\"\n")},
		"sibling.h": {Data: []byte("int sibling;\n")}, "esc.h": {Data: []byte("#include \"../outside.h\"\n")}}
	quote := fstest.MapFS{"q.h": {Data: []byte("int from_quote;\n")}}
	inc := fstest.MapFS{"i.h": {Data: []byte("int from_include;\n#include <s.h>\n")}}
	sys := fstest.MapFS{"s.h": {Data: []byte("int from_system;\n#define __INT_MAX__ 1\n")}}
	cfg := Config{SourceDir: src, Quote: []fs.FS{quote}, Include: []fs.FS{inc}, System: []fs.FS{sys}, NoStandardHeaders: true}
	u := parse(t, "#include \"sub/deep.h\"\n#include \"q.h\"\n#include <i.h>\n#include <stdint.h>\n", cfg)
	if !u.HasErrors() || !strings.Contains(u.Diagnostics[len(u.Diagnostics)-1].Message, `"stdint.h" not found`) {
		t.Fatalf("with NoStandardHeaders: %v", u.Diagnostics)
	}
	// ../outside.h from the source directory leaves its root.
	u = parse(t, "#include \"esc.h\"\n", cfg)
	if d := u.Diagnostics; len(d) == 0 || !strings.Contains(d[len(d)-1].Message, "leaves the include root") {
		t.Fatalf("..: %v", d)
	}
	u = parse(t, "#include \"sub/deep.h\"\n", cfg)
	if len(u.Diagnostics) != 0 {
		t.Fatalf("sub/../local.h: %v", u.Diagnostics)
	}
	var names []string
	for s := range u.Objects() {
		names = append(names, s.Name+"@"+s.Pos.File)
	}
	if got := strings.Join(names, " "); got != "deep@sub/deep.h from_source_dir@local.h sibling@sibling.h" {
		t.Errorf("objects: %s", got)
	}
	u = parse(t, "#include \"q.h\"\n#include <i.h>\n", cfg)
	names = nil
	for s := range u.Objects() {
		names = append(names, s.Name+"@"+s.Pos.File)
	}
	if got := strings.Join(names, " "); got != "from_quote@quote0/q.h from_include@include0/i.h from_system@system0/s.h" {
		t.Errorf("roots: %s (%v)", got, u.Diagnostics)
	}
	// The bundled headers are on by default and are system headers.
	u = parse(t, "#include <stdint.h>\nuint64_t x; int_least8_t y;", Config{})
	if len(u.Diagnostics) != 0 {
		t.Fatalf("stdint: %v", u.Diagnostics)
	}
	if s, _ := u.Lookup("x"); s.Type.Kind() != ctypes.ULong {
		t.Errorf("x: %v", s.Type)
	}
}

func TestPreprocess(t *testing.T) {
	src := "#define ADD(a, b) ((a) + (b))\n#define TWO ADD(1, 1)\nint x = TWO;\n#if defined(FEATURE) && FEATURE > 1\nint y;\n#endif\n"
	p, err := Preprocess(context.Background(), "p.c", []byte(src), Config{NoStandardHeaders: true, Macros: []Macro{Define("FEATURE=2")}, Freestanding: true})
	if err != nil || len(p.Diagnostics) != 0 {
		t.Fatalf("%v %v", err, p.Diagnostics)
	}
	var text []string
	var expanded []Token
	for _, tok := range p.Tokens() {
		text = append(text, tok.Text)
		if len(tok.Expansion) > 0 {
			expanded = append(expanded, tok)
		}
	}
	if got := strings.Join(text, " "); got != "int x = ( ( 1 ) + ( 1 ) ) ; int y ;" {
		t.Errorf("tokens: %s", got)
	}
	// "1" came out of ADD, which was invoked by TWO: innermost first.
	if len(expanded) == 0 || len(expanded[3].Expansion) != 2 || expanded[3].Expansion[0].Macro != "ADD" || expanded[3].Expansion[1].Macro != "TWO" {
		t.Errorf("expansion chain: %+v", expanded)
	}
	var add, feature, hosted *MacroDef
	for _, m := range p.Macros() {
		m := m
		switch m.Name {
		case "ADD":
			add = &m
		case "FEATURE":
			feature = &m
		case "__STDC_HOSTED__":
			hosted = &m
		}
	}
	if add == nil || !add.Function || len(add.Params) != 2 || add.Body != "((a) + (b))" || add.Pos.Line != 1 || add.Predefined {
		t.Errorf("ADD: %+v", add)
	}
	if feature == nil || feature.Body != "2" || feature.Pos.File != "<command line>" {
		t.Errorf("FEATURE: %+v", feature)
	}
	if hosted == nil || hosted.Body != "0" || !hosted.Predefined {
		t.Errorf("__STDC_HOSTED__: %+v", hosted)
	}
	// An error leaves no tokens.
	p, _ = Preprocess(context.Background(), "p.c", []byte("#if 1\n"), Config{})
	if len(p.Tokens()) != 0 || len(p.Diagnostics) != 1 || p.Diagnostics[0].Code != "E0203" {
		t.Errorf("unterminated: %v", p.Diagnostics)
	}
}

func TestConfigOptions(t *testing.T) {
	// GNU extensions are gated by the standard.
	gnu := "#define LOG(fmt, args...) fmt args\nint x = 1;;\n"
	if u := parse(t, gnu, Config{NoStandardHeaders: true}); !u.HasErrors() {
		t.Error("strict C23 accepted named variadic macro parameters")
	}
	if u := parse(t, gnu, Config{NoStandardHeaders: true, Standard: GNU23}); u.HasErrors() {
		t.Errorf("gnu23: %v", u.Diagnostics)
	}
	// -D, -U, -undef, hosted.
	src := "#ifdef __linux__\nint linux_target;\n#endif\nint hosted = __STDC_HOSTED__;\nint v = VALUE;\n"
	u := parse(t, src, Config{NoStandardHeaders: true, Macros: []Macro{Define("VALUE=3")}})
	if s, _ := u.Lookup("hosted"); s.Const == nil || s.Const.Int.Int64() != 1 {
		t.Errorf("hosted: %+v", s)
	}
	if _, ok := u.Lookup("linux_target"); !ok {
		t.Error("platform macros missing")
	}
	u = parse(t, src, Config{NoStandardHeaders: true, NoPlatformMacros: true, Freestanding: true, Macros: []Macro{Define("VALUE=3"), Undefine("VALUE"), Define("VALUE=4")}})
	if _, ok := u.Lookup("linux_target"); ok {
		t.Error("-undef kept __linux__")
	}
	if s, _ := u.Lookup("hosted"); s.Const.Int.Int64() != 0 {
		t.Error("freestanding")
	}
	if s, _ := u.Lookup("v"); s.Const.Int.Int64() != 4 {
		t.Errorf("macros in order: %+v", s.Const)
	}
	// Forced includes, and the date and time.
	dir := fstest.MapFS{"force.h": {Data: []byte("int forced;\n")}}
	u = parse(t, "const char *when = __DATE__ \" \" __TIME__;\n", Config{NoStandardHeaders: true, SourceDir: dir, ForcedIncludes: []string{"force.h"}, Time: time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)})
	if _, ok := u.Lookup("forced"); !ok || len(u.Diagnostics) != 0 {
		t.Errorf("forced: %v", u.Diagnostics)
	}
	if u.Symbols()[0].Name != "forced" {
		t.Errorf("a forced include comes first: %v", u.Symbols()[0].Name)
	}
	for _, tok := range u.Tokens() {
		if tok.Kind == StringToken && strings.Contains(tok.Text, "2030") {
			return
		}
	}
	t.Error("Config.Time is not used for __DATE__")
}

func TestTargetsParseAndLayout(t *testing.T) {
	src := "struct S { char c; long long x; double d; void *p; long l; };\nunsigned long sz = sizeof(struct S);\n"
	want := map[string]string{"amd64": "40/8", "arm64": "40/8", "riscv64": "40/8", "loong64": "40/8", "ppc64le": "40/8", "386": "28/4"}
	for _, arch := range ctypes.Targets() {
		target, _ := ctypes.TargetFor(arch)
		u := parse(t, src, Config{Target: target, NoStandardHeaders: true})
		s, _ := u.LookupTag("S")
		if got := fmt.Sprintf("%d/%d", s.Type.Size(), s.Type.Align()); got != want[arch] {
			t.Errorf("%s: %s, want %s (%v)", arch, got, want[arch], u.Diagnostics)
		}
		if sz, _ := u.Lookup("sz"); sz.Const == nil || sz.Const.Int.Int64() != s.Type.Size() {
			t.Errorf("%s: sizeof %+v", arch, sz.Const)
		}
	}
}
