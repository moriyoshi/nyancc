package nyancc

import (
	"fmt"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

var r5StandardHeaders = []string{
	"assert.h", "complex.h", "ctype.h", "errno.h", "fenv.h", "float.h", "inttypes.h",
	"iso646.h", "limits.h", "locale.h", "math.h", "setjmp.h", "signal.h", "stdalign.h",
	"stdarg.h", "stdatomic.h", "stdbit.h", "stdbool.h", "stdckdint.h", "stddef.h",
	"stdint.h", "stdio.h", "stdlib.h", "stdnoreturn.h", "string.h", "tgmath.h",
	"threads.h", "time.h", "uchar.h", "wchar.h", "wctype.h",
}

func r5Compile(t *testing.T, hosted bool, source string) error {
	t.Helper()
	unit := TranslationUnit{Source: source, Options: SourceOptions{Hosted: hosted, IncludeFS: StandardHeaders()}}
	prog, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, abi.C)
	if err == nil {
		prog.Close()
	}
	return err
}

// Each header is self-contained (7.1.2p4): it compiles alone, and including
// it twice, or after any other header, in either order, is harmless.
func TestAuditR5HeadersSelfContainedPairs(t *testing.T) {
	if testing.Short() {
		t.Skip("compiles about a thousand programs")
	}
	requireJITHost(t)
	for _, a := range r5StandardHeaders {
		src := fmt.Sprintf("#include <%s>\n#include <%s>\nint f(void) { return 0; }\n", a, a)
		if err := r5Compile(t, true, src); err != nil {
			t.Errorf("%s twice: %v", a, err)
		}
		for _, b := range r5StandardHeaders {
			if a == b {
				continue
			}
			src := fmt.Sprintf("#include <%s>\n#include <%s>\n#include <%s>\nint f(void) { return 0; }\n", a, b, a)
			if err := r5Compile(t, true, src); err != nil {
				t.Errorf("%s %s %s: %v", a, b, a, err)
			}
		}
	}
}

// A header must not declare identifiers that belong to other headers
// (7.1.2p5 and Annex B): a program may use these names itself.
func TestAuditR5HeaderLeaks(t *testing.T) {
	requireJITHost(t)
	leaks := map[string][]string{
		"inttypes.h":  {"NULL", "offsetof", "unreachable", "ptrdiff_t", "max_align_t", "nullptr_t", "size_t"},
		"stdbit.h":    {"NULL", "offsetof", "unreachable", "ptrdiff_t", "max_align_t", "nullptr_t", "INT32_MAX", "UINT8_MAX", "INTMAX_MAX", "SIZE_MAX"},
		"threads.h":   {"time", "time_t", "clock", "clock_t", "difftime", "mktime", "gmtime", "tm", "strftime", "CLOCKS_PER_SEC", "TIME_UTC", "NULL"},
		"stdio.h":     {"time_t", "wchar_t", "ptrdiff_t", "offsetof", "unreachable", "INT_MAX", "UINT8_MAX"},
		"stdlib.h":    {"ptrdiff_t", "offsetof", "unreachable", "INT_MAX", "time_t", "UINT8_MAX"},
		"string.h":    {"ptrdiff_t", "offsetof", "unreachable", "wchar_t", "INT_MAX"},
		"time.h":      {"ptrdiff_t", "wchar_t", "offsetof", "unreachable"},
		"wchar.h":     {"ptrdiff_t", "offsetof", "unreachable", "time_t", "UINT8_MAX"},
		"uchar.h":     {"ptrdiff_t", "wchar_t", "offsetof", "unreachable", "UINT8_MAX"},
		"locale.h":    {"ptrdiff_t", "size_t", "offsetof", "unreachable", "wchar_t"},
		"ctype.h":     {"size_t", "ptrdiff_t", "wchar_t", "NULL", "offsetof"},
		"signal.h":    {"size_t", "ptrdiff_t", "wchar_t", "NULL", "offsetof"},
		"setjmp.h":    {"size_t", "ptrdiff_t", "wchar_t", "NULL", "offsetof"},
		"math.h":      {"size_t", "ptrdiff_t", "wchar_t", "NULL", "offsetof"},
		"fenv.h":      {"size_t", "ptrdiff_t", "wchar_t", "NULL", "offsetof"},
		"errno.h":     {"size_t", "ptrdiff_t", "wchar_t", "NULL", "offsetof"},
		"assert.h":    {"size_t", "ptrdiff_t", "wchar_t", "NULL", "offsetof"},
		"stdint.h":    {"NULL", "ptrdiff_t", "size_t", "offsetof", "unreachable"},
		"stdatomic.h": {"offsetof", "unreachable", "wchar_t", "NULL"},
	}
	for header, names := range leaks {
		for _, name := range names {
			// A macro or a typedef of a different type with that name conflicts.
			src := fmt.Sprintf("#include <%s>\n#ifdef %s\n#error %s is a macro\n#endif\nstruct r5_%s { int %s; };\nint f(void) { return 0; }\n", header, name, name, name, name)
			if err := r5Compile(t, true, src); err != nil {
				t.Errorf("<%s> leaks macro %s: %v", header, name, err)
			}
			src = fmt.Sprintf("#include <%s>\nenum { %s = 1 };\nint f(void) { return %s - 1; }\n", header, name, name)
			if err := r5Compile(t, true, src); err != nil && !strings.Contains(err.Error(), "unreachable") {
				t.Errorf("<%s> leaks identifier %s: %v", header, name, err)
			}
		}
	}
}

// A header must not use non-reserved identifiers in its own declarations or
// macro bodies that a program could define as macros (7.1.3p1, 7.1.2): the
// parameter and local names used by the headers are unreachable from user
// macros.
func TestAuditR5HeadersTolerateUserMacros(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	names := strings.Fields(`a b c d e f g h i j k l m n o p q r s t u v w x y z size type value base str buf len
count result arg args ptr src dest format stream mode name nmemb key compar timer res lhs rhs mant sig env val flag
order obj desired expected failure success width rnd state ps pc8 pc16 pc32 c8 c16 c32 mb wc wcs s1 s2 n1 n2 locale
category nptr endptr T op suffix b8 b16 b32 b64 uc us ui ul ull member designator dst fn func handler id cnd mtx thr
tss dtor once ap list fmt fp pos whence offset origin x1 x2 mask excepts rounding envp flagp modep`)
	var prefix strings.Builder
	for _, name := range names {
		fmt.Fprintf(&prefix, "#define %s +\n", name)
	}
	for _, header := range r5StandardHeaders {
		if err := r5Compile(t, true, prefix.String()+"#include <"+header+">\nint probe_function(void) { return 0; }\n"); err != nil {
			t.Errorf("<%s> with user macros: %v", header, err)
		}
	}
}
