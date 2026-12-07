package nyancc

// A non-empty source without a final newline is accepted (a documented
// relaxation of N3220 5.1.1.2 phase 2), and a backslash right before the end
// of the file is a line splice with nothing after it, with a warning.

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func eofPreprocess(t *testing.T, src string, files fstest.MapFS) (string, []string, error) {
	t.Helper()
	var warnings []string
	opts := SourceOptions{Name: "main.c", IncludeFS: files, Warning: func(s string) { warnings = append(warnings, s) }}
	tokens, _, err := frontend.PreprocessSourceMap(src, opts, frontend.TargetFor("arm64"))
	var words []string
	for _, tok := range tokens {
		if tok.Kind != frontend.PpEOF && tok.Kind != frontend.PpNewline {
			words = append(words, tok.Text)
		}
	}
	return strings.Join(words, " "), warnings, err
}

func TestSourceWithoutFinalNewline(t *testing.T) {
	files := fstest.MapFS{
		"plain.h":     {Data: []byte("int h1")},
		"directive.h": {Data: []byte("int h2;\n#define H2 22")},
		"comment.h":   {Data: []byte("int h3; // tail")},
		"block.h":     {Data: []byte("int h4; /* tail */")},
		"splice.h":    {Data: []byte("int h5;\\")},
	}
	for _, tc := range []struct {
		name, src, want string
		warnings        int
	}{
		{"declaration", "int a;", "int a ;", 0},
		{"line comment", "int a; // c", "int a ;", 0},
		{"block comment", "int a; /* c */", "int a ;", 0},
		{"only line comment", "// c", "", 0},
		{"only block comment", "/* c */", "", 0},
		{"only define", "#define X 1", "", 0},
		{"define then use", "#define X 1\nint a = X;", "int a = 1 ;", 0},
		{"endif at end", "#if 1\nint a;\n#endif", "int a ;", 0},
		{"else at end", "#if 0\n#else\nint a;\n#endif", "int a ;", 0},
		{"null directive", "int a;\n#", "int a ;", 0},
		{"CRLF", "int a;\r\nint b;", "int a ; int b ;", 0},
		{"BOM", "\xef\xbb\xbfint a;", "int a ;", 0},
		{"BOM only", "\xef\xbb\xbf", "", 0},
		{"empty", "", "", 0},
		{"spliced definition", "#define X \\\n 1\nX", "1", 0},
		{"backslash at end", "int a; \\", "int a ;", 1},
		{"backslash newline at end", "int a;\\\n", "int a ;", 1},
		{"backslash CRLF at end", "int a;\\\r\n", "int a ;", 1},
		{"backslash after newline", "int a;\n\\", "int a ;", 1},
		{"only backslash", "\\", "", 1},
		{"backslash after comment", "int a; // c \\", "int a ;", 1},
		{"include plain", "#include \"plain.h\"\n= 1;", "int h1 = 1 ;", 0},
		{"include directive", "#include \"directive.h\"\nint a = H2;", "int h2 ; int a = 22 ;", 0},
		{"include comment", "#include \"comment.h\"\nint a;", "int h3 ; int a ;", 0},
		{"include block comment", "#include \"block.h\"\nint a;", "int h4 ; int a ;", 0},
		{"include splice", "#include \"splice.h\"\nint a;", "int h5 ; int a ;", 1},
		{"include at end", "int a;\n#include \"plain.h\"", "int a ; int h1", 0},
		{"has_include", "#if __has_include(\"plain.h\")\nint a;\n#endif", "int a ;", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, warnings, err := eofPreprocess(t, tc.src, files)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
			if len(warnings) != tc.warnings {
				t.Fatalf("warnings %q, want %d", warnings, tc.warnings)
			}
			for _, w := range warnings {
				if !strings.Contains(w, "backslash-newline at end of file") {
					t.Errorf("unexpected warning %q", w)
				}
			}
		})
	}
}

func TestSourceWithoutFinalNewlineStillRejects(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		{"unterminated block comment", "int a; /* c", "unterminated block comment"},
		{"unterminated block comment after star", "int a; /* c *", "unterminated block comment"},
		{"unterminated conditional", "#if 1\nint a;", "unterminated conditional"},
		{"unterminated header name", "#include <stdio.h", "header name"},
		{"unterminated block comment in directive", "#define X /* c", "unterminated block comment"},
		{"error directive", "#error boom", "boom"},
		{"NUL", "int a;\x00", "unsupported source character"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := eofPreprocess(t, tc.src, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
	// An unterminated quote is a lone token that the front end rejects, with or
	// without the final newline.
	for _, src := range []string{"int main(void){ return 0; } /* c", "const char *s = \"abc", "int c = 'a"} {
		if _, err := CompileProgram([]TranslationUnit{{Source: src}}, compile.TargetSpec{}, abi.C); err == nil {
			t.Errorf("%q compiled", src)
		}
	}
}

func TestSourceWarningPosition(t *testing.T) {
	_, warnings, err := eofPreprocess(t, "int a;\n  \\", nil)
	if err != nil || len(warnings) != 1 || warnings[0] != "main.c:2:3: backslash-newline at end of file" {
		t.Fatalf("%q, %v", warnings, err)
	}
	files := fstest.MapFS{"h.h": {Data: []byte("int h;\\\n")}}
	_, warnings, err = eofPreprocess(t, "#include \"h.h\"\n", files)
	if err != nil || len(warnings) != 1 || !strings.HasPrefix(warnings[0], "h.h:1:7: ") {
		t.Fatalf("%q, %v", warnings, err)
	}
}

func TestProgramWithoutFinalNewline(t *testing.T) {
	requireJITHost(t)
	files := fstest.MapFS{"v.h": {Data: []byte("static int value(void) { return 40; } // no newline")}}
	for _, tc := range []struct {
		name, src string
		want      int32
	}{
		{"plain", "int f(void) { return 42; }", 42},
		{"line comment", "int f(void) { return 42; } // end", 42},
		{"block comment", "int f(void) { return 42; } /* end */", 42},
		{"include", "#include \"v.h\"\nint f(void) { return value() + 2; }", 42},
		{"directive", "#define V 42\nint f(void) { return V; }\n#undef V", 42},
		{"splice at end", "int f(void) { return 42; }\\", 42},
		{"splice newline at end", "int f(void) { return 42; }\\\n", 42},
		{"mid-token splice", "int f(void) { return 4\\\n2; }", 42},
	} {
		for _, fl := range []struct {
			name   string
			flavor abi.Flavor
		}{{"C", abi.C}, {"Go", abi.Go}} {
			flavor := fl.flavor
			t.Run(tc.name+"/"+fl.name, func(t *testing.T) {
				p, err := CompileProgram([]TranslationUnit{{Source: tc.src, Options: SourceOptions{IncludeFS: files, Warning: func(string) {}}}}, compile.TargetSpec{}, flavor)
				if err != nil {
					t.Fatal(err)
				}
				defer p.Close()
				assertProgramResult(t, p, "f", tc.want)
			})
		}
	}
}
