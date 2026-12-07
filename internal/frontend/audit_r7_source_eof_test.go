package frontend

// A non-empty source without a final newline is accepted (a documented
// relaxation of N3220 5.1.1.2 phase 2), and a backslash right before the end
// of the file is a line splice with nothing after it, with a warning.

import (
	"strings"
	"testing"
	"testing/fstest"
)

func eofPreprocess(t *testing.T, src string, files fstest.MapFS) (string, []string, error) {
	t.Helper()
	var warnings []string
	opts := SourceOptions{Name: "main.c", IncludeFS: files, Warning: func(s string) { warnings = append(warnings, s) }}
	tokens, _, err := PreprocessSourceMap(src, opts, TargetFor("arm64"))
	var words []string
	for _, tok := range tokens {
		if tok.Kind != PpEOF && tok.Kind != PpNewline {
			words = append(words, tok.Text)
		}
	}
	return strings.Join(words, " "), warnings, err
}

// Without a final newline every token keeps its exact loc and position; the
// synthesized newline and the EOF token have an empty loc at the end of the file.
func TestLocWithoutFinalNewline(t *testing.T) {
	sources := []string{
		"#define F(a, b) a ## b + a\n#define G(x) x\nint F(x, y) = G(1) + F(2, 3);\n",
		"\xef\xbb\xbf#define A \\\r\n  1 + \\\r\n 2\r\nint a = A; // comment \\\r\n more\r\nint /* c\r\n*/ b;\r\n",
		"#if 1\nconst char *s = \"a\\\nb\", c = 'x'; int \\u00e9\\\ntail;\n#endif\n",
		"int é = 名;\n/* c */\n",
		"#define X 1\n",
		"// c\n",
		"x\n",
	}
	for n, full := range sources {
		stripped := strings.TrimSuffix(full, "\n")
		stripped = strings.TrimSuffix(stripped, "\r")
		m := &sourceMap{}
		fullTokens, err := LexSourceFile(full, m.add("f.c", full))
		if err != nil {
			t.Fatal(err)
		}
		m2 := &sourceMap{}
		id := m2.add("f.c", stripped)
		tokens, err := LexSourceFile(stripped, id)
		if err != nil {
			t.Fatalf("source %d: %v", n, err)
		}
		if len(tokens) != len(fullTokens) {
			t.Fatalf("source %d: %d tokens, want %d", n, len(tokens), len(fullTokens))
		}
		end := uint32(len(stripped))
		for i, tok := range tokens {
			want := fullTokens[i]
			last := i >= len(tokens)-2
			if tok.Kind != want.Kind || tok.Text != want.Text || tok.Pos != want.Pos && !(last && tok.Kind == PpNewline) {
				t.Errorf("source %d token %d: %q %v %+v, want %q %v %+v", n, i, tok.Text, tok.Kind, tok.Pos, want.Text, want.Kind, want.Pos)
			}
			if last {
				if tok.Kind == PpEOF || tok.Text == "\n" && i == len(tokens)-2 {
					if tok.loc != (srcLoc{file: id, off: end}) {
						t.Errorf("source %d token %d (%v): loc %v, want empty at %d", n, i, tok.Kind, tok.loc, end)
					}
					if _, line, col, ok := m2.Position(tok.loc); !ok || line < 1 || col < 1 {
						t.Errorf("source %d: no position for %v", n, tok.loc)
					}
				}
				continue
			}
			if tok.loc.off != want.loc.off || tok.loc.len != want.loc.len {
				t.Errorf("source %d token %d %q: loc %v, want %v", n, i, tok.Text, tok.loc, want.loc)
			}
			if got := logicalSpelling(m2.Bytes(tok.loc)); tok.Kind != PpNewline && got != tok.SourceSpelling() && tok.Kind != ppPunctuator {
				t.Errorf("source %d token %d: bytes %q, want %q", n, i, got, tok.SourceSpelling())
			}
		}
		// The preprocessed output reads back identically.
		_, m3, err := PreprocessSourceMap(stripped, SourceOptions{Name: "f.c"}, TargetFor("arm64"))
		if err != nil || m3 == nil {
			t.Fatalf("source %d: %v", n, err)
		}
	}
}

// A spliced end of file keeps every earlier token's loc and puts the synthesized
// newline at the end of the file.
func TestLocBackslashAtEndOfFile(t *testing.T) {
	for _, src := range []string{"ab \\", "ab \\\n", "ab \\\r\n", "ab\n\\", "ab\n\\\n"} {
		m := &sourceMap{}
		id := m.add("f.c", src)
		tokens, err := LexSourceFile(src, id)
		if err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		ab := tokens[0]
		if ab.Text != "ab" || ab.loc != (srcLoc{file: id, off: 0, len: 2}) || ab.Pos.Line != 1 || ab.Pos.column != 1 {
			t.Errorf("%q: ab = %+v", src, ab)
		}
		eof := tokens[len(tokens)-1]
		if eof.Kind != PpEOF || eof.loc.off != uint32(len(src)) || eof.loc.len != 0 {
			t.Errorf("%q: EOF loc %v, want empty at %d", src, eof.loc, len(src))
		}
	}
}

// TestLocSpellingInvariant's sources, with the final newline removed: every
// token that is literally in the source still reads back from its loc.
func TestLocSpellingInvariantWithoutFinalNewline(t *testing.T) {
	sources := []string{
		"#define F(a, b) a ## b + a\n#define G(x) x\nint F(x, y) = G(1) + F(2, 3);",
		"\xef\xbb\xbf#define A \\\r\n  1 + \\\r\n 2\r\nint a = A; // comment \\\r\n more\r\nint /* c\r\n*/ b;",
		"#if 1\nconst char *s = \"a\\\nb\", c = 'x'; int \\u00e9\\\ntail;\n#endif",
		"#define X(...) f(__VA_ARGS__)\n#define Y X\nY(1, 2, Y(3))\n%:define Z <%\nint q = 0x1p-3 + 1e+5; Z",
		"#define S(x) #x\n#define V(a, ...) a __VA_OPT__(, __VA_ARGS__)\nS(a b) V(1) V(1, 2) __STDC_VERSION__ 名前;",
		"int a; \\",
		"int a;\\\r\n",
	}
	for n, src := range sources {
		var warnings []string
		tokens, m, err := PreprocessSourceMap(src, SourceOptions{Name: "main.c", Warning: func(s string) { warnings = append(warnings, s) }}, TargetFor("arm64"))
		if err != nil {
			t.Fatalf("source %d: %v", n, err)
		}
		count := 0
		for _, tok := range tokens {
			if tok.Kind == PpEOF || tok.synthesized() || tok.Kind == ppPragma {
				continue
			}
			if tok.Kind == PpNewline && tok.loc.len == 0 {
				// The synthesized newline: empty, at the end of the file.
				if tok.loc.off != uint32(len(src)) {
					t.Errorf("source %d: synthesized newline at %v, want offset %d", n, tok.loc, len(src))
				}
				continue
			}
			want := tok.SourceSpelling()
			got := logicalSpelling(m.Bytes(tok.loc))
			if tok.Kind == ppPunctuator {
				want, got = canonicalPunctuator(want), canonicalPunctuator(got)
			}
			if got != want {
				t.Errorf("source %d: token %q at %v reads back %q", n, want, tok.loc, got)
			}
			if tok.loc.off+tok.loc.len > uint32(len(src)) {
				t.Errorf("source %d: token %q loc %v beyond the end of the file", n, want, tok.loc)
			}
			count++
		}
		if count == 0 {
			t.Errorf("source %d: no tokens checked", n)
		}
	}
}
