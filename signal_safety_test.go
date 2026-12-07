package nyancc

// Tests of the compile-time half of the async-signal-safety guard
// (docs/DESIGN-unwind.md 2.4, signal_safety.go). The run-time half is tested
// in signal_safety_linux_test.go.

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"regexp"
	"strings"
	"testing"
)

// signalUnits translates sources (hosted, with nyancc's headers) and runs the
// compile-time guard on them, without linking, so a function that the host
// cannot resolve does not matter. Several sources are several translation
// units, named a.c, b.c, ...
func signalUnits(t *testing.T, arch string, sources ...string) error {
	t.Helper()
	var units []*frontend.IntTranslationUnit
	for i, src := range sources {
		name := string(rune('a'+i)) + ".c"
		unit, err := translateIntUnitForTarget(TranslationUnit{Source: src, Options: SourceOptions{Name: name, Hosted: true, IncludeFS: StandardHeaders(), Warning: func(string) {}}}, arch)
		if err != nil {
			t.Fatalf("translate %s: %v", name, err)
		}
		units = append(units, unit)
	}
	_, err := checkAsyncSignalSafety(units, arch)
	return err
}

// wantSignalError checks a diagnostic: it starts with file:line:col, names the
// offending function and the chain of functions from the handler.
func wantSignalError(t *testing.T, err error, callee string, chain ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted: want an error about %q", callee)
	}
	text := err.Error()
	if !regexp.MustCompile(`^[a-z]\.c:\d+:\d+: call to "` + regexp.QuoteMeta(callee) + `" in a signal handler`).MatchString(text) {
		t.Fatalf("diagnostic does not start with file:line:col and the call to %q:\n%s", callee, text)
	}
	at := strings.Index(text, "call chain")
	if at < 0 {
		t.Fatalf("diagnostic has no call chain:\n%s", text)
	}
	tail := text[at:]
	prev := -1
	for _, name := range append(append([]string{}, chain...), callee) {
		i := strings.Index(tail, "> "+name+" (called at") + 2
		if name == chain[0] {
			i = strings.Index(tail, "\n\t\t"+name+"\n") + 3
		}
		if i < 3 || i <= prev {
			t.Fatalf("call chain lacks %q in order (%v -> %s):\n%s", name, chain, callee, text)
		}
		prev = i
	}
}

// The unsafe families of the design: each is called by a handler, directly
// and through a helper, and must produce an error that names the chain.
var signalUnsafeFamilies = []struct {
	name, include, call string
}{
	{"printf", "stdio.h", `printf("x\n")`},
	{"fprintf", "stdio.h", `fprintf(stderr, "x")`},
	{"snprintf", "stdio.h", `snprintf((char *)0, 0, "x")`},
	{"puts", "stdio.h", `puts("x")`},
	{"fputs", "stdio.h", `fputs("x", stderr)`},
	{"fflush", "stdio.h", `fflush(stdout)`},
	{"fopen", "stdio.h", `fopen("f", "r")`},
	{"perror", "stdio.h", `perror("x")`},
	{"malloc", "stdlib.h", `malloc(8)`},
	{"calloc", "stdlib.h", `calloc(1, 8)`},
	{"realloc", "stdlib.h", `realloc((void *)0, 8)`},
	{"free", "stdlib.h", `free((void *)0)`},
	{"exit", "stdlib.h", `exit(1)`},
	{"atexit", "stdlib.h", `atexit(cb)`},
	{"getenv", "stdlib.h", `getenv("HOME")`},
	{"qsort", "stdlib.h", `qsort(buf, 4, 4, cmp)`},
	{"bsearch", "stdlib.h", `bsearch(buf, buf, 4, 4, cmp)`},
	{"rand", "stdlib.h", `rand()`},
	{"system", "stdlib.h", `system("true")`},
	{"strerror", "string.h", `strerror(1)`},
	{"strtok", "string.h", `strtok((char *)0, " ")`},
	{"localtime", "time.h", `localtime(&now)`},
	{"gmtime", "time.h", `gmtime(&now)`},
	{"mktime", "time.h", `mktime(&tmv)`},
	{"strftime", "time.h", `strftime(buf, 4, "%Y", &tmv)`},
	{"setlocale", "locale.h", `setlocale(0, "C")`},
	{"mtx_lock", "threads.h", `mtx_lock(&mutex)`},
}

const signalFamilyDecls = `
static char buf[16];
static time_t now;
static struct tm tmv;
static void cb(void) {}
static int cmp(const void *a, const void *b) { return 0; }
#if defined(__NYANCC_THREADS)
#endif
`

