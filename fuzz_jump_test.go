package nyancc

// Round 5 fuzzer for <setjmp.h>, <signal.h> and process termination. Each
// program is a complete hosted program that prints as it goes; stdout and the
// exit status of nyancc (run in a child test process, because RunMain ends the
// process) must equal those of the same program built by gcc. The generators
// avoid undefined behaviour: only volatile objects, or objects not modified
// since setjmp, are read after a longjmp; setjmp appears only in the contexts
// of 7.13.2.1; a jmp_buf is used only while its function is active.

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

type fjGen struct {
	r       *rand.Rand
	uid     int
	decls   strings.Builder
	main    strings.Builder
	qhand   int
	nhand   int
	blocked map[string]bool
}

func (g *fjGen) pick(n int) int { return g.r.Intn(n) }

func (g *fjGen) id() int { g.uid++; return g.uid }

// setjmpCtx spells a controlling setjmp context and the value that selects the
// first return, e.g. "if (setjmp(b) == 0) {".
func (g *fjGen) setjmpCall(buf string) (open, elsePart string) {
	switch g.pick(4) {
	case 0:
		return fmt.Sprintf("if (setjmp(%s) == 0) {", buf), "} else {"
	case 1:
		return fmt.Sprintf("if (!setjmp(%s)) {", buf), "} else {"
	case 2:
		return fmt.Sprintf("if (0 == setjmp(%s)) {", buf), "} else {"
	}
	return fmt.Sprintf("if (setjmp(%s) != 0) {", buf), "} else {"
}

// sectionThrow: longjmp from a chain of calls, with locals of both kinds.
func (g *fjGen) sectionThrow() {
	id := g.id()
	depth := g.pick(6)
	if g.pick(5) == 0 {
		depth = 100 + g.pick(300)
	}
	val := g.pick(4) // 0 is converted to 1
	fmt.Fprintf(&g.decls, "static jmp_buf jb%d; static volatile int cnt%d;\n", id, id)
	fmt.Fprintf(&g.decls, `static void thrower%d(int depth, int val) {
  volatile int local = depth * 3;
  volatile char pad[48 * (depth %% 5 + 1)]; pad[0] = (char)depth;
  int vla[depth %% 3 + 1];
  vla[0] = depth + pad[0] - (char)depth;
  if (depth > 0) { thrower%d(depth - 1, val); P("unreachable %%d\n", local + vla[0]); }
  cnt%d += local + 1;
  longjmp(jb%d, val);
}
`, id, id, id, id)
	open, els := g.setjmpCall(fmt.Sprintf("jb%d", id))
	sw := g.pick(3) == 0
	fmt.Fprintf(&g.main, "  { volatile int x = %d; int stable = %d; int k = 0;\n", g.pick(50), g.pick(50))
	if sw {
		fmt.Fprintf(&g.main, "    switch (setjmp(jb%d)) {\n    case 0: x += 5; thrower%d(%d, %d); P(\"no\\n\"); break;\n    case 1: P(\"one x=%%d stable=%%d cnt=%%d\\n\", x, stable, cnt%d); break;\n    default: P(\"val %%d x=%%d cnt=%%d\\n\", %d, x, cnt%d); }\n", id, id, depth, val, id, val, id)
	} else {
		fmt.Fprintf(&g.main, "    %s x += 5; thrower%d(%d, %d); P(\"no\\n\");\n    %s P(\"back x=%%d stable=%%d cnt=%%d\\n\", x, stable, cnt%d); k++; }\n", open, id, depth, val, els, id)
		g.main.WriteString("    (void)k;\n")
	}
	g.main.WriteString("  }\n")
}

// sectionRetry: the retry loop, longjmp back to a setjmp in the same function.
func (g *fjGen) sectionRetry() {
	id := g.id()
	n := 1 + g.pick(5)
	fmt.Fprintf(&g.main, "  { jmp_buf b; volatile int n = 0; volatile long acc = %d;\n", g.pick(10))
	fmt.Fprintf(&g.main, "    switch (setjmp(b)) { case 0: break; default: acc = acc * 3 + n; break; }\n")
	fmt.Fprintf(&g.main, "    n++; if (n < %d) { P(\"retry%d %%d %%ld\\n\", n, acc); longjmp(b, n + %d); }\n", n+1, id, g.pick(3))
	fmt.Fprintf(&g.main, "    P(\"done%d n=%%d acc=%%ld\\n\", n, acc); }\n", id)
}

