package nyancc

import "testing"

// N3220 6.10.5.2 requires stringification to retain whitespace between
// preprocessing tokens after the outer macro has expanded its arguments.
func TestEmptyMacroPreservesWhitespaceForStringification(t *testing.T) {
	source := "#define E\n#define F()\n#define STR(...) #__VA_ARGS__\n#define S(...) STR(__VA_ARGS__)\n" +
		"S(a E+b) S(a F()+b) S(a E F()+b) S(a E+b E+c) S(a E+b+c) S(a E\n+b)\n"
	checkPreprocessing(t, source, []string{"\"a +b\"", "\"a +b\"", "\"a +b\"", "\"a +b +c\"", "\"a +b+c\"", "\"a +b\""})
}

func TestEmptyMacroArgumentsPreserveWhitespace(t *testing.T) {
	source := "#define M(x) a x+b\n#define T(x) a x\n#define V(...) a __VA_OPT__(x)+b\n" +
		"#define P(x) a x##x+b\n#define Z(x) x\n#define E\n" +
		"#define S1(...) #__VA_ARGS__\n#define S(...) S1(__VA_ARGS__)\n" +
		"S(M()) S(M(E)) S(T()+b) S(T(E)+b) S(V()) S(P()) S(a+Z()+b) S(M(one)) S(P(q))\n"
	checkPreprocessing(t, source, []string{"\"a +b\"", "\"a +b\"", "\"a +b\"", "\"a +b\"", "\"a +b\"", "\"a +b\"", "\"a++b\"", "\"a one+b\"", "\"a qq+b\""})
}

func TestEmptyArgumentWhitespaceThroughPrescan(t *testing.T) {
	source := "#define T(x) a x\n#define X(y) y+b\n#define E\n" +
		"#define S1(...) #__VA_ARGS__\n#define S(...) S1(__VA_ARGS__)\n" +
		"S(X(T())) S(X(a E))\n"
	checkPreprocessing(t, source, []string{"\"a +b\"", "\"a +b\""})
}

func TestStringifiedVaOptPreservesEmptyArgumentWhitespace(t *testing.T) {
	source := "#define H(x,...) #__VA_OPT__(a x+b)\nH(,1) H(z,1) H(,)\n"
	checkPreprocessing(t, source, []string{"\"a +b\"", "\"a z+b\"", "\"\""})
}

func TestWhitespaceIsNotPasteOperand(t *testing.T) {
	// N3220 6.10.5.1p4 and 6.10.5.3p2: ordinary empty substitution
	// contributes no tokens, whereas an empty operand of ## is a placemarker.
	source := "#define E\n#define J(K,...) __VA_OPT__(K) ## b\n" +
		"#define F(X,...) __VA_OPT__(a X) ## b\n" +
		"#define H(X,...) __VA_OPT__(a X ## X) ## b\n" +
		"#define Z(X,...) __VA_OPT__(X) ## b\n" +
		"J(a E,1) F(,1) H(,1) Z(,1)\n"
	checkPreprocessing(t, source, []string{"ab", "ab", "a", "b", "b"})
}
