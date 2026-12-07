package nyancc

// Tests of the two compile-time unwind guards of docs/DESIGN-unwind.md 2.3
// (unwind_checks.go): the warning for a try that nothing can unwind into, and
// the error for an unconditional raise in a function that is certainly
// entered from native code.

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const checkPre = "#include <stdunwind.h>\n#include <stdio.h>\n#include <string.h>\n#include <stdlib.h>\n#include <math.h>\nunwind_tag(int) E;\n"

// unwindGuardRun translates the sources (units a.c, b.c, ...) and runs the
// guards. whole says the units are a whole JIT program.
func unwindGuardRun(t *testing.T, arch string, whole bool, sources ...string) (warnings []string, err error) {
	t.Helper()
	var units []*frontend.IntTranslationUnit
	for i, src := range sources {
		name := string(rune('a'+i)) + ".c"
		unit, err := translateIntUnitForTarget(TranslationUnit{Source: src, Options: SourceOptions{Name: name, Hosted: true, IncludeFS: StandardHeaders(), Warning: func(s string) { warnings = append(warnings, s) }}}, arch)
		if err != nil {
			t.Fatalf("translate %s: %v", name, err)
		}
		units = append(units, unit)
	}
	bindUnwindSafeLibrary(units, NativeSymbols{})
	_, err = checkAsyncSignalSafetyMode(units, arch, whole)
	return warnings, err
}

var tryWarningText = regexp.MustCompile(`^a\.c:(\d+):(\d+): warning: nothing in the body of this try can raise`)

func TestUselessTryWarning(t *testing.T) {
	for _, arch := range []string{"arm64", "amd64"} {
		for _, tc := range []struct {
			name string
			src  string
			want []int // lines of the warned try statements
		}{
			{"empty body", "int f(void) {\n    try { } catch (...) { }\n    return 0;\n}\n", []int{2}},
			{"no call at all", "int f(int x) {\n    int y = 0;\n    try { y = x + 1; } catch (&E, int e) { y = e; }\n    return y;\n}\n", []int{3}},
			{"calls of known non-raising functions of the program", "static int add(int a, int b) { return a + b; }\nstatic int twice(int a) { return add(a, a); }\nint f(void) {\n    int y = 0;\n    try { y = twice(3); } catch (...) { }\n    return y;\n}\n", []int{5}},
			{"recursion without a raise", "static int fact(int n) { return n < 2 ? 1 : n * fact(n - 1); }\nstatic int ping(int n);\nstatic int pong(int n) { return n ? ping(n - 1) : 0; }\nstatic int ping(int n) { return n ? pong(n - 1) : 0; }\nint f(void) {\n    try { fact(5); ping(4); } catch (...) { }\n    return 0;\n}\n", []int{6}},
			{"library functions known not to raise", "int f(const char *s) {\n    char buf[16];\n    try { strlen(s); memcpy(buf, s, 4); printf(\"%d\", 1); free(malloc(4)); sqrt(2.0); } catch (...) { }\n    return 0;\n}\n", []int{3}},
			{"a handler does not count", "int f(void) {\n    try {\n    } catch (&E, int e) { raise(&E, e); }\n    return 0;\n}\n", []int{2}},
			{"a raise after the try does not count", "int f(void) {\n    try { } catch (...) { }\n    raise(&E, 1);\n    return 0;\n}\n", []int{2}},
			{"nested, both useless", "int f(void) {\n    try {\n        try { } catch (...) { }\n    } catch (...) { }\n    return 0;\n}\n", []int{2, 3}},
			{"clean-up that does not raise", "static void note(int *p) { (void)p; }\nint f(void) {\n    try { [[nyancc::cleanup(note)]] int a = 1; (void)a; } catch (...) { }\n    return 0;\n}\n", []int{3}},
			{"inner try useless, outer reached by a raise", "int f(void) {\n    try {\n        try { } catch (...) { }\n        raise(&E, 1);\n    } catch (...) { }\n    return 0;\n}\n", []int{3}},
			{"a macro of the user", "#define GUARD(body) try { body } catch (...) { }\nint f(void) {\n    GUARD(strlen(\"a\");)\n    return 0;\n}\n", []int{3}},
		} {
			t.Run(arch+"/"+tc.name, func(t *testing.T) {
				warnings, err := unwindGuardRun(t, arch, true, checkPre+tc.src)
				if err != nil {
					t.Fatalf("error: %v", err)
				}
				// Lines are counted from the first line of the test source.
				offset := strings.Count(checkPre, "\n")
				var got []int
				for _, w := range warnings {
					m := tryWarningText.FindStringSubmatch(w)
					if m == nil {
						t.Fatalf("not a try warning with file:line:col: %q", w)
					}
					var line int
					for _, d := range m[1] {
						line = line*10 + int(d-'0')
					}
					got = append(got, line-offset)
					if !strings.Contains(w, `in expansion of macro "try" at a.c:`) {
						t.Errorf("no macro expansion note: %q", w)
					}
				}
				if len(got) != len(tc.want) {
					t.Fatalf("warned lines %v, want %v\n%q", got, tc.want, warnings)
				}
				for i := range got {
					if got[i] != tc.want[i] {
						t.Errorf("warned lines %v, want %v", got, tc.want)
					}
				}
			})
		}
	}
}