// sectionNested: an inner jump past an inner setjmp to an outer buffer, and a
// jump through a helper that owns the buffer.
func (g *fjGen) sectionNested() {
	id := g.id()
	fmt.Fprintf(&g.decls, `static int helper%d(int n) {
  jmp_buf b; volatile int hit = 0;
  if (setjmp(b) == 0) { hit = 1; if (n > 2) longjmp(b, n); return hit; }
  return hit * 100 + n;
}
`, id)
	fmt.Fprintf(&g.decls, "static jmp_buf outer%d, inner%d;\nstatic void deep%d(int n, int which) { if (n == 0) longjmp(which ? outer%d : inner%d, %d); deep%d(n - 1, which); }\n", id, id, id, id, id, 1+g.pick(3), id)
	fmt.Fprintf(&g.main, "  { volatile int stage = 0;\n    if (setjmp(outer%d) == 0) {\n      stage = 1;\n      if (setjmp(inner%d) == 0) { stage = 2; P(\"in%d %%d %%d\\n\", helper%d(1), helper%d(%d)); deep%d(%d, %d); P(\"no\\n\"); }\n      else { P(\"inner%d\\n\"); }\n    } else { P(\"outer%d stage=%%d\\n\", stage); }\n  }\n",
		id, id, id, id, id, 2+g.pick(4), id, g.pick(5), g.pick(2), id, id)
}

// sectionCallback: longjmp out of qsort's comparator or bsearch's.
func (g *fjGen) sectionCallback() {
	id := g.id()
	n := 3 + g.pick(8)
	limit := 1 + g.pick(8)
	fmt.Fprintf(&g.decls, "static jmp_buf cb%d; static volatile int calls%d;\n", id, id)
	fmt.Fprintf(&g.decls, "static int cmp%d(const void *a, const void *b) { int x = *(const int *)a, y = *(const int *)b; if (++calls%d >= %d) longjmp(cb%d, calls%d); return (x > y) - (x < y); }\n", id, id, limit, id, id)
	fmt.Fprintf(&g.main, "  { int arr[%d]; for (int i = 0; i < %d; i++) arr[i] = (i * 37 + %d) %% 11;\n", n, n, g.pick(10))
	if g.pick(2) == 0 {
		fmt.Fprintf(&g.main, "    if (setjmp(cb%d) == 0) { qsort(arr, %d, sizeof arr[0], cmp%d); P(\"sorted%d calls=%%d first=%%d\\n\", calls%d, arr[0]); }\n    else { P(\"abort%d calls=%%d\\n\", calls%d); }\n  }\n", id, n, id, id, id, id, id)
	} else {
		fmt.Fprintf(&g.main, "    int key = %d; qsort(arr, %d, sizeof arr[0], cmpbase);\n", g.pick(11), n)
		fmt.Fprintf(&g.main, "    calls%d = 0; if (setjmp(cb%d) == 0) { void *p = bsearch(&key, arr, %d, sizeof arr[0], cmp%d); P(\"found%d %%d calls=%%d\\n\", p != 0, calls%d); }\n    else { P(\"abort%d calls=%%d\\n\", calls%d); }\n  }\n", id, id, n, id, id, id, id, id)
	}
}

