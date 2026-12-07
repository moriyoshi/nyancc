package nyancc

import (
	"strings"
	"testing"
)

// Defects found by the constraint matrix (audit_r6_constraints_test.go). Each
// case names the diagnostic the matrix probes now require.
func TestAuditR6Regressions(t *testing.T) {
	for _, tc := range []struct{ name, src, want string }{
		// 6.10.1p8: only space and horizontal tab separate tokens in a directive.
		{"form feed in directive", "#define A\f1\nint f(void) { return A; }\n", "m.c:1:11: form feed or vertical tab"},
		{"vertical tab in directive", "#if 1 +\v1\n#endif\nint f(void) { return 1; }\n", "form feed or vertical tab"},
		// Errors that arise after the last token of a directive carry its position.
		{"#if with no expression", "#if\n#endif\nint f(void) { return 1; }\n", "m.c:1:"},
		{"#if ending in an operator", "#if 1 +\n#endif\nint f(void) { return 1; }\n", "m.c:1:"},
		{"#if with an empty macro", "#define E\n#if 1 E E +\n#endif\nint f(void) { return 1; }\n", "m.c:2:"},
		// Errors from constexpr scalar initializers carry the declaration's position.
		{"constexpr pointer from int", "constexpr int *p = 1;\nint f(void) { return 1; }\n", "m.c:1:"},
		// Incomplete array element types are located and described as such.
		{"array of incomplete array", "int a[][] = {{1}};\nint f(void) { return 1; }\n", "m.c:1:"},
		{"array of incomplete struct", "struct S;\nstruct S a[2];\nint f(void) { return 1; }\n", "m.c:2:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := runProbe(tc.src, true)
			if res.diag == "" || !strings.Contains(res.diag, tc.want) {
				t.Fatalf("diagnostic %q does not contain %q (%s)", res.diag, tc.want, res.why)
			}
		})
	}
	// A form feed before the # or after the last token, and inside a comment, stay valid.
	res := runProbe("\f#define A 1\f\n/* \f */ #define B 2 /* \v */\nint f(void) { return A + B == 3; }\n", false)
	if !res.ok {
		t.Fatalf("valid form feed placement rejected: %s", res.why)
	}
}
