package nyancc

// Implicit conversion of a function designator to void * (a GNU extension that
// sqlite's math function table uses) is a constraint violation here. The
// diagnostic must say where it is: it used to name only the file.

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestAuditR5RealIncompatibleInitializerHasLocation(t *testing.T) {
	requireJITHost(t)
	for _, tc := range []struct{ name, source, want string }{
		{"static member", "static double f(double x) { return x; }\nstruct S { int a; void *p; };\nstatic struct S s = { 1,\n  f };\nint g(void) { return 0; }\n", ":4:"},
		{"file scope", "static double f(double x) { return x; }\nvoid *p = f;\nint g(void) { return 0; }\n", ":2:"},
		{"local", "static double f(double x) { return x; }\nint g(void) { void *p = f;\n return p != 0; }\n", ":2:"},
		{"return", "static double f(double x) { return x; }\nvoid *h(void) {\n return f; }\nint g(void) { return 0; }\n", ":3:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			unit := TranslationUnit{Source: tc.source, Options: SourceOptions{Name: "m.c", Hosted: true, IncludeFS: StandardHeaders()}}
			prog, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, abi.C)
			if err == nil {
				prog.Close()
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), "m.c"+tc.want) || !strings.Contains(err.Error(), "incompatible value types") {
				t.Fatalf("error %q lacks location %q", err, tc.want)
			}
		})
	}
}
