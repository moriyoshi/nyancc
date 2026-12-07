package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"reflect"
	"testing"
)

func TestMacroRescanAndPrescan(t *testing.T) {
	source := "#define F(x) ((x) + 1)\n" +
		"#define ALIAS F\n" +
		"#define A B\n#define B A\n" +
		"ALIAS\n(F(2)) A\n" +
		"#undef A\nA\n"
	checkPreprocessing(t, source, []string{"(", "(", "(", "(", "2", ")", "+", "1", ")", ")", "+", "1", ")", "A", "A"})
}

func TestMacroPastingAndStringification(t *testing.T) {
	source := "#define CAT(a, b) a ## b\n#define A f\n#define foo 42\n" +
		"#define STR(x) #x\n" +
		"CAT(fo, o) CAT(A, oo) CAT(, foo) CAT(,) STR(A  +\n  foo)\n"
	checkPreprocessing(t, source, []string{"42", "Aoo", "42", "\"A + foo\""})
}

func TestMacroDirectivesAndUnusedArgument(t *testing.T) {
	source := "#define HASH #\n#define F(x, y) x\n#define BAD(a, b) a\n" +
		"HASH define A 1\nF(7, BAD(1)) A\n"
	checkPreprocessing(t, source, []string{"#", "define", "A", "1", "7", "A"})
}

func checkPreprocessing(t *testing.T, source string, want []string) {
	t.Helper()
	tokens, err := frontend.PreprocessSource(source)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, token := range tokens {
		if token.Kind != frontend.PpNewline && token.Kind != frontend.PpEOF {
			got = append(got, token.Text)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("preprocessing tokens = %q, want %q", got, want)
	}
}

func TestPastingEmptyLeftArgumentPreservesWhitespace(t *testing.T) {
	// N3220 6.10.5.3p3: pasting a placemarker with a token yields that token.
	// The token still occupies the argument's position in the replacement list.
	source := "#define M(x) foo x##bar\n#define N(x) foo x##bar##baz\n" +
		"#define V(...) foo __VA_OPT__(x)##bar\n#define S_I(x) #x\n#define S(x) S_I(x)\n" +
		"S(M()) S(N()) S(V()) S(V(1))\n"
	checkPreprocessing(t, source, []string{"\"foo bar\"", "\"foo barbaz\"", "\"foo bar\"", "\"foo xbar\""})
}
