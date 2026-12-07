package nyancc

import "testing"

func TestAtomicFrontend(t *testing.T) {
	for _, tc := range []struct {
		source string
		valid  bool
	}{
		{`int f(void) { _Atomic int x = 1; x += 2; return x; }`, true},
		{`int f(void) { _Atomic(int) x = 1; return x; }`, true},
		{`int f(void) { int x = 1; int * _Atomic p = &x; return *p; }`, true},
		{`int f(_Atomic int *p, const _Atomic int *q) { q = p; return *q; }`, true},
		{`int f(_Atomic int *p, int *q) { p = q; return 0; }`, false},
		{`int f(_Atomic int *p, int *q) { q = p; return 0; }`, false},
		{`int f(_Atomic int *p, int *q) { return p == q; }`, false},
		{`int f(void) { _Atomic(const int) x; return 0; }`, false},
		{`int f(void) { _Atomic(_Atomic int) x; return 0; }`, false},
		{`int f(void) { _Atomic(int[2]) x; return 0; }`, false},
		{`int f(void) { _Atomic(void) x; return 0; }`, false},
		{`int f(void) { _Atomic(long double) x; return 0; }`, true},
		{`int f(void) { _Atomic(struct S { int x; }) x; return 0; }`, true},
		{`int f(void) { struct S { _Atomic int x:1; }; return 0; }`, false},
		{`int f(void) { constexpr _Atomic int x = 1; return x; }`, false},
	} {
		_, err := parseFunctionTest(t, tc.source)
		if (err == nil) != tc.valid {
			t.Errorf("valid=%v %s: %v", tc.valid, tc.source, err)
		}
	}
}
