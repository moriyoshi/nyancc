package nyancc

import "testing"

func TestQualifierExpressionConstraints(t *testing.T) {
	for _, tc := range []struct {
		source string
		valid  bool
	}{
		{`int f(const int *p) { return *p; }`, true},
		{`int f(const int *p) { *p = 1; return 0; }`, false},
		{`int f(const int *p) { ++*p; return 0; }`, false},
		{`int f(int *p, const int *q) { q = p; return p == q; }`, true},
		{`int f(int *p, const int *q) { p = q; return 0; }`, false},
		{`int f(int **p, const int **q) { q = p; return 0; }`, false},
		{`int f(int *p, const void *q) { q = p; return q == p; }`, true},
		{`int f(const int *p, void *q) { q = p; return 0; }`, false},
		{`int f(int *p, const int *q) { return p < q; }`, true},
		{`long f(int *p, const int *q) { return p - q; }`, true},
		{`int f(int *p, const int *q) { const int *r = 1 ? p : q; return *r; }`, true},
		{`int f(int *p, const int *q) { int *r = 1 ? p : q; return *r; }`, false},
		{`int f(const int *p) { return *(1 ? p : (void *)0); }`, true},
		{`int f(const int *p) { return *(1 ? p : (const void *)0); }`, false},
		{`int f(const int *p) { return *(1 ? p : (void *const)0); }`, true},
		{`int f(void) { int (*p)(void) = (const void *)0; return p == 0; }`, false},
		{`struct S { int x; int a[2]; }; int f(const struct S *p) { return p->a[0] + p->x; }`, true},
		{`struct S { int x; }; int f(const struct S *p) { p->x = 1; return 0; }`, false},
		{`struct S { int a[2]; }; int f(const struct S *p) { p->a[0] = 1; return 0; }`, false},
		{`struct S { const int x; }; int f(struct S *p, struct S *q) { *p = *q; return 0; }`, false},
		{`struct S { int x; }; int f(struct S *p) { const struct S s = *p; return s.x; }`, true},
	} {
		_, err := parseFunctionTest(t, tc.source)
		if (err == nil) != tc.valid {
			t.Errorf("valid=%v %s: %v", tc.valid, tc.source, err)
		}
	}
}
