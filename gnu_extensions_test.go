package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// GNU extensions that glibc and Linux headers rely on (docs/REAL-WORLD.md).
// They are on with -std=gnu23 (SourceOptions.GNU) and rejected in strict C23.

func parseGNUTest(t *testing.T, source string, gnu bool) error {
	t.Helper()
	tokens, err := frontend.PreprocessSourceWithOptions(source+"\n", frontend.SourceOptions{GNU: gnu})
	if err != nil {
		return err
	}
	_, err = frontend.ParseIntTranslationUnitWarn(tokens, frontend.HostTarget(), false, gnu, nil)
	return err
}

func TestGNUExtensions(t *testing.T) {
	for _, source := range []string{
		"struct fh { unsigned a; int b; unsigned char f[0]; }; _Static_assert(sizeof(struct fh) == 8, \"s\"); int g(void) { return 0; }",
		"int f(void) { struct S { int n; int a[]; }; struct T { char c; struct S s; }; return sizeof(struct T); }",
		"#define F(a, rest...) f(a, rest)\nint f(int a, int b) { return a; }\nint g(void) { return F(1, 2); }",
		"typedef __signed__ char s8;\n__extension__ typedef long long ll;\nstatic __inline__ int f(const char *__restrict p, __const int x) { return (__typeof__(x))1 + x; }\n_Static_assert(__alignof__(int) == 4, \"a\");\nint g(void) { volatile int __volatile__ *q = 0; (void)q; return 0; }",
		"int x;; int g(void) { return 0; }",
	} {
		if err := parseGNUTest(t, source, true); err != nil {
			t.Errorf("gnu23 rejected %s: %v", source, err)
		}
		if err := parseGNUTest(t, source, false); err == nil {
			t.Errorf("c23 accepted %s", source)
		}
	}
	for _, source := range []string{
		"struct fh { unsigned char f[0]; int b; };",
		"int a[-1];",
		"int f(void) { struct S { int n; int a[]; }; struct T { struct S s; int x; }; return 0; }",
		"int f(void) { struct S { int n; int a[]; }; struct T { struct S s; }; struct T arr[2]; return 0; }",
	} {
		if err := parseGNUTest(t, source, true); err == nil {
			t.Errorf("gnu23 accepted %s", source)
		}
	}
}

// A function pointer converts to and from void * in gnu23 (gcc accepts it as
// an extension) with the named warning function-pointer-to-void; strict C23
// keeps the constraint error.
func TestFunctionPointerVoidConversion(t *testing.T) {
	for _, source := range []string{
		"void *g; void f(void) {} void take(void *p); void h(void) { take(f); }",
		"void f(void) {} void h(void) { void *p = f; (void)p; }",
		"void f(void) {} void *g; void h(void) { g = f; }",
		"void (*fp)(void); void *g; void h(void) { fp = g; }",
		"void take(void (*)(void)); void *g; void h(void) { take(g); }",
		"void (*fp)(void) = 0; void h(void *p) { void (*q)(void) = p; fp = q; }",
	} {
		var warnings []string
		tokens, err := frontend.PreprocessSourceWithOptions(source+"\n", frontend.SourceOptions{GNU: true})
		if err == nil {
			_, err = frontend.ParseIntTranslationUnitWarn(tokens, frontend.HostTarget(), false, true, func(m string) { warnings = append(warnings, m) })
		}
		if err != nil {
			t.Errorf("gnu23 rejected %s: %v", source, err)
		} else if len(warnings) == 0 || ClassifyWarning(warnings[0]) != WarnFunctionPointerToVoid {
			t.Errorf("gnu23 gave no function-pointer-to-void warning for %s: %q", source, warnings)
		}
		if err := parseGNUTest(t, source, false); err == nil {
			t.Errorf("c23 accepted %s", source)
		}
	}
	// A null pointer constant and two object pointers do not warn.
	var warnings []string
	tokens, _ := frontend.PreprocessSourceWithOptions("void (*fp)(void); void h(void) { fp = (void *)0; fp = 0; void *p = 0; (void)p; }\n", frontend.SourceOptions{GNU: true})
	if _, err := frontend.ParseIntTranslationUnitWarn(tokens, frontend.HostTarget(), false, true, func(m string) { warnings = append(warnings, m) }); err != nil || len(warnings) != 0 {
		t.Errorf("null pointer constants: %v %q", err, warnings)
	}
}

func TestFunctionPointerVoidConversionRuns(t *testing.T) {
	const source = `
static int twice(int x) { return x * 2; }
static int call_it(void *p) { int (*fp)(int) = p; return fp(5); }
static void *keep(void *p) { return p; }
int entry(void) {
    void *p = twice;
    int (*back)(int);
    back = keep(twice);
    return call_it(p) + back(11);
}
`
	requireJITHost(t)
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders(), GNU: true, Warning: func(string) {}}}
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		assertProgramResult(t, p, "entry", 32)
	}
}