func TestUselessTryNoWarning(t *testing.T) {
	for _, tc := range []struct{ name, src string }{
		{"raise in the body", "int f(void) { try { raise(&E, 1); } catch (...) { } return 0; }\n"},
		{"conditional raise", "int f(int x) { try { if (x) raise(&E, 1); } catch (...) { } return 0; }\n"},
		{"raise built by a user macro", "#define FAIL(n) raise(&E, n)\nint f(void) { try { FAIL(2); } catch (...) { } return 0; }\n"},
		{"call through a pointer", "int f(void (*p)(void)) { try { p(); } catch (...) { } return 0; }\n"},
		{"call through a pointer in a member", "struct ops { void (*run)(void); };\nint f(struct ops *o) { try { o->run(); } catch (...) { } return 0; }\n"},
		{"extern function without a body", "void external(void);\nint f(void) { try { external(); } catch (...) { } return 0; }\n"},
		{"function that raises", "static void boom(void) { raise(&E, 1); }\nint f(void) { try { boom(); } catch (...) { } return 0; }\n"},
		{"function that raises transitively", "static void boom(void) { raise(&E, 1); }\nstatic void mid(int n) { if (n) boom(); }\nstatic void top(void) { mid(1); }\nint f(void) { try { top(); } catch (...) { } return 0; }\n"},
		{"transitively through an extern function", "void external(void);\nstatic void mid(void) { external(); }\nint f(void) { try { mid(); } catch (...) { } return 0; }\n"},
		{"transitively through a pointer", "static void mid(void (*p)(void)) { p(); }\nint f(void (*p)(void)) { try { mid(p); } catch (...) { } return 0; }\n"},
		{"recursion that raises", "static int deep(int n) { if (n == 0) raise(&E, 1); return deep(n - 1); }\nint f(void) { try { deep(3); } catch (...) { } return 0; }\n"},
		{"nested try with a raise", "int f(void) { try { try { raise(&E, 1); } catch (&V, long e) { } } catch (...) { } return 0; }\n"},
		{"reraise in an inner handler", "void ext(void);\nint f(void) { try { try { ext(); } catch (...) { reraise; } } catch (...) { } return 0; }\n"},
		{"bundled qsort", "static int cmp(const void *a, const void *b) { raise(&E, 1); return 0; }\nint f(void) { int v[2] = {2, 1}; try { qsort(v, 2, sizeof v[0], cmp); } catch (...) { } return 0; }\n"},
		{"clean-up that raises", "static void boom(int *p) { raise(&E, 1); }\nint f(void) { try { [[nyancc::cleanup(boom)]] int a = 1; (void)a; } catch (...) { } return 0; }\n"},
		{"longjmp", "#include <setjmp.h>\nint f(jmp_buf b) { try { longjmp(b, 1); } catch (...) { } return 0; }\n"},
		{"setjmp", "#include <setjmp.h>\nint f(jmp_buf b) { try { if (setjmp(b)) return 1; } catch (...) { } return 0; }\n"},
		{"the C raise", "#include <signal.h>\nint f(void) { try { (raise)(SIGTERM); } catch (...) { } return 0; }\n"},
		{"threads and callbacks", "#include <threads.h>\nstatic int run(void *p) { return 0; }\nint f(void) { thrd_t t; try { thrd_create(&t, run, 0); } catch (...) { } return 0; }\n"},
		{"function with unknown name from a header", "int mystery(int);\nint f(void) { try { mystery(1); } catch (...) { } return 0; }\n"},
		{"a function a library may define differently", "int f(void) { try { atexit(0); } catch (...) { } return 0; }\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := checkPre + "unwind_tag(long) V;\n" + tc.src
			warnings, err := unwindGuardRun(t, "arm64", true, src)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			if len(warnings) != 0 {
				t.Errorf("warnings: %q", warnings)
			}
		})
	}
}

