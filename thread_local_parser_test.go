package nyancc

import (
	"testing"
)

func TestThreadLocalDeclarationDiagnostics(t *testing.T) {
	for _, source := range []string{
		`thread_local int f(void);`,
		`int f(thread_local int x);`,
		`typedef thread_local int T;`,
		`thread_local constexpr int x = 1;`,
		`thread_local _Thread_local int x;`,
		`thread_local int x; extern int x;`,
		`int x; extern thread_local int x;`,
		`int f(void) { thread_local int x; return 0; }`,
		`int f(void) { register thread_local int x; return 0; }`,
		`int f(int n) { static thread_local int x[n]; return 0; }`,
		`int f(int n) { extern thread_local int (*x)[n]; return 0; }`,
		`int f(void) { extern thread_local int x = 1; return 0; }`,
		`int f(void) { extern int x; extern thread_local int x; return 0; }`,
	} {
		if _, err := parseUnitTest(t, source); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
}