func familySource(f struct{ name, include, call string }, via string) string {
	extra := ""
	if f.include != "time.h" {
		extra = "#include <time.h>\n"
	}
	if f.include != "threads.h" {
		extra += "#include <threads.h>\n"
	}
	decls := signalFamilyDecls + "static mtx_t mutex;\n"
	body := fmt.Sprintf("%s;", f.call)
	switch via {
	case "direct":
		return fmt.Sprintf("#include <signal.h>\n#include <stdio.h>\n#include <stdlib.h>\n#include <string.h>\n%s#include <%s>\n%s\nstatic void h(int s) { %s }\nint main(void) { signal(SIGUSR1, h); return 0; }\n", extra, f.include, decls, body)
	default:
		return fmt.Sprintf("#include <signal.h>\n#include <stdio.h>\n#include <stdlib.h>\n#include <string.h>\n%s#include <%s>\n%s\nstatic void helper(void) { %s }\nstatic void h(int s) { helper(); }\nint main(void) { signal(SIGUSR1, h); return 0; }\n", extra, f.include, decls, body)
	}
}

func TestSignalUnsafeFamilies(t *testing.T) {
	for _, arch := range []string{"arm64", "amd64"} {
		for _, f := range signalUnsafeFamilies {
			t.Run(arch+"/"+f.name+"/direct", func(t *testing.T) {
				wantSignalError(t, signalUnits(t, arch, familySource(f, "direct")), f.name, "h")
			})
			t.Run(arch+"/"+f.name+"/chain", func(t *testing.T) {
				wantSignalError(t, signalUnits(t, arch, familySource(f, "chain")), f.name, "h", "helper")
			})
		}
	}
}

func TestSignalChainThroughSeveralFunctionsAndUnits(t *testing.T) {
	err := signalUnits(t, "arm64", `
#include <signal.h>
void log_it(int);
static void h(int s) { log_it(s); }
int main(void) { signal(SIGINT, h); return 0; }
`, `
#include <stdio.h>
static void format(int s) { printf("%d\n", s); }
static void emit(int s) { format(s); }
void log_it(int s) { emit(s); }
`)
	wantSignalError(t, err, "printf", "h", "log_it", "emit", "format")
	if !strings.Contains(err.Error(), "b.c:") || !strings.Contains(err.Error(), "a.c:") {
		t.Fatalf("the chain should name both files:\n%v", err)
	}
}

func TestSignalCleanupAndDeferAreChecked(t *testing.T) {
	err := signalUnits(t, "arm64", `
#include <signal.h>
#include <stdio.h>
static void note(int *p) { printf("%d", *p); }
static void h(int s) { [[nyancc::cleanup(note)]] int x = s; (void)x; }
int main(void) { signal(SIGINT, h); return 0; }
`)
	wantSignalError(t, err, "printf", "h", "note")

	err = signalUnits(t, "arm64", `
#include <signal.h>
#include <stdlib.h>
static void h(int s) { [[nyancc::defer]] free((void *)0); }
int main(void) { signal(SIGINT, h); return 0; }
`)
	wantSignalError(t, err, "free", "h")

	// A clean-up function that is itself safe is fine.
	if err := signalUnits(t, "arm64", `
#include <signal.h>
long write(int, const void *, unsigned long);
static void note(int *p) { write(2, "x", 1); }
static void h(int s) { [[nyancc::cleanup(note)]] int x = s; [[nyancc::defer]] write(2, "y", 1); (void)x; }
int main(void) { signal(SIGINT, h); return 0; }
`); err != nil {
		t.Fatal(err)
	}
}

func TestSignalMacroExpansionNote(t *testing.T) {
	err := signalUnits(t, "arm64", `
#include <signal.h>
#include <stdio.h>
#define LOG(x) printf("%d\n", x)
static void h(int s) { LOG(s); }
int main(void) { signal(SIGINT, h); return 0; }
`)
	wantSignalError(t, err, "printf", "h")
	if !strings.Contains(err.Error(), `in expansion of macro "LOG" at a.c:5:`) {
		t.Fatalf("no macro expansion note:\n%v", err)
	}
}