// A function another unit defines can raise: the whole program is searched.
func TestUselessTryAcrossUnits(t *testing.T) {
	user := checkPre + "void other(void);\nvoid quiet(void);\nint f(void) {\n    try { other(); } catch (...) { }\n    try { quiet(); } catch (...) { }\n    return 0;\n}\n"
	warnings, err := unwindGuardRun(t, "arm64", true, user,
		checkPre+"void other(void) { raise(&E, 1); }\nvoid quiet(void) { }\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.HasPrefix(warnings[0], "a.c:") || !strings.Contains(warnings[0], "warning: nothing in the body") {
		t.Fatalf("warnings: %q", warnings)
	}
	line := strings.Count(checkPre, "\n") + 5
	if !strings.HasPrefix(warnings[0], "a.c:"+strconv.Itoa(line)+":") {
		t.Errorf("want the second try (line %d): %q", line, warnings[0])
	}
}

// --- unconditional raise at a boundary ---

func wantBoundaryError(t *testing.T, err error, function, line string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted: want an error about %q", function)
	}
	text := err.Error()
	if !regexp.MustCompile(`^a\.c:` + line + `:\d+: raise of tag &E in "` + function + `" is unconditional`).MatchString(text) {
		t.Fatalf("diagnostic does not name file:line:col and the function:\n%s", text)
	}
	if !strings.Contains(text, `in expansion of macro "raise" at a.c:`+line+":") {
		t.Errorf("no macro expansion note:\n%s", text)
	}
}

func TestUnconditionalRaiseAtBoundaryErrors(t *testing.T) {
	native := checkPre + "void native_sort(int *, int, int (*)(const void *, const void *));\nvoid native_once(void (*)(void));\n"
	for _, arch := range []string{"arm64", "amd64"} {
		for _, tc := range []struct {
			name  string
			whole bool
			src   string
			fn    string
			line  string // of the raise, counted from the first line of src
		}{
			{"comparator passed to a native sort", true, "static int cmp(const void *a, const void *b) {\n    raise(&E, 1);\n    return 0;\n}\nint f(int *v) { native_sort(v, 2, cmp); return 0; }\n", "cmp", "2"},
			{"after calls and declarations", true, "static int cmp(const void *a, const void *b) {\n    int x = *(const int *)a;\n    printf(\"%d\", x);\n    raise(&E, x);\n    return 0;\n}\nint f(int *v) { native_sort(v, 2, cmp); return 0; }\n", "cmp", "4"},
			{"inside a plain block", true, "static int cmp(const void *a, const void *b) {\n    {\n        raise(&E, 1);\n    }\n    return 0;\n}\nint f(int *v) { native_sort(v, 2, cmp); return 0; }\n", "cmp", "3"},
			{"behind a cast and an address-of", true, "static void cb(void) {\n    raise(&E, 1);\n}\nint f(void) { native_once((void (*)(void))&cb); return 0; }\n", "cb", "2"},
			{"callback with a clean-up of its own", true, "static void note(int *p) {}\nstatic void cb(void) {\n    [[nyancc::cleanup(note)]] int a = 1;\n    raise(&E, 1);\n}\nint f(void) { native_once(cb); return 0; }\n", "cb", "4"},
			{"the same function passed twice", true, "static void cb(void) {\n    raise(&E, 1);\n}\nint f(void) { native_once(cb); native_once(cb); return 0; }\n", "cb", "2"},
			{"extern Go entry", false, "extern \"Go\" int entry(int x) {\n    raise(&E, x);\n    return 0;\n}\n", "entry", "2"},
			{"extern Go entry not called by the program", false, "extern \"Go\" int entry(int x) {\n    printf(\"x\");\n    raise(&E, x);\n    return 0;\n}\nint other(void) { return 1; }\n", "entry", "3"},
			{"non-static callback in a whole program", true, "int cmp(const void *a, const void *b) {\n    raise(&E, 1);\n    return 0;\n}\nint f(int *v) { native_sort(v, 2, cmp); return 0; }\n", "cmp", "2"},
		} {
			t.Run(arch+"/"+tc.name, func(t *testing.T) {
				_, err := unwindGuardRun(t, arch, tc.whole, native+tc.src)
				line := strconv.Itoa(strings.Count(native, "\n") + int(tc.line[0]-'0'))
				wantBoundaryError(t, err, tc.fn, line)
			})
		}
	}
}

