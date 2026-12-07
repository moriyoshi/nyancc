package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// The documented extension (docs/IMPLEMENTATION_DEFINED.md): the call as a whole
// initializer of an integer object, the whole right operand of a simple
// assignment to a variable, or cast to void, each as the whole statement. Every
// other nesting stays invalid because a temporary could be pending.
func TestSetjmpContextsFromSource(t *testing.T) {
	const prelude = "#include <setjmp.h>\njmp_buf jb; int arr[4]; int *p; double d; _Atomic int at; int f(int);\nstruct { int x : 3; int y; } st;\nint g(void) { int r = 0; "
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"initializer", "int a = setjmp(jb);", true},
		{"const initializer", "const int a = setjmp(jb);", true},
		{"long initializer", "long a = setjmp(jb);", true},
		{"unsigned initializer", "unsigned a = setjmp(jb);", true},
		{"small initializer", "unsigned char a = setjmp(jb);", true},
		{"bool initializer", "_Bool a = setjmp(jb);", true},
		{"volatile initializer", "volatile int a = setjmp(jb);", true},
		{"enum initializer", "enum { A, B } a = setjmp(jb);", true},
		{"second declarator", "int a = 1, b = setjmp(jb);", true},
		{"parenthesized initializer", "int a = (setjmp(jb));", true},
		{"assignment", "r = setjmp(jb);", true},
		{"global assignment", "d = 0; arr[0] = 0; static long s; s = setjmp(jb);", true},
		{"void cast", "(void)setjmp(jb);", true},
		{"plain statement", "setjmp(jb);", true},
		{"sum initializer", "int a = 1 + setjmp(jb);", false},
		{"cast initializer", "int a = (int)setjmp(jb);", false},
		{"negated initializer", "int a = -setjmp(jb);", false},
		{"conditional initializer", "int a = r ? setjmp(jb) : 0;", false},
		{"comma initializer", "int a = (r, setjmp(jb));", false},
		{"float initializer", "double a = setjmp(jb);", false},
		{"atomic initializer", "_Atomic int a = setjmp(jb);", false},
		{"bit-precise initializer", "_BitInt(5) a = setjmp(jb);", false},
		{"pointer initializer", "int *a = (int *)setjmp(jb);", false},
		{"array initializer", "int a[2] = { setjmp(jb) };", false},
		{"address initializer", "int *a = &arr[setjmp(jb)];", false},
		{"for declaration", "for (int a = setjmp(jb); a < 0;) ;", false},
		{"sum assignment", "r = 1 + setjmp(jb);", false},
		{"index", "arr[setjmp(jb)] = 1;", false},
		{"element assignment", "arr[0] = setjmp(jb);", false},
		{"dereference assignment", "*p = setjmp(jb);", false},
		{"member assignment", "st.y = setjmp(jb);", false},
		{"bit-field assignment", "st.x = setjmp(jb);", false},
		{"float assignment", "d = setjmp(jb);", false},
		{"atomic assignment", "at = setjmp(jb);", false},
		{"compound assignment", "r += setjmp(jb);", false},
		{"chained assignment", "int a = r = setjmp(jb);", false},
		{"nested assignment", "r = (r = setjmp(jb));", false},
		{"comma assignment", "r = setjmp(jb), r;", false},
		{"conditional assignment", "r = r ? setjmp(jb) : 0;", false},
		{"for update", "for (;; r = setjmp(jb)) break;", false},
		{"for init assignment", "for (r = setjmp(jb); r < 0;) ;", false},
		{"argument", "f(setjmp(jb));", false},
		{"return", "return setjmp(jb);", false},
		{"arithmetic", "(void)(1 + setjmp(jb));", false},
		{"condition assignment", "if (r = setjmp(jb)) r = 1;", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: prelude + tc.body + " return r; }\n", Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
			if err == nil {
				p.Close()
			}
			switch {
			case tc.valid && err != nil:
				t.Fatalf("rejected: %v", err)
			case !tc.valid && (err == nil || !strings.Contains(err.Error(), "setjmp invocation in an invalid context")):
				t.Fatalf("accepted or wrong error: %v", err)
			}
		})
	}
}