// sectionSignal: handlers, signal() return values, nesting and longjmp out of
// a handler.
func (g *fjGen) sectionSignal() {
	id := g.id()
	// A signal left blocked by a longjmp out of its handler (glibc's BSD
	// signal blocks it during the handler; gcc -std=c2x selects System V
	// semantics) is not used again.
	var avail []string
	for _, x := range []string{"SIGINT", "SIGTERM", "SIGFPE", "SIGILL", "SIGSEGV"} {
		if !g.blocked[x] {
			avail = append(avail, x)
		}
	}
	if len(avail) < 3 {
		return
	}
	k := g.pick(len(avail))
	s1 := avail[k]
	s2 := avail[(k+1+g.pick(len(avail)-1))%len(avail)]
	fmt.Fprintf(&g.decls, "static volatile sig_atomic_t sf%d; static volatile int order%d; static sigjmp_buf sj%d;\n", id, id, id)
	fmt.Fprintf(&g.decls, "static void h%da(int s) { signal(s, h%da); sf%d += 1; order%d = order%d * 10 + 1; }\n", id, id, id, id, id)
	fmt.Fprintf(&g.decls, "static void h%db(int s) { signal(s, h%db); sf%d += 10; order%d = order%d * 10 + 2; }\n", id, id, id, id, id)
	fmt.Fprintf(&g.decls, "static void h%dn(int s) { signal(s, h%dn); sf%d += 100; order%d = order%d * 10 + 3; if (sf%d < 300) raise(%s); }\n", id, id, id, id, id, id, s2)
	fmt.Fprintf(&g.decls, "static void h%dj(int s) { siglongjmp(sj%d, s); }\n", id, id)
	switch g.pick(5) {
	case 0:
		fmt.Fprintf(&g.main, "  { void (*old)(int) = signal(%s, h%da); P(\"old%d %%d\\n\", old != SIG_ERR);\n    raise(%s); P(\"sf%d %%d\\n\", (int)sf%d);\n    old = signal(%s, h%db); P(\"prev %%d\\n\", old == h%da);\n    raise(%s); P(\"sf%d %%d order %%d\\n\", (int)sf%d, order%d);\n    signal(%s, SIG_DFL); }\n",
			s1, id, id, s1, id, id, s1, id, id, s1, id, id, id, s1)
	case 1:
		fmt.Fprintf(&g.main, "  { signal(%s, SIG_IGN); raise(%s); P(\"ignored%d %%d\\n\", (int)sf%d);\n    void (*old)(int) = signal(%s, h%da); P(\"was ign %%d\\n\", old == SIG_IGN);\n    raise(%s); raise(%s); P(\"sf%d %%d\\n\", (int)sf%d); signal(%s, SIG_DFL); }\n", s1, s1, id, id, s1, id, s1, s1, id, id, s1)
	case 2:
		fmt.Fprintf(&g.main, "  { signal(%s, h%dn); signal(%s, h%db); raise(%s);\n    P(\"nested%d sf=%%d order=%%d\\n\", (int)sf%d, order%d); signal(%s, SIG_DFL); signal(%s, SIG_DFL); }\n", s1, id, s2, id, s1, id, id, id, s1, s2)
	case 3:
		g.blocked[s1] = true
		fmt.Fprintf(&g.main, "  { signal(%s, h%dj); volatile int armed = 1; int r = 0;\n    if (sigsetjmp(sj%d, 1) == 0) { raise(%s); P(\"no\\n\"); } else { r = 1; }\n    P(\"jumped%d r=%%d armed=%%d\\n\", r, armed); signal(%s, SIG_DFL); }\n", s1, id, id, s1, id, s1)
	default:
		fmt.Fprintf(&g.main, "  { signal(%s, h%da); sf%d = 0; for (int i = 0; i < %d; i++) raise(%s); P(\"loop%d sf=%%d\\n\", (int)sf%d); signal(%s, SIG_DFL); }\n", s1, id, id, 1+g.pick(5), s1, id, id, s1)
	}
}

// sectionHandlers registers atexit and at_quick_exit handlers; the exit path
// is chosen at the end.
func (g *fjGen) sectionHandlers() {
	n := 1 + g.pick(6)
	if g.pick(5) == 0 {
		n = 20 + g.pick(25)
	}
	for i := 0; i < n; i++ {
		id := g.id()
		if g.pick(2) == 0 {
			fmt.Fprintf(&g.decls, "static void ae%d(void) { P(\"atexit %d\\n\"); }\n", id, id)
			fmt.Fprintf(&g.main, "  if (atexit(ae%d)) P(\"atexit failed\\n\");\n", id)
			g.nhand++
		} else {
			fmt.Fprintf(&g.decls, "static void qe%d(void) { P(\"quick %d\\n\"); }\n", id, id)
			fmt.Fprintf(&g.main, "  if (at_quick_exit(qe%d)) P(\"at_quick_exit failed\\n\");\n", id)
			g.qhand++
		}
	}
	if g.pick(3) == 0 {
		// a handler that registers another during exit processing
		id := g.id()
		fmt.Fprintf(&g.decls, "static void inner%d(void) { P(\"late %d\\n\"); }\nstatic void reg%d(void) { P(\"reg %d\\n\"); atexit(inner%d); }\n", id, id, id, id, id)
		fmt.Fprintf(&g.main, "  atexit(reg%d);\n", id)
	}
}

