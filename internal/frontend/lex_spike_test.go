package frontend

import (
	"reflect"
	"testing"
)

func TestLexPhaseOrderingAndLocations(t *testing.T) {
	tokens, err := LexSource("a /\\\r\n* comment */ b\nc /\\\n/ line comment\n\"/*\" 'x'\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []PpToken{
		{ppIdentifier, "a", SourcePosition{Line: 1, column: 1}, "", false, 0, 0, srcLoc{}, nil},
		{ppIdentifier, "b", SourcePosition{Line: 2, column: 14}, "", true, 0, 0, srcLoc{}, nil},
		{PpNewline, "\n", SourcePosition{Line: 2, column: 15}, "", false, 0, 0, srcLoc{}, nil},
		{ppIdentifier, "c", SourcePosition{Line: 3, column: 1}, "", false, 0, 0, srcLoc{}, nil},
		{PpNewline, "\n", SourcePosition{Line: 4, column: 15}, "", false, 0, 0, srcLoc{}, nil},
		{ppString, "\"/*\"", SourcePosition{Line: 5, column: 1}, "", false, 0, 0, srcLoc{}, nil},
		{ppCharacter, "'x'", SourcePosition{Line: 5, column: 6}, "", true, 0, 0, srcLoc{}, nil},
		{PpNewline, "\n", SourcePosition{Line: 5, column: 9}, "", false, 0, 0, srcLoc{}, nil},
		{PpEOF, "", SourcePosition{Line: 6, column: 1}, "", false, 0, 0, srcLoc{}, nil},
	}
	for i := range tokens {
		tokens[i].loc = srcLoc{} // Covered by the loc tests.
	}
	if !reflect.DeepEqual(tokens, want) {
		t.Fatalf("tokens = %#v, want %#v", tokens, want)
	}
}

func TestLexMaximalMunchAndHeaderContext(t *testing.T) {
	tokens, err := LexSource("%:include <a/*b>\na < b >>= 1e+2 0x1'ff 1Ex .5 u8\"abc\" %:%:\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		kind PpKind
		text string
	}{
		{ppPunctuator, "%:"}, {ppIdentifier, "include"}, {ppHeader, "<a/*b>"},
		{PpNewline, "\n"}, {ppIdentifier, "a"}, {ppPunctuator, "<"},
		{ppIdentifier, "b"}, {ppPunctuator, ">>="}, {PpNumber, "1e+2"},
		{PpNumber, "0x1'ff"}, {PpNumber, "1Ex"}, {PpNumber, ".5"},
		{ppString, "u8\"abc\""}, {ppPunctuator, "%:%:"}, {PpNewline, "\n"}, {PpEOF, ""},
	}
	if len(tokens) != len(want) {
		t.Fatalf("got %d tokens, want %d: %v", len(tokens), len(want), tokens)
	}
	for i, token := range tokens {
		if token.Kind != want[i].kind || token.Text != want[i].text {
			t.Errorf("token %d: got %v, want %v", i, token, want[i])
		}
	}
}

func TestLexRejectsPartialSource(t *testing.T) {
	for _, input := range []string{"/* unfinished\n", "\"unfinished\n", "/* unfinished", "\"unfinished", "'x", "L\"x"} {
		if _, err := LexSource(input); err == nil {
			t.Errorf("lexSource(%q) accepted partial source", input)
		}
	}
	// A missing final newline and a backslash at the end of the file are
	// accepted (see TestSourceWithoutFinalNewline).
	for _, input := range []string{"no newline", "x\\\n", "x\\", "// c", "/* c */"} {
		if _, err := LexSource(input); err != nil {
			t.Errorf("lexSource(%q) = %v", input, err)
		}
	}
}

func TestLexStandaloneUnicodePreprocessingTokens(t *testing.T) {
	tokens, err := LexSource("\\u00b7 · \\U0001f600 😀\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{`\u00b7`, "·", `\U0001f600`, "😀"}
	if len(tokens) != len(want)+2 {
		t.Fatalf("got tokens %v", tokens)
	}
	for i, text := range want {
		if tokens[i].Kind != ppOther || tokens[i].Text != text {
			t.Errorf("token %d: got %v, want ppOther %q", i, tokens[i], text)
		}
	}
}
