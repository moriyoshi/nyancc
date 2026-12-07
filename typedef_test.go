package nyancc

import "testing"

func TestTypedefDeclarationsAndScopes(t *testing.T) {
	for _, source := range []string{
		"typedef int T; T f(T x) { T y = (T)x; return y + sizeof(T); }",
		"typedef float F, *FP; typedef double D; D f(F x, FP p) { return x + *p; }",
		"typedef int A[3]; int f(void) { A a; return sizeof(a); }",
		"typedef struct S { int n; } S; int f(void) { S s; s.n = 3; return s.n; }",
		"typedef int T; typedef int T; int f(void) { typedef T U; typedef T U; U x = 2; return x; }",
		"typedef int T; int f(void) { int T = 2; return (T) + 1; }",
		"typedef int T; int f(int T) { return sizeof(T) + T; }",
		"typedef int T; int f(void) { { typedef double T; T x = 1; } T x = 2; return x; }",
		"typedef int T; int f(void) { for (int T = 1; T; T--) { } T x = 2; return x; }",
		"typedef struct S S; struct S { int x; }; int f(void) { S x; return sizeof(x); }",
		"typedef int T; struct S { T field; }; int f(void) { struct S s; return sizeof(s.field); }",
	} {
		if _, err := parseFunctionTest(t, source); err != nil {
			t.Errorf("%s: %v", source, err)
		}
	}
}

func TestTypedefConflictsAndUnsupportedForms(t *testing.T) {
	for _, source := range []string{
		"typedef int T; typedef double T; int f(void) { return 0; }",
		"typedef int T; int T; int f(void) { return 0; }",
		"int T; typedef int T; int f(void) { return 0; }",
		"typedef int T; int f(void) { int T; typedef int T; return 0; }",
		"int f(void) { typedef int T; int T; return 0; }",
		"typedef int T; int f(int T, T x) { return x; }",
		"int f(void) { typedef int T = 1; return 0; }",
		"typedef int T; int f(void) { return T; }",
	} {
		if _, err := parseFunctionTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