func TestUnconditionalRaiseAtBoundaryAccepted(t *testing.T) {
	native := checkPre + "#include <signal.h>\nvoid native_sort(int *, int, int (*)(const void *, const void *));\nvoid native_once(void (*)(void));\n"
	for _, tc := range []struct {
		name  string
		whole bool
		src   string
	}{
		{"raise under an if", false, "static void cb(int *p) { if (p) raise(&E, 1); }\nstatic void cb0(void) { if (rand()) raise(&E, 1); }\nint f(void) { native_once(cb0); return 0; }\n"},
		{"raise under an else", false, "static void cb(void) { if (rand()) return; else raise(&E, 1); }\nint f(void) { native_once(cb); return 0; }\n"},
		{"raise after a possible return", false, "static void cb(void) { if (rand()) return; raise(&E, 1); }\nint f(void) { native_once(cb); return 0; }\n"},
		{"raise after a loop", false, "static void cb(void) { for (int i = 0; i < 3; i++) { if (i == 2) return; } raise(&E, 1); }\nint f(void) { native_once(cb); return 0; }\n"},
		{"raise after a goto", false, "static void cb(void) { goto out; raise(&E, 1); out: ; }\nint f(void) { native_once(cb); return 0; }\n"},
		{"raise after a label", false, "static void cb(int n) { if (n) goto out; out: raise(&E, 1); }\nstatic void cb0(void) { cb(1); }\nint f(void) { native_once(cb0); return 0; }\n"},
		{"raise after exit", false, "static void cb(void) { exit(0); raise(&E, 1); }\nint f(void) { native_once(cb); return 0; }\n"},
		{"raise after a call that never returns", false, "[[noreturn]] static void die(void) { exit(1); }\nstatic void cb(void) { die(); raise(&E, 1); }\nint f(void) { native_once(cb); return 0; }\n"},
		{"raise after a call through a pointer", false, "static void cb(void (*p)(void)) { p(); raise(&E, 1); }\nstatic void cb0(void) { cb(0); }\nint f(void) { native_once(cb0); return 0; }\n"},
		{"raise after a switch", false, "static void cb(int n) { switch (n) { case 0: return; } raise(&E, 1); }\nstatic void cb0(void) { cb(1); }\nint f(void) { native_once(cb0); return 0; }\n"},
		{"inside a try of the same function", false, "static void cb(void) { try { raise(&E, 1); } catch (...) { } }\nint f(void) { native_once(cb); return 0; }\n"},
		{"after a try of the same function", false, "static void cb(void) { try { strlen(\"\"); } catch (...) { } raise(&E, 1); }\nint f(void) { native_once(cb); return 0; }\n"},
		{"called from nyancc code and never passed out", false, "static void helper(void) { raise(&E, 1); }\nint f(void) { try { helper(); } catch (...) { } return 0; }\n"},
		{"called from nyancc code and passed out", false, "static void helper(void) { raise(&E, 1); }\nint f(void) { try { helper(); } catch (...) { } native_once(helper); return 0; }\n"},
		{"called through a pointer of nyancc code", false, "static void helper(void) { raise(&E, 1); }\nint f(void) { void (*p)(void) = helper; try { p(); } catch (...) { } return 0; }\n"},
		{"stored in a table", false, "static void helper(void) { raise(&E, 1); }\nstatic void (*table[1])(void) = { helper };\nint f(void) { native_once(table[0]); return 0; }\n"},
		{"passed to a function of the program", false, "static void helper(void) { raise(&E, 1); }\nstatic void relay(void (*p)(void)) { native_once(p); }\nint f(void) { relay(helper); return 0; }\n"},
		{"returned", false, "static void helper(void) { raise(&E, 1); }\nvoid (*get(void))(void) { return helper; }\nint f(void) { return get() != 0; }\n"},
		{"the bundled qsort is not native", false, "static int cmp(const void *a, const void *b) { raise(&E, 1); return 0; }\nint f(int *v) { try { qsort(v, 2, sizeof *v, cmp); } catch (...) { } return 0; }\n"},
		{"the bundled bsearch is not native", false, "static int cmp(const void *a, const void *b) { raise(&E, 1); return 0; }\nint f(int *v) { try { bsearch(v, v, 2, sizeof *v, cmp); } catch (...) { } return 0; }\n"},
		{"a static function without call or reference is not a boundary", false, "[[maybe_unused]] static void unused(void) { raise(&E, 1); }\nint f(void) { return 0; }\n"},
		{"an unknown native function in object output may be another nyancc object", false, "static void cb(void) { raise(&E, 1); }\nint f(void) { native_once(cb); return 0; }\n"},
		{"a non-static callback in a partial program stays at run time", false, "int cmp(const void *a, const void *b) { raise(&E, 1); return 0; }\nint f(int *v) { native_sort(v, 2, cmp); return 0; }\n"},
		{"an exported function in an object stays at run time", false, "int api(int x) { raise(&E, x); return 0; }\n"},
		{"an exported function of a whole program stays at run time", true, "int api(int x) { raise(&E, x); return 0; }\n"},
		{"main is a chain root", true, "int main(void) { raise(&E, 1); return 0; }\n"},
		{"an exported function that the program calls", true, "int api(int x) { raise(&E, x); return 0; }\nint f(void) { try { api(1); } catch (...) { } return 0; }\n"},
		{"extern Go entry that the program calls", false, "extern \"Go\" int entry(int x) { raise(&E, x); return 0; }\nint f(void) { try { entry(1); } catch (...) { } return 0; }\n"},
		{"extern Go entry under an if", false, "extern \"Go\" int entry(int x) { if (x) raise(&E, x); return 0; }\n"},
		{"extern Go entry with a try", false, "extern \"Go\" int entry(int x) { try { raise(&E, x); } catch (...) { } return 0; }\n"},
		{"callback of a bundled library function", false, "static void cb(void) { raise(&E, 1); }\nint f(void) { atexit(cb); return 0; }\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := native + tc.src
			_, err := unwindGuardRun(t, "arm64", tc.whole, src)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
		})
	}
}

