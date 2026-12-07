package nyancc

import (
	"strings"
	"testing"
)

func TestVariablyModifiedControlTransfers(t *testing.T) {
	invalid := []struct{ src, diagnostic string }{
		{`int f(int n) { goto L; int (*p)[n]; L: return 0; }`, "goto enters scope"},
		{`int f(int n) { goto L; typedef int A[n]; L: return 0; }`, "goto enters scope"},
		{`int f(int n) { typedef int A[n]; goto L; typedef int A[n]; L: return 0; }`, "conflicting declaration"},
		{`int f(int n) { goto L; { int (*p)[n]; L: return 0; } }`, "goto enters scope"},
		{`int f(int n) { L: ; { int (*p)[n]; goto M; } int (*q)[n]; M: goto L; }`, "goto enters scope"},
		{`int f(int n) { switch (n) { int (*p)[n]; case 1: return 0; } return 0; }`, "case label enters scope"},
		{`int f(int n) { switch (n) { typedef int A[n]; default: return 0; } return 0; }`, "default label enters scope"},
	}
	for _, tc := range invalid {
		_, err := parseUnitTest(t, tc.src)
		if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
			t.Errorf("%s: expected %q, got %v", tc.src, tc.diagnostic, err)
		}
	}
	valid := []string{
		`int f(int n) { int (*p)[n]; goto L; L: return 0; }`,
		`int f(int n) { L: ; int (*p)[n]; goto L; }`,
		`int f(int n) { { int (*p)[n]; goto L; } L: return 0; }`,
		`int f(int n) { int (*p)[n]; switch (n) { case 1: return 0; default: return 1; } }`,
		`int f(int n) { switch (n) { case 1: { int (*p)[n]; break; } default: break; } return 0; }`,
	}
	for _, src := range valid {
		if _, err := parseUnitTest(t, src); err != nil {
			t.Errorf("%s: %v", src, err)
		}
	}
}
