package frontend

// Exact source locations: every token carries the physical file, byte offset
// and length of its spelling, independent of #line, line splicing, CRLF and
// BOM handling, and tokens produced by macro expansion keep the spelling
// location in the definition plus a record of the expansion site.

import (
	"io/fs"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"
	"unsafe"
)

func locPreprocess(t *testing.T, source string, files fs.FS) ([]PpToken, *sourceMap) {
	t.Helper()
	tokens, m, err := PreprocessSourceMap(source, SourceOptions{Name: "main.c", IncludeFS: files}, HostTarget())
	if err != nil {
		t.Fatal(err)
	}
	return tokens, m
}

// locFind returns the nth token (0-based) whose text is text.
func locFind(t *testing.T, tokens []PpToken, text string, n int) PpToken {
	t.Helper()
	for _, tok := range tokens {
		if tok.Text == text {
			if n == 0 {
				return tok
			}
			n--
		}
	}
	t.Fatalf("token %q not found", text)
	return PpToken{}
}

// logicalSpelling removes the line splices and CR of a CRLF from physical bytes.
func logicalSpelling(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.ReplaceAll(s, "\\\n", "")
}

func TestLocSplicesCRLFBOM(t *testing.T) {
	src := "\xef\xbb\xbfab\\\r\ncd 'x' /* c\r\n */ \"s\"\r\nint é = 名;\r\n"
	tokens, err := LexSourceFile(src, 0)
	if err != nil {
		t.Fatal(err)
	}
	m := &sourceMap{}
	id := m.add("f.c", src)
	tokens, err = LexSourceFile(src, id)
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		text      string
		off, n    uint32
		line, col int
	}
	for i, w := range []want{
		{"abcd", 3, 7, 1, 1},
		{"'x'", 11, 3, 2, 4},
		{"\"s\"", 25, 3, 3, 5},
		{"\n", 29, 1, 3, 9},
		{"int", 30, 3, 4, 1},
		{"é", 34, 2, 4, 5},
		{"=", 37, 1, 4, 7},
		{"名", 39, 3, 4, 9},
		{";", 42, 1, 4, 10},
	} {
		tok := tokens[i]
		if tok.Text != w.text || tok.loc.file != id || tok.loc.off != w.off || tok.loc.len != w.n {
			t.Errorf("token %d = %q %v, want %q off %d len %d", i, tok.Text, tok.loc, w.text, w.off, w.n)
			continue
		}
		name, line, col, ok := m.Position(tok.loc)
		if !ok || name != "f.c" || line != w.line || col != w.col {
			t.Errorf("token %q physical position %s:%d:%d, want %d:%d", w.text, name, line, col, w.line, w.col)
		}
		if got := logicalSpelling(m.Bytes(tok.loc)); got != w.text {
			t.Errorf("Bytes(%v) = %q, want %q", tok.loc, got, w.text)
		}
	}
	// The presumed position counts a splice as a new line, as before.
	if p := tokens[1].Pos; p.Line != 2 || p.column != 4 {
		t.Errorf("pos of 'x' = %+v", p)
	}
}

func TestLocLineDirectiveKeepsLoc(t *testing.T) {
	src := "int a;\n#line 100 \"x.c\"\nint b;\n"
	tokens, m := locPreprocess(t, src, nil)
	a, b := locFind(t, tokens, "a", 0), locFind(t, tokens, "b", 0)
	if a.Pos.Line != 1 || a.Pos.Name != "main.c" || b.Pos.Line != 100 || b.Pos.Name != "x.c" {
		t.Fatalf("pos a=%+v b=%+v", a.Pos, b.Pos)
	}
	_, line, col, _ := m.Position(b.loc)
	if line != 3 || col != 5 || m.Name(b.loc.file) != "main.c" || m.Bytes(b.loc) != "b" {
		t.Errorf("b loc %v -> %d:%d %q", b.loc, line, col, m.Bytes(b.loc))
	}
	if int(b.loc.off) != strings.Index(src, "b;") {
		t.Errorf("b loc offset = %d", b.loc.off)
	}
}

func TestLocIncludeFileIDs(t *testing.T) {
	files := fstest.MapFS{
		"inc/a.h": {Data: []byte("int h;\r\n#include \"b.h\"\n")},
		"inc/b.h": {Data: []byte("int deep;\n")},
	}
	tokens, m := locPreprocess(t, "#include \"inc/a.h\"\nint m;\n", files)
	for text, want := range map[string]string{"h": "inc/a.h", "deep": "inc/b.h", "m": "main.c"} {
		tok := locFind(t, tokens, text, 0)
		if m.Name(tok.loc.file) != want || m.Bytes(tok.loc) != text {
			t.Errorf("%s: file %q bytes %q, want %q", text, m.Name(tok.loc.file), m.Bytes(tok.loc), want)
		}
	}
	if locFind(t, tokens, "h", 0).loc.file == locFind(t, tokens, "m", 0).loc.file {
		t.Error("included and including file share an id")
	}
}