// The handler of a signal is a boundary the async-signal guard already
// decides; the new guard leaves it to that one.
func TestUnconditionalRaiseInSignalHandler(t *testing.T) {
	pre := checkPre + "#include <signal.h>\n"
	_, err := unwindGuardRun(t, "arm64", true, pre+"static void h(int s) {\n    raise(&E, s);\n}\nint f(void) { signal(SIGTERM, h); return 0; }\n")
	if err == nil || !regexp.MustCompile(`^a\.c:\d+:\d+: call to "raise" in a signal handler: no try statement is active`).MatchString(err.Error()) {
		t.Fatalf("want the signal handler error, got %v", err)
	}
	_, err = unwindGuardRun(t, "arm64", true, pre+"static void h(int s) {\n    try { raise(&E, s); } catch (&E, int e) { }\n}\nint f(void) { signal(SIGTERM, h); return 0; }\n")
	if err != nil {
		t.Fatalf("a raise inside a try of the handler: %v", err)
	}
}

// Two units: a callback defined in one and handed to a native function in the
// other (the declaration is all the first unit has).
func TestUnconditionalRaiseAcrossUnits(t *testing.T) {
	cb := checkPre + "int cmp(const void *a, const void *b) {\n    raise(&E, 1);\n    return 0;\n}\n"
	user := "#include <stdlib.h>\nint cmp(const void *, const void *);\nint f(int *v) { qsort(v, 2, sizeof *v, cmp); return 0; }\n"
	_, err := unwindGuardRun(t, "arm64", true, cb, user)
	wantBoundaryError(t, err, "cmp", strconv.Itoa(strings.Count(checkPre, "\n")+2))
	// The same two units where the second also calls the function.
	_, err = unwindGuardRun(t, "arm64", true, cb, user+"int g(void) { return cmp(0, 0); }\n")
	if err != nil {
		t.Fatalf("a direct call elsewhere: %v", err)
	}
}

// A program whose caller supplies its own qsort (NativeSymbols) keeps the
// native function: its comparator is entered from native code.
func TestUnconditionalRaiseNativeQsortBinding(t *testing.T) {
	src := checkPre + "static int cmp(const void *a, const void *b) {\n    raise(&E, 1);\n    return 0;\n}\nint f(int *v) { qsort(v, 2, sizeof *v, cmp); return 0; }\n"
	unit, err := translateIntUnitForTarget(TranslationUnit{Source: src, Options: SourceOptions{Name: "a.c", Hosted: true, IncludeFS: StandardHeaders(), Warning: func(string) {}}}, "arm64")
	if err != nil {
		t.Fatal(err)
	}
	units := []*frontend.IntTranslationUnit{unit}
	bindUnwindSafeLibrary(units, NativeSymbols{Functions: map[string]uintptr{"qsort": 1}})
	_, err = checkAsyncSignalSafetyMode(units, "arm64", false)
	wantBoundaryError(t, err, "cmp", strconv.Itoa(strings.Count(checkPre, "\n")+2))
	if err != nil && !strings.Contains(err.Error(), `passed to "qsort"`) {
		t.Errorf("the message does not name qsort: %v", err)
	}
}
