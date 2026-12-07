//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// The clean-up attribute in the environments of docs/DESIGN-unwind.md:
// freestanding and hosted programs through both entry ABIs, threads, large
// frames, relocatable objects, Go assembly and the setjmp warning.

func TestCleanupLargeFramesAndVLAFreestanding(t *testing.T) {
	requireJITHost(t)
	const source = `
static int nbig, nvla, nscalar;
static unsigned long sum;
static void big(unsigned char (*p)[40000]) { nbig++; sum += (*p)[0] + (*p)[39999]; }
static void vla(int (*p)[]) { nvla++; sum += (unsigned long)(*p)[0] * 100; }
static void scalar(int *p) { nscalar++; sum += (unsigned long)*p * 10000; }
static int run(int mode, int n) {
    [[nyancc::cleanup(scalar)]] int first = 1;
    unsigned char b[40000] __attribute__((cleanup(big)));
    b[0] = 7; b[39999] = 9;
    int v[n] __attribute__((cleanup(vla)));
    v[0] = n;
    [[nyancc::cleanup(scalar)]] int last = 2;
    for (int i = 0; i < 3; i++) {
        unsigned char inner[40000] __attribute__((cleanup(big)));
        inner[0] = (unsigned char)i; inner[39999] = 1;
        if (mode == 1 && i == 1) continue;
        if (mode == 2 && i == 2) break;
        if (mode == 3) return n;
    }
    return n + 1;
}
static int expect(int mode, int n, int ret, int big_calls, unsigned long total) {
    nbig = nvla = nscalar = 0;
    sum = 0;
    if (run(mode, n) != ret) return 0;
    return nbig == big_calls && nvla == 1 && nscalar == 2 && sum == total;
}
int _start(void) {
    /* mode 0: three inner blocks (0+1, 1+1, 2+1) and b (7+9), vla n=4, scalars 2 and 1 */
    if (!expect(0, 4, 5, 4, (0 + 1) + (1 + 1) + (2 + 1) + 16 + 400 + 20000 + 10000)) return 1;
    /* mode 1: continue at i=1 still runs its clean-up */
    if (!expect(1, 5, 6, 4, 6 + 16 + 500 + 30000)) return 2;
    /* mode 2: break at i=2 */
    if (!expect(2, 6, 7, 4, 6 + 16 + 600 + 30000)) return 3;
    /* mode 3: return from the first iteration */
    if (!expect(3, 7, 7, 2, 1 + 16 + 700 + 30000)) return 4;
    return 42;
}
`
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source + "\n"}}, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatal(err)
		}
		got, err := p.RunFreestanding(nil)
		p.Close()
		if err != nil || got != 42 {
			t.Fatalf("%v: RunFreestanding = %d, %v; want 42", convention, got, err)
		}
	}
}