func TestLocMacroExpansion(t *testing.T) {
	src := `#define ADD(a, b) a + b
#define K 7
#define OUTER K
#define STR(x) #x
#define CAT(a, b) a##b
#define OPT(x, ...) x __VA_OPT__(, __VA_ARGS__)
int v = ADD(1, 2);
int w = OUTER;
const char *s = STR(abc);
int CAT(p, q);
int o = OPT(5, 6);
int l = __LINE__;
`
	tokens, m := locPreprocess(t, src, nil)
	at := func(tok PpToken) string { return m.Bytes(tok.loc) }
	idx := func(s string) uint32 { return uint32(strings.Index(src, s)) }

	// Replacement tokens keep their spelling in the definition.
	plus := locFind(t, tokens, "+", 0)
	if plus.loc.off != idx("+ b") || at(plus) != "+" || plus.synthesized() {
		t.Errorf("+ loc %v synthesized=%v", plus.loc, plus.synthesized())
	}
	if plus.Exp == nil || plus.Exp.macro != "ADD" || plus.Exp.call.off != idx("ADD(1") || plus.Exp.parent != nil {
		t.Errorf("+ expansion %+v", plus.Exp)
	}
	// pos stays the invocation position.
	if plus.Pos.Line != 7 {
		t.Errorf("+ pos = %+v", plus.Pos)
	}
	// Argument tokens are spelled at the call site and carry the record.
	one := locFind(t, tokens, "1", 0)
	if one.loc.off != idx("1, 2") || one.Exp == nil || one.Exp.macro != "ADD" || one.Exp != plus.Exp {
		t.Errorf("argument 1: loc %v exp %+v", one.loc, one.Exp)
	}
	// Nested expansion.
	seven := locFind(t, tokens, "7", 0)
	if seven.loc.off != idx("7\n") || at(seven) != "7" || seven.expansionDepth() != 2 ||
		seven.Exp.macro != "K" || seven.Exp.parent.macro != "OUTER" || seven.Exp.parent.call.off != idx("OUTER;") {
		t.Errorf("7: loc %v exp %+v", seven.loc, seven.Exp)
	}
	// Stringification: the # operator.
	str := locFind(t, tokens, `"abc"`, 0)
	if !str.synthesized() || str.flags&locStringified == 0 || at(str) != "#" || str.loc.off != idx("#x") {
		t.Errorf("stringified: loc %v flags %b", str.loc, str.flags)
	}
	// Paste: left operand, flagged.
	pq := locFind(t, tokens, "pq", 0)
	if !pq.synthesized() || pq.flags&locPasted == 0 || pq.loc.off != idx("CAT(p")+4 || at(pq) != "p" {
		t.Errorf("pasted: loc %v flags %b", pq.loc, pq.flags)
	}
	// __VA_OPT__ contents keep definition locations.
	six := locFind(t, tokens, "6", 0)
	comma := locFind(t, tokens, ",", 0)
	if at(six) != "6" || six.loc.off != idx("6)") || at(comma) != "," || comma.loc.off != idx(", __VA_ARGS__") {
		t.Errorf("va_opt: 6 at %v, comma at %v", six.loc, comma.loc)
	}
	// __LINE__ keeps the location of the originating token.
	line := locFind(t, tokens, "12", 0)
	if !line.synthesized() || line.flags&locBuiltin == 0 || at(line) != "__LINE__" {
		t.Errorf("__LINE__: loc %v %q flags %b", line.loc, at(line), line.flags)
	}
}

func TestLocPragmaAndEmbed(t *testing.T) {
	files := fstest.MapFS{"d.bin": {Data: []byte{1, 2}}}
	src := "#embed \"d.bin\"\n_Pragma(\"STDC FENV_ACCESS ON\") int x;\n"
	tokens, m := locPreprocess(t, src, files)
	one := locFind(t, tokens, "1", 0)
	if !one.synthesized() || m.Bytes(one.loc) != "embed" {
		t.Errorf("embed token: loc %v %q", one.loc, m.Bytes(one.loc))
	}
	var marker *PpToken
	for i := range tokens {
		if tokens[i].Kind == ppPragma {
			marker = &tokens[i]
		}
	}
	if marker == nil || !marker.synthesized() || m.Bytes(marker.loc) != "_Pragma" {
		t.Fatalf("pragma marker %+v", marker)
	}
}

