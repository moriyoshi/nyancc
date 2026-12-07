package frontend

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestConditionalDiagnostics(t *testing.T) {
	cases := []struct{ source, message string }{
		{"#else\n", "without matching"},
		{"#elif 1\n", "without matching"},
		{"#endif\n", "without matching"},
		{"#if 1\n#else\n#else\n#endif\n", "after #else"},
		{"#if 1\n#else\n#elif 1\n#endif\n", "after #else"},
		{"#if 1\n", "unterminated conditional"},
		{"#ifdef X Y\n#endif\n", "requires exactly one macro name"},
		{"#if defined()\n#endif\n", "expected a macro name"},
		{"#if defined(X\n#endif\n", "expected ')'"},
		{"#if 1\n#else extra\n#endif\n", "unexpected token"},
		{"#if 1\n#endif extra\n", "unexpected token"},
	}
	for _, tc := range cases {
		_, err := PreprocessSource(tc.source)
		if err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("preprocessSource(%q) error = %v, want %q", tc.source, err, tc.message)
		}
	}
}

// N3220 6.4p4: an angle header name in a resource query is one token,
// so its contents are not operands of the defined operator.
func TestDirectResourceHeaderTokens(t *testing.T) {
	for _, name := range []string{"defined", "__VA_ARGS__", ":punctuator", "two  spaces "} {
		files := fstest.MapFS{name: {Data: []byte("x")}}
		for _, query := range []string{"__has_include", "__has_embed"} {
			source := "#define FLAG 1\n#if " + query + "(<" + name + ">) && defined(FLAG)\nyes\n#endif\n"
			tokens, err := PreprocessSourceWithOptions(source, SourceOptions{IncludeFS: files})
			if err != nil {
				t.Errorf("%s(<%s>): %v", query, name, err)
				continue
			}
			found := false
			for _, token := range tokens {
				found = found || token.Text == "yes"
			}
			if !found {
				t.Errorf("%s(<%s>): header not found", query, name)
			}
		}
	}
}