func (g *fjGen) program() string {
	var sections []func()
	all := []func(){g.sectionThrow, g.sectionRetry, g.sectionNested, g.sectionCallback, g.sectionSignal}
	n := 3 + g.pick(5)
	for i := 0; i < n; i++ {
		sections = append(sections, all[g.pick(len(all))])
	}
	for _, s := range sections {
		s()
	}
	g.sectionHandlers()
	var end string
	switch g.pick(5) {
	case 0:
		end = fmt.Sprintf("  P(\"end\\n\"); return %d;\n", g.pick(100))
	case 1:
		end = fmt.Sprintf("  P(\"end\\n\"); exit(%d);\n", g.pick(100))
	case 2:
		end = fmt.Sprintf("  P(\"end\\n\"); quick_exit(%d);\n", g.pick(100))
	case 3:
		end = fmt.Sprintf("  P(\"end\\n\"); _Exit(%d);\n", g.pick(100))
	default:
		end = fmt.Sprintf("  P(\"end\\n\"); { void f(int d); f(%d); }\n  return 0;\n", g.pick(5))
	}
	endFn := ""
	if strings.Contains(end, "f(") {
		endFn = fmt.Sprintf("void f(int d) { if (d == 0) exit(%d); f(d - 1); }\n", g.pick(100))
	}
	// sigjmp_buf and sigsetjmp are POSIX: gcc -std=c2x declares them only with
	// a feature test macro (without it every program was skipped as a gcc fault).
	return `#define _POSIX_C_SOURCE 200809L
#include <setjmp.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#define P(...) (printf(__VA_ARGS__), fflush(stdout))
static int cmpbase(const void *a, const void *b) { return *(const int *)a - *(const int *)b; }
` + g.decls.String() + endFn + "int main(void) {\n" + g.main.String() + end + "}\n"
}

// runChild runs source under nyancc in a child test process.
func fjRunNyancc(t *testing.T, path string) (string, int) {
	cmd, _, cancelCmd := boundedCommand(60*time.Second*slowFactor(), os.Args[0], "-test.run=^TestFuzzJumpChild$")
	defer cancelCmd()
	cmd.Env = append(os.Environ(), "NYANCC_R5_MAIN="+path)
	var out bytes.Buffer
	cmd.Stdout = &out
	var errb bytes.Buffer
	cmd.Stderr = &errb
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		code := 0
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				code = ee.ExitCode()
			} else {
				code = -1
			}
		}
		return out.String() + errb.String(), code
	case <-time.After(30 * time.Second * slowFactor()):
		cmd.Process.Kill()
		return "TIMEOUT\n" + out.String(), -2
	}
}

func fjRunGcc(t *testing.T, dir, path string) (string, int, bool) {
	exe := filepath.Join(dir, "g.out")
	if o, err := exec.Command(gccPath, "-std=c2x", "-O0", "-w", "-o", exe, path).CombinedOutput(); err != nil {
		t.Logf("gcc: %.300s", o)
		return "", 0, false
	}
	cmd, _, cancel := boundedCommand(runBoundedLimit(), exe)
	defer cancel()
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			return "", 0, false
		}
	}
	return out.String(), code, true
}

// TestFuzzJumpChild is the child entry point of TestFuzzJump.
func TestFuzzJumpChild(t *testing.T) {
	path := os.Getenv("NYANCC_R5_MAIN")
	if path == "" {
		t.Skip("child helper")
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	p, err := CompileProgram([]TranslationUnit{{Source: string(src), Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		fmt.Fprintf(os.Stderr, "COMPILE ERROR: %v\n", err)
		os.Exit(250)
	}
	if err := p.RunMain(nil); err != nil {
		fmt.Fprintf(os.Stderr, "RUNMAIN ERROR: %v\n", err)
		os.Exit(251)
	}
	os.Exit(252)
}

func TestFuzzJump(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	if gccErr != nil {
		t.Skip("no gcc")
	}
	n := fuzzCount(8)
	base := fuzzSeedBase()
	var st fzxStats
	for seed := int64(0); seed < int64(n); seed++ {
		seed := seed + base
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			st.programs++
			g := &fjGen{r: rand.New(rand.NewSource(seed + 90000)), blocked: map[string]bool{}}
			src := g.program()
			dir := t.TempDir()
			path := filepath.Join(dir, "p.c")
			os.WriteFile(path, []byte(src), 0o644)
			want, wcode, ok := fjRunGcc(t, dir, path)
			if !ok {
				st.gccFaults++
				t.Logf("gcc fault (skipped)")
				return
			}
			got, gcode := fjRunNyancc(t, path)
			if got != want || gcode != wcode {
				st.failures++
				t.Errorf("nyancc exit %d, gcc exit %d\n--- nyancc ---\n%s--- gcc ---\n%s\n%s", gcode, wcode, got, want, fz5Keep(t, src))
			}
		})
	}
	st.report(t, "jump")
}