func TestSignalHandlerDetection(t *testing.T) {
	const pre = "#include <signal.h>\n#include <stdio.h>\n"
	for name, body := range map[string]string{
		"signal":                `static void h(int s) { puts("x"); } int main(void) { signal(SIGINT, h); return 0; }`,
		"signal-cast":           `static void h(int s) { puts("x"); } int main(void) { signal(SIGINT, (void (*)(int))h); return 0; }`,
		"sigaction-assign":      `static void h(int s) { puts("x"); } int main(void) { struct sigaction sa; sa.sa_handler = h; sigaction(SIGINT, &sa, 0); return 0; }`,
		"sigaction-arrow":       `static void h(int s) { puts("x"); } int main(void) { struct sigaction sa, *p = &sa; p->sa_handler = h; sigaction(SIGINT, p, 0); return 0; }`,
		"sigaction-init":        `static void h(int s) { puts("x"); } int main(void) { struct sigaction sa = { .sa_handler = h }; sigaction(SIGINT, &sa, 0); return 0; }`,
		"sigaction-positional":  `static void h(int s) { puts("x"); } int main(void) { struct sigaction sa = { h }; sigaction(SIGINT, &sa, 0); return 0; }`,
		"sigaction-file-scope":  `static void h(int s) { puts("x"); } static struct sigaction sa = { .sa_handler = h }; int main(void) { sigaction(SIGINT, &sa, 0); return 0; }`,
		"sigaction-compound":    `static void h(int s) { puts("x"); } int main(void) { sigaction(SIGINT, &(struct sigaction){ .sa_handler = h }, 0); return 0; }`,
		"sa_sigaction":          `static void h(int s, siginfo_t *i, void *c) { puts("x"); } int main(void) { struct sigaction sa = {0}; sa.sa_sigaction = h; sa.sa_flags = SA_SIGINFO; sigaction(SIGINT, &sa, 0); return 0; }`,
		"sa_sigaction-init":     `static void h(int s, siginfo_t *i, void *c) { puts("x"); } int main(void) { struct sigaction sa = { .sa_sigaction = h, .sa_flags = SA_SIGINFO }; sigaction(SIGINT, &sa, 0); return 0; }`,
		"attribute":             `[[nyancc::signal_handler]] static void h(int s) { puts("x"); } int main(void) { return 0; }`,
		"attribute-later":       `static void h(int s); [[nyancc::signal_handler]] static void h(int s) { puts("x"); } int main(void) { return 0; }`,
		"attribute-decl":        `[[nyancc::signal_handler]] void h(int s); void h(int s) { puts("x"); } int main(void) { return 0; }`,
		"gnu-spelling":          `__attribute__((nyancc_signal_handler)) static void h(int s) { puts("x"); } int main(void) { return 0; }`,
		"token-pasted":          "#define PASTE(a, b) a##b\n#define HANDLER [[nyancc::PASTE(signal_, handler)]]\nHANDLER static void h(int s) { puts(\"x\"); } int main(void) { return 0; }",
		"macro-installs":        "#define INSTALL(sig, fn) signal(sig, fn)\nstatic void h(int s) { puts(\"x\"); } int main(void) { INSTALL(SIGINT, h); return 0; }",
		"handler-defined-after": `static void h(int); int main(void) { signal(SIGINT, h); return 0; } static void h(int s) { puts("x"); }`,
	} {
		t.Run(name, func(t *testing.T) {
			wantSignalError(t, signalUnits(t, "arm64", pre+body), "puts", "h")
		})
	}
}

func TestSignalNotReachableIsNotChecked(t *testing.T) {
	// printf is called by functions no handler reaches (also not through the
	// one that is installed for another signal's sake).
	if err := signalUnits(t, "arm64", `
#include <signal.h>
#include <stdio.h>
long write(int, const void *, unsigned long);
static void report(void) { printf("report\n"); }
static void h(int s) { write(1, "h", 1); }
int main(void) { signal(SIGINT, h); report(); printf("done\n"); return 0; }
`); err != nil {
		t.Fatal(err)
	}
	// No handler at all: nothing to check.
	if err := signalUnits(t, "arm64", `
#include <stdio.h>
void h(int s) { printf("x"); }
int main(void) { return 0; }
`); err != nil {
		t.Fatal(err)
	}
	// SIG_IGN and SIG_DFL are not handlers.
	if err := signalUnits(t, "arm64", `
#include <signal.h>
int main(void) { signal(SIGINT, SIG_IGN); signal(SIGINT, SIG_DFL); return 0; }
`); err != nil {
		t.Fatal(err)
	}
}

