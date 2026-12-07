package frontend

import (
	"strings"
	"testing"
)

func TestUnicodeIdentifiersLexAndPreprocess(t *testing.T) {
	tokens, err := LexSource("é \\u00e9 名1 a\u0301 123名 \"漢字\"\n")
	if err == nil || !strings.Contains(err.Error(), "NFC") {
		t.Fatalf("expected NFC error, got %v, tokens %v", err, tokens)
	}
	tokens, err = LexSource("é \\u00e9 名1 x\u0301 123名 \"漢字\"\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"é", "é", "名1", "x\u0301", "123名", "\"漢字\""}
	for i, text := range want {
		if tokens[i].Text != text {
			t.Errorf("token %d = %q, want %q", i, tokens[i].Text, text)
		}
	}
	if tokens[1].SourceSpelling() != `\u00e9` {
		t.Errorf("UCN spelling = %q", tokens[1].SourceSpelling())
	}
	if tokens[4].Kind != PpNumber {
		t.Errorf("number token = %v", tokens[4])
	}
	checkPreprocessing(t, "#define \\u00e9 5\né\n#define CAT(a,b) a ## b\n#define 名字 9\nCAT(名,字)\n#define STR(x) #x\nSTR(\\u00e9)\n", []string{"5", "9", `"\\u00e9"`})
	for _, source := range []string{"int \\u0061;\n", "int \\uD800;\n", "int \\U00110000;\n", "int \\uZZZZ;\n", "int \\u+123;\n", "int \xff;\n"} {
		if _, err := LexSource(source); err == nil {
			t.Errorf("accepted %q", source)
		}
	}
}

func TestUnicodeMacroRedefinitionSpelling(t *testing.T) {
	for _, source := range []string{
		"#define F é\n#define F \\u00e9\n",
		"#define F(é) 1\n#define F(\\u00e9) 1\n",
	} {
		if _, err := PreprocessSource(source); err == nil || !strings.Contains(err.Error(), "incompatible redefinition") {
			t.Errorf("preprocessing %q: got %v, want incompatible redefinition", source, err)
		}
	}
}
