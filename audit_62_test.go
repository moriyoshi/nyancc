package nyancc

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// audit62Reject checks that source is diagnosed (N3220 constraint probes).
func audit62Reject(t *testing.T, source string) {
	t.Helper()
	requireJITHost(t)
	prog, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, abi.C)
	if err == nil {
		prog.Close()
		t.Fatalf("expected a diagnostic for:\n%s", source)
	}
}

// A lone apostrophe or quotation mark in a skipped group is a single
// preprocessing token (6.4), not a lexical error, so prose in "#if 0" works.
func TestAudit62SkippedGroupUnmatchedQuote(t *testing.T) {
	auditRun(t, "#if 0\nit's a don't \"unterminated\n#else\n#endif\n#if 0\nL'x u8\"y\n#endif\n"+
		"#if 0\n#error it's not built\n#endif\n#ifdef NEVER\n#pragma don't\n#endif\n"+
		"int f(void) { return 3; }\n", 3)
	// An #error in an active group is reported as #error, not as a lexical error.
	audit62Reject(t, "#error don't build\nint f(void) { return 0; }\n")
}

// An unmatched quote in active code is still diagnosed.
func TestAudit62ActiveGroupUnmatchedQuote(t *testing.T) {
	audit62Reject(t, "int f(void) { const char *s = \"abc; return 0; }\n")
	audit62Reject(t, "int f(void) { return 'a; }\n")
	audit62Reject(t, "#if 1\nint f(void) { return u8'; }\n#endif\n")
}

// The controlling expression of a generic selection is treated as if it had
// undergone lvalue conversion, which drops qualifiers even when the operand
// is a non-lvalue such as a const member of a returned structure (6.5.1.1).
func TestAudit62GenericControlQualifiedRvalue(t *testing.T) {
	auditRun(t, "struct S { const int a; const int *p; } s = {3, 0};\nstruct S g(void) { return s; }\n"+
		"int f(void) { return _Generic(g().a, int: 1, const int: 2, default: 4) + "+
		"_Generic(g().p, const int *: 10, int *: 20, default: 40); }\n", 11)
}

// Large initializers must not take quadratic time: every element used to
// rescan all earlier elements to find overridden subobjects.
func TestAudit62LargeInitializerLinear(t *testing.T) {
	var scalars, pairs, designated strings.Builder
	const n = 60000
	for i := 0; i < n; i++ {
		scalars.WriteString("1,")
		pairs.WriteString("{1,2},")
		fmt.Fprintf(&designated, "[%d]=%d,", i, i%7)
	}
	designated.WriteString("[3]=100,[5]={0}")
	start := time.Now()
	auditRun(t, "int a[] = {"+scalars.String()+"5};\n"+
		"struct P { int x, y; } b[] = {"+pairs.String()+"{3,4}};\n"+
		"struct P c[2][1] = {{{1,2}}, [0] = {{3,4}}};\n"+
		"int d[] = {"+designated.String()+"};\n"+
		"int f(void) { return (sizeof a / sizeof *a == 60001 ? 1 : 0) + a[60000] + b[60000].y + c[0][0].x + c[1][0].x + d[3] + d[5] + d[6] + "+
		"(sizeof d / sizeof *d == 60000 ? 1000 : 0); }\n",
		1+5+4+3+0+100+0+6+1000)
	if elapsed := time.Since(start); elapsed > 30*time.Second*slowFactor() {
		t.Fatalf("initializer took %v", elapsed)
	}
}