func TestSignalSafeAndUnsafeAttributes(t *testing.T) {
	// The user's assertion that a function is safe.
	if err := signalUnits(t, "arm64", `
#include <signal.h>
[[nyancc::async_signal_safe]] int syscall_wrapper(long, ...);
[[nyancc::async_signal_safe]] static void careful(void) { syscall_wrapper(1); }
static void h(int s) { syscall_wrapper(1); careful(); }
int main(void) { signal(SIGINT, h); return 0; }
`); err != nil {
		t.Fatal(err)
	}
	// A function the program defines and forbids.
	err := signalUnits(t, "arm64", `
#include <signal.h>
[[nyancc::async_signal_unsafe]] static void slow(void) {}
static void h(int s) { slow(); }
int main(void) { signal(SIGINT, h); return 0; }
`)
	wantSignalError(t, err, "slow", "h")
	if !strings.Contains(err.Error(), "async_signal_unsafe") {
		t.Fatalf("the reason should say why:\n%v", err)
	}
	// Forbid a library function (declared again with the attribute).
	err = signalUnits(t, "arm64", `
#include <signal.h>
[[nyancc::async_signal_unsafe]] long write(int, const void *, unsigned long);
static void h(int s) { write(1, "x", 1); }
int main(void) { signal(SIGINT, h); return 0; }
`)
	wantSignalError(t, err, "write", "h")
	// An unknown function declared safe in another unit's header.
	if err := signalUnits(t, "arm64", `
#include <signal.h>
[[nyancc::async_signal_safe]] extern int mine(int);
static void h(int s) { mine(s); }
int main(void) { signal(SIGINT, h); return 0; }
`, `int mine(int x) { return x; }
`); err != nil {
		t.Fatal(err)
	}
	// Safe and unsafe together is an error at the declaration.
	_, perr := translateIntUnitForTarget(TranslationUnit{Source: "[[nyancc::async_signal_safe, nyancc::async_signal_unsafe]] void f(void);\n", Options: SourceOptions{Name: "a.c", IncludeFS: StandardHeaders()}}, "arm64")
	if perr == nil || !strings.Contains(perr.Error(), "a.c:1:") {
		t.Fatalf("both attributes: %v", perr)
	}
	// Attributes that take arguments or sit on a variable are errors.
	for _, src := range []string{
		"[[nyancc::signal_handler(1)]] void f(void);",
		"[[nyancc::async_signal_safe(x)]] void f(void);",
		"[[nyancc::signal_handler]] int variable;",
		"int f(void) { [[nyancc::async_signal_safe]] int x = 0; return x; }",
		"typedef int T [[nyancc::signal_handler]];",
	} {
		if _, err := translateIntUnitForTarget(TranslationUnit{Source: src + "\n", Options: SourceOptions{Name: "a.c", IncludeFS: StandardHeaders()}}, "arm64"); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
}

func TestSignalRaiseAndJumps(t *testing.T) {
	// raise in a handler needs a try inside it.
	err := signalUnits(t, "arm64", `
#include <signal.h>
#include <stdunwind.h>
unwind_tag(int) E;
static void h(int s) { raise(&E, s); }
int main(void) { signal(SIGINT, h); return 0; }
`)
	wantSignalError(t, err, "raise", "h")
	err = signalUnits(t, "arm64", `
#include <signal.h>
#include <stdunwind.h>
unwind_tag(int) E;
static void thrower(int s) { raise(&E, s); }
static void h(int s) { thrower(s); }
int main(void) { signal(SIGINT, h); try { thrower(1); } catch (&E, int v) { } return 0; }
`)
	wantSignalError(t, err, "raise", "h", "thrower")
	// With a try inside the handler (here or in a function on the way) the
	// compiler leaves the rest to the run-time guard.
	for _, src := range []string{`
#include <signal.h>
#include <stdunwind.h>
unwind_tag(int) E;
static void h(int s) { try { raise(&E, s); } catch (&E, int v) { } }
int main(void) { signal(SIGINT, h); return 0; }`, `
#include <signal.h>
#include <stdunwind.h>
unwind_tag(int) E;
static void thrower(int s) { raise(&E, s); }
static void h(int s) { try { thrower(s); } catch (&E, int v) { } }
int main(void) { signal(SIGINT, h); return 0; }`, `
#include <signal.h>
#include <stdunwind.h>
long write(int, const void *, unsigned long);
static void h(int s) { write(1, "x", 1); (raise)(SIGUSR1); }
int main(void) { signal(SIGINT, h); return 0; }`} {
		if err := signalUnits(t, "arm64", src); err != nil {
			t.Fatalf("%v\n%s", err, src)
		}
	}
	// longjmp out of a handler: only siglongjmp.
	for _, call := range []string{"longjmp(jb, 1)", "_longjmp(jb, 1)"} {
		err = signalUnits(t, "arm64", `
#include <signal.h>
#include <setjmp.h>
static jmp_buf jb;
static void h(int s) { `+call+`; }
int main(void) { signal(SIGINT, h); if (setjmp(jb) == 0) return 0; return 1; }
`)
		wantSignalError(t, err, strings.SplitN(call, "(", 2)[0], "h")
		if !strings.Contains(err.Error(), "siglongjmp") {
			t.Fatalf("the message should name siglongjmp:\n%v", err)
		}
	}
	if err := signalUnits(t, "arm64", `
#include <signal.h>
#include <setjmp.h>
static sigjmp_buf jb;
static void h(int s) { siglongjmp(jb, 1); }
int main(void) { signal(SIGINT, h); if (sigsetjmp(jb, 1) == 0) return 0; return 1; }
`); err != nil {
		t.Fatal(err)
	}
	// setjmp in a handler is not on any list.
	err = signalUnits(t, "arm64", `
#include <signal.h>
#include <setjmp.h>
static void h(int s) { jmp_buf b; if (setjmp(b) == 0) return; }
int main(void) { signal(SIGINT, h); return 0; }
`)
	wantSignalError(t, err, "__nyancc_setjmp", "h")
}

// Every function of the allowed set compiles inside a handler. The
// declarations are the program's own (nyancc ships no <unistd.h>).
func TestSignalAllowedFunctionsCompile(t *testing.T) {
	var names []string
	for name := range asyncSignalSafeNames {
		if strings.HasPrefix(name, "__") || name == "siglongjmp" || name == "signal" {
			continue
		}
		names = append(names, name)
	}
	if len(names) < 150 {
		t.Fatalf("the allowed set has %d functions", len(names))
	}
	var src strings.Builder
	src.WriteString("void (*signal(int, void (*)(int)))(int);\n")
	for _, name := range names {
		// A variadic declaration accepts any call, so the test is about the
		// name only.
		fmt.Fprintf(&src, "int %s(int, ...);\n", name)
	}
	src.WriteString("static void h(int s) {\n")
	for _, name := range names {
		fmt.Fprintf(&src, "    %s(s);\n", name)
	}
	src.WriteString("}\nint main(void) { signal(2, h); return 0; }\n")
	if err := signalUnits(t, "amd64", src.String()); err != nil {
		// Redeclarations of library functions with another type may be
		// refused by the translator; the check itself must not be.
		if strings.Contains(err.Error(), "signal handler") {
			t.Fatal(err)
		}
		t.Skipf("translation: %v", err)
	}
	for _, name := range []string{"abort", "_Exit", "quick_exit", "write", "read", "_exit", "kill", "sigaction", "sigprocmask", "open", "close", "sem_post", "raise", "signal", "memcpy", "strlen"} {
		if !asyncSignalSafeName(name) {
			t.Errorf("%s is not on the allowed list", name)
		}
	}
	for _, name := range []string{"printf", "malloc", "free", "exit", "atexit", "getenv", "strerror", "localtime", "fflush", "qsort", "__nyanccsafe_qsort", "setenv", "longjmp", "pthread_mutex_lock", "unknown"} {
		if asyncSignalSafeName(name) {
			t.Errorf("%s is on the allowed list", name)
		}
	}
}

// C 7.14.1.1p5: lock-free atomics, volatile sig_atomic_t and atomic_flag.
func TestSignalStandardExamplesCompile(t *testing.T) {
	if err := signalUnits(t, "arm64", `
#include <signal.h>
#include <stdatomic.h>
#include <stdlib.h>
static volatile sig_atomic_t flag;
static atomic_int counter;
static atomic_flag lock = ATOMIC_FLAG_INIT;
static _Atomic long wide;
static void h(int s) {
    flag = s;
    atomic_fetch_add(&counter, 1);
    atomic_store(&wide, atomic_load(&wide) + 1);
    if (!atomic_flag_test_and_set(&lock)) atomic_flag_clear(&lock);
    atomic_signal_fence(memory_order_seq_cst);
    if (flag == SIGTERM) _Exit(3);
    if (flag == SIGSEGV) abort();
    if (flag == SIGABRT) quick_exit(2);
    signal(s, SIG_DFL);
}
int main(void) { signal(SIGINT, h); return 0; }
`); err != nil {
		t.Fatal(err)
	}
}