func TestCleanupThreads(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <threads.h>
static thread_local unsigned long trace;
static mtx_t lock;
static unsigned long total;
static void note(int *p) { trace = trace * 10 + (unsigned long)*p; }
static void publish(unsigned long *p) { mtx_lock(&lock); total += *p; mtx_unlock(&lock); }
static int worker(void *argument) {
    int id = *(int *)argument;
    trace = 0;
    [[nyancc::cleanup(publish)]] unsigned long mine = 0;
    for (int i = 0; i < 4; i++) {
        [[nyancc::cleanup(note)]] int step = id + i;
        mine = trace;
        if (i == 2) continue;
    }
    mine = trace;
    [[nyancc::defer]] { mine += 1000 * id; }
    return 0;
}
int check(void) {
    thrd_t th[3];
    int ids[3] = {1, 2, 3};
    if (mtx_init(&lock, mtx_plain) != thrd_success) return 0;
    for (int i = 0; i < 3; i++) if (thrd_create(&th[i], worker, &ids[i]) != thrd_success) return 0;
    for (int i = 0; i < 3; i++) thrd_join(th[i], nullptr);
    mtx_destroy(&lock);
    /* ids 1..3: traces 1234 + (2345 -> 2345)... each worker's own digits */
    return total == (1234 + 1000) + (2345 + 2000) + (3456 + 3000);
}
`
	for _, entry := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(entry.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, entry.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "check", 1)
		})
	}
}

func TestCleanupObject(t *testing.T) {
	const fixture = `
static int trace;
static void note(int *p) { trace = trace * 10 + *p; }
static void bump(int *p) { *p += 1; }
int run(int k) {
    [[nyancc::cleanup(note)]] int a = 1;
    if (k == 1) { [[nyancc::cleanup(note)]] int b = 2; return 100 + trace; }
    for (int i = 0; i < 2; i++) { [[nyancc::defer]] trace += 100; if (i) break; }
    return 5;
}
int observed(void) { return trace; }
void reset(void) { trace = 0; }
int param(int x [[nyancc::cleanup(bump)]]) { trace += 1000; return x; }
`
	const caller = `
extern int run(int), observed(void), param(int);
extern void reset(void);
int main(void) {
  reset();
  if (run(1) != 100 || observed() != 21) return 1;
  reset();
  /* run(0): the loop's defers add 100 twice, then the clean-up of a appends 1. */
  if (run(0) != 5 || observed() != 2001) return 2;
  reset();
  if (param(4) != 4 || observed() != 1000) return 3;
  return 0;
}
`
	dir := t.TempDir()
	callerPath := filepath.Join(dir, "main.c")
	if err := os.WriteFile(callerPath, []byte(caller), 0600); err != nil {
		t.Fatal(err)
	}
	// The C ABI object, and the Go ABI object for callers already on the
	// system stack, both link with a C caller and run the clean-ups.
	c := writeObjectFixture(t, dir, "c.o", fixture, abi.C)
	linkObjectFixtures(t, dir, callerPath, c)
	object, err := EmitGoSystemStackObject(TranslationUnit{Source: fixture + "\n", Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}, compile.TargetSpec{})
	if err != nil {
		t.Fatal(err)
	}
	goPath := filepath.Join(dir, "go.o")
	if err := os.WriteFile(goPath, object, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(goPath); err != nil {
		t.Fatal(err)
	}
	// A direct Go entry cannot hold the calls.
	_, err = EmitObject(TranslationUnit{Source: fixture + "\n", Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}, compile.TargetSpec{}, abi.Go)
	if err == nil || !strings.Contains(err.Error(), "cleanup or defer scope") {
		t.Errorf("Go object entry with clean-ups: %v", err)
	}
}

func TestCleanupGoAssembly(t *testing.T) {
	// A clean-up function that nyancc inlines keeps the entry a leaf.
	if _, _, err := EmitGoAssembly(TranslationUnit{Source: `
static void clear(int *p) { *p = 0; }
int f(int k) { [[nyancc::cleanup(clear)]] int a = k; return k + 1; }
` + "\n"}, compile.TargetSpec{}, "main", "F"); err != nil {
		t.Errorf("leaf clean-up rejected: %v", err)
	}
	// A call that is not inlined cannot be part of a direct Go assembly entry.
	for _, source := range []string{
		"void ext(int *p);\nint f(int k) { [[nyancc::cleanup(ext)]] int a = k; return k + 1; }\n",
		"void ext(void);\nint f(int k) { [[nyancc::defer]] ext(); return k + 1; }\n",
	} {
		_, _, err := EmitGoAssembly(TranslationUnit{Source: source}, compile.TargetSpec{}, "main", "F")
		if err == nil || !strings.Contains(err.Error(), "cleanup or defer scope") {
			t.Errorf("%q: error %v does not explain the call", source, err)
		}
	}
}

// A function with clean-up scopes that calls setjmp or longjmp no longer gets
// a translation warning: the unwind chain stops a longjmp that would skip a
// scope at run time (unwind_guards_test.go).
func TestCleanupWithSetjmpNoWarning(t *testing.T) {
	const source = `
#include <setjmp.h>
static jmp_buf env;
static void note(int *p) { *p = 0; }
int guarded(void) {
    [[nyancc::cleanup(note)]] int a = 1;
    if (setjmp(env) == 0) longjmp(env, 1);
    return 1;
}
int quiet(void) { [[nyancc::cleanup(note)]] int a = 1; return a; }
int plain(void) { if (setjmp(env) == 0) longjmp(env, 1); return 1; }
`
	var mu sync.Mutex
	var warnings []string
	p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders(), Name: "w.c", Warning: func(s string) {
		mu.Lock()
		warnings = append(warnings, s)
		mu.Unlock()
	}}}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
	var got []string
	for _, w := range warnings {
		if strings.Contains(w, "cleanup scopes") {
			got = append(got, w)
		}
	}
	if len(got) != 0 {
		t.Errorf("unexpected warnings = %q", got)
	}
}

// Scope actions are emitted at every exit edge, so code size grows with
// (actions x exits). Calls are not limited, but a deferred statement that
// contains a condition adds predicate nodes at every edge, and nyanjit allows
// 16,384 expanded predicate nodes per function: nodes = exits * (defers + 3)
// + 2 * defers for a defer that holds one comparison (a function that registers
// an unwind record also pays two predicate nodes per exit for the pop, and one more copy
// of each deferred statement for the landing pad).
func TestCleanupCodeSizeAndNodeLimit(t *testing.T) {
	requireJITHost(t)
	build := func(k, r int, kind string) string {
		var b strings.Builder
		b.WriteString("static int T;\nstatic void c(int *p) { T += *p; }\nint f(int x) {\n")
		for i := 0; i < k; i++ {
			switch kind {
			case "cleanup":
				b.WriteString("  [[nyancc::cleanup(c)]] int a" + itoa(i) + " = 1;\n")
			case "defer-call":
				b.WriteString("  [[nyancc::defer]] T += 1;\n")
			case "defer-condition":
				b.WriteString("  [[nyancc::defer]] if (T > " + itoa(i) + ") T++;\n")
			}
		}
		for i := 0; i < r; i++ {
			b.WriteString("  if (x == " + itoa(i) + ") return " + itoa(i) + ";\n")
		}
		b.WriteString("  return -1;\n}\nint check(void) { return f(3) == 3 && f(-5) == -1; }\n")
		return b.String()
	}
	compileAndCheck := func(src string) error {
		p, err := CompileProgram([]TranslationUnit{{Source: src}}, compile.TargetSpec{}, abi.C)
		if err != nil {
			return err
		}
		defer p.Close()
		got, err := p.Call("check")
		if err != nil || int32(got) != 1 {
			t.Errorf("check = %d, %v", int32(got), err)
		}
		return nil
	}
	// 50 clean-up calls at each of 300 exits: 15,000 calls, no limit applies.
	for _, kind := range []string{"cleanup", "defer-call"} {
		if err := compileAndCheck(build(50, 300, kind)); err != nil {
			t.Errorf("%s 50 x 300: %v", kind, err)
		}
	}
	// A condition in each deferred statement: 10 defers, exits*(10+1)+10 nodes,
	// and one more node per exit for the pop of the function's unwind record
	// (a function with two or more defers registers one).
	if err := compileAndCheck(build(10, 1200, "defer-condition")); err != nil {
		t.Errorf("10 defers x 1200 exits (about 15,600 nodes) rejected: %v", err)
	}
	err := compileAndCheck(build(10, 1300, "defer-condition"))
	if err == nil || !strings.Contains(err.Error(), "predicate needs") || !strings.Contains(err.Error(), "limit 16384") {
		t.Errorf("10 defers x 1300 exits (about 16,900 nodes): want the predicate limit, got %v", err)
	}
}
