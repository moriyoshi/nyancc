package nyancc

import "testing"

func TestVariadicMacros(t *testing.T) {
	source := `
#define EMP
#define X 17
#define F(...) f(0 __VA_OPT__(,) __VA_ARGS__)
#define G(X, ...) f(0, X __VA_OPT__(,) __VA_ARGS__)
#define S(...) #__VA_ARGS__
#define P(...) pre ## __VA_ARGS__
F(a, b, c) F() F(EMP) F(,)
G(a, b, c) G(a,) G(a)
S(X, a) P(X) P()
`
	checkPreprocessing(t, source, []string{"f", "(", "0", ",", "a", ",", "b", ",", "c", ")", "f", "(", "0", ")", "f", "(", "0", ")", "f", "(", "0", ",", ",", ")", "f", "(", "0", ",", "a", ",", "b", ",", "c", ")", "f", "(", "0", ",", "a", ")", "f", "(", "0", ",", "a", ")", `"X, a"`, "preX", "pre"})
}

func TestVaOptReplacement(t *testing.T) {
	source := `
#define H2(X, Y, ...) __VA_OPT__(X ## Y,) __VA_ARGS__
#define H3(X, ...) #__VA_OPT__(X##X##X)
#define H4(X, ...) __VA_OPT__(a X ## X) ## b
#define H5A(...) __VA_OPT__()/**/__VA_OPT__()
#define H5B(X) a ## X ## b
#define H5C(X) H5B(X)
H2(a, b, c, d) H3(, 0) H4(, 1) H5C(H5A())
`
	checkPreprocessing(t, source, []string{"ab", ",", "c", ",", "d", `""`, "a", "b", "ab"})
}