// Every token whose spelling is literally in the source can be read back from
// its loc, with line splices and CRs removed.
func TestLocSpellingInvariant(t *testing.T) {
	sources := []string{
		"#define F(a, b) a ## b + a\n#define G(x) x\nint F(x, y) = G(1) + F(2, 3);\n",
		"\xef\xbb\xbf#define A \\\r\n  1 + \\\r\n 2\r\nint a = A; // comment \\\r\n more\r\nint /* c\r\n*/ b;\r\n",
		"#if 1\nconst char *s = \"a\\\nb\", c = 'x'; int \\u00e9\\\ntail;\n#endif\n",
		"#define X(...) f(__VA_ARGS__)\n#define Y X\nY(1, 2, Y(3))\n%:define Z <%\nint q = 0x1p-3 + 1e+5; Z\n",
		"#define S(x) #x\n#define V(a, ...) a __VA_OPT__(, __VA_ARGS__)\nS(a b) V(1) V(1, 2) __STDC_VERSION__ 名前;\n",
	}
	for n, src := range sources {
		tokens, m := locPreprocess(t, src, nil)
		count := 0
		for _, tok := range tokens {
			if tok.Kind == PpEOF || tok.synthesized() || tok.Kind == ppPragma {
				continue
			}
			want := tok.SourceSpelling()
			if tok.Kind == ppPunctuator {
				want = canonicalPunctuator(want)
			}
			got := logicalSpelling(m.Bytes(tok.loc))
			if tok.Kind == ppPunctuator {
				got = canonicalPunctuator(got)
			}
			if got != want {
				t.Errorf("source %d: token %q at %v reads back %q", n, want, tok.loc, got)
			}
			count++
		}
		if count == 0 {
			t.Errorf("source %d: no tokens checked", n)
		}
	}
}

func TestLocLexerOnlyFilesAreOptional(t *testing.T) {
	tokens, err := LexSource("a b\n")
	if err != nil || tokens[1].loc != (srcLoc{off: 2, len: 1}) {
		t.Fatalf("%v %v", tokens, err)
	}
}

// Lexing must not allocate per source byte: the source is read in place and a
// spliced or CRLF file keeps only a map of its splice points.
func TestLocLargeSourceDoesNotAllocatePerByte(t *testing.T) {
	line := "/* a comment that makes the line long enough to matter, padded with words */ x\n"
	build := func(eol string, splice bool) string {
		var b strings.Builder
		for b.Len() < 20<<20 {
			b.WriteString(strings.TrimSuffix(line, "\n"))
			if splice {
				b.WriteString("\\\n")
			}
			b.WriteString(eol)
		}
		return b.String()
	}
	for _, tc := range []struct {
		name   string
		source string
	}{
		{"plain", build("\n", false)},
		{"crlf", build("\r\n", false)},
		{"splice", build("\n", true)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			start := time.Now()
			tokens, err := LexSourceFile(tc.source, 1)
			elapsed := time.Since(start)
			runtime.ReadMemStats(&after)
			if err != nil || len(tokens) < 100000 {
				t.Fatalf("%d tokens, %v", len(tokens), err)
			}
			allocated := after.TotalAlloc - before.TotalAlloc
			// Token storage (with slice growth) plus at most a logical copy of
			// the source; the old per-byte position array alone was 32 bytes
			// per source byte.
			budget := 8*uint64(len(tokens))*uint64(unsafe.Sizeof(PpToken{})) + 2*uint64(len(tc.source))
			t.Logf("%d bytes, %d tokens, %v, %d allocated (%.2f per source byte, %d per token)", len(tc.source), len(tokens), elapsed,
				allocated, float64(allocated)/float64(len(tc.source)), allocated/uint64(len(tokens)))
			if allocated > budget {
				t.Errorf("allocated %d bytes, want at most %d", allocated, budget)
			}
			if elapsed > 10*time.Second*slowFactor() {
				t.Errorf("lexing took %v", elapsed)
			}
		})
	}
	// One huge line: the position tracker must stay linear.
	var b strings.Builder
	for i := 0; i < 400000; i++ {
		b.WriteString("a + b ")
	}
	b.WriteString("\n")
	start := time.Now()
	if _, err := LexSourceFile(b.String(), 1); err != nil || time.Since(start) > 5*time.Second*slowFactor() {
		t.Errorf("long line: %v after %v", err, time.Since(start))
	}
}
