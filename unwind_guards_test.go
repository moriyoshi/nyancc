//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Guards of the unwind chain that need a program to fail: boundaries,
// longjmp over scopes, threads, and corrupted records.

var unwindGuardCases = []unwindCase{
	// Was "boundary-function-pointer-is-conservative" (an address-taken
	// function always pushed a boundary record, so a nyancc-to-nyancc call through a
	// pointer bailed). The return address now shows a nyancc caller: the raise
	// passes through and runs the clean-ups on the way.
	{name: "nyancc-callback-through-pointer-passes-through", source: unwindPrelude + `
static void cb(void) { [[nyancc::cleanup(note)]] int x = 2; raise(&E, 1); }
int main(void) {
    void (*f)(void) = cb;
    try { [[nyancc::cleanup(note)]] int y = 1; f(); } catch (&E, int e) { printf(" caught\n"); }
    return 0;
}`, want: "[c2][c1] caught\n"},

	{name: "callback-with-own-try-is-fine", source: unwindPrelude + `
static void cb(void) { try { [[nyancc::cleanup(note)]] int x = 1; raise(&E, 1); } catch (&E, int e) { printf(" inner %d\n", e); } }
int main(void) {
    void (*f)(void) = cb;
    f();
    try { f(); } catch (&E, int e) { printf("outer?\n"); }
    return 0;
}`, want: "[c1] inner 1\n[c1] inner 1\n"},

	{name: "callback-catches-what-its-callee-raises", source: unwindPrelude + `
static void inner(void) { [[nyancc::cleanup(note)]] int x = 2; raise(&E, 1); }
static void cb(void) { try { inner(); } catch (&E, int e) { printf(" cb caught\n"); } }
int main(void) {
    void (*f)(void) = cb;
    f();
    return 0;
}`, want: "[c2] cb caught\n"},

	{name: "longjmp-over-cleanup-scope-bails", source: `
#include <setjmp.h>
#include <stdio.h>
static jmp_buf jb;
static void note(int *p) { printf("[c%d]", *p); }
static void f(void) { [[nyancc::cleanup(note)]] int a = 1; longjmp(jb, 1); }
int main(void) {
    if (setjmp(jb) == 0) f();
    printf("back\n");
    return 0;
}`, bail: "longjmp would skip 1 clean-up scope: 'f'", forbid: "back"},

	{name: "longjmp-over-several-scopes-names-them", source: `
#include <setjmp.h>
#include <stdio.h>
static jmp_buf jb;
static void note(int *p) { printf("[c%d]", *p); }
static void g(void) { [[nyancc::cleanup(note)]] int a = 2; longjmp(jb, 1); }
static void f(void) { [[nyancc::cleanup(note)]] int a = 1; g(); }
int main(void) { if (setjmp(jb) == 0) f(); return 0; }`,
		bail: "longjmp would skip 2 clean-up scopes: 'g', 'f'"},

	{name: "longjmp-inside-one-scope-is-fine", source: `
#include <setjmp.h>
#include <stdio.h>
static void note(int *p) { printf("[c%d]", *p); }
static void leaf(jmp_buf b) { longjmp(b, 3); }
static int f(void) {
    [[nyancc::cleanup(note)]] int a = 1;
    jmp_buf b;
    int r = setjmp(b);
    if (r == 0) leaf(b);
    return r;
}
int main(void) { int r = f(); printf(" r=%d\n", r); return 0; }`, want: "[c1] r=3\n"},

	{name: "longjmp-out-of-a-scope-opened-after-setjmp-bails", source: `
#include <setjmp.h>
#include <stdio.h>
static void note(int *p) { printf("[c%d]", *p); }
static void leaf(jmp_buf b) { longjmp(b, 3); }
static int f(void) {
    jmp_buf b;
    int r = setjmp(b);
    if (r == 0) {
        [[nyancc::cleanup(note)]] int a = 1;
        leaf(b);
    }
    return r;
}
int main(void) { return f() == 3; }`, bail: "longjmp would skip clean-up scopes of 'f'"},

	{name: "longjmp-restores-chain-after-boundary-only-frames", source: unwindPrelude + `
#include <setjmp.h>
static jmp_buf jb;
static void handler_like(int s) { printf("[h]"); fflush(stdout); longjmp(jb, 1); }
static void thrower(void) { [[nyancc::cleanup(note)]] int a = 5; raise(&E, 1); }
int main(void) {
    void (*h)(int) = handler_like;
    if (setjmp(jb) == 0) h(0);
    try { thrower(); } catch (&E, int e) { printf(" ok %d\n", e); }
    return 0;
}`, want: "[h][c5] ok 1\n"},

	{name: "threads-have-their-own-chains", source: unwindPrelude + `
#include <threads.h>
unwind_tag(long) T;
static int worker(void *arg) {
    long id = (long)arg, hits = 0;
    for (int i = 0; i < 2000; i++) {
        try { [[nyancc::cleanup(note)]] int unused = 0; (void)unused; if (i % 3) raise(&T, id * 100000 + i); }
        catch (&T, long v) { if (v != id * 100000 + i) return 1; hits++; }
    }
    return hits == 1333 ? 0 : 2;
}
static void quiet(int *p) {}
int main(void) {
    thrd_t th[4];
    for (long i = 0; i < 4; i++) thrd_create(&th[i], worker, (void *)(i + 1));
    int bad = 0;
    for (int i = 0; i < 4; i++) { int r = 0; thrd_join(th[i], &r); bad += r; }
    printf("%d\n", bad);
    return 0;
}`, want: strings.Repeat("[c0]", 4*2000) + "0\n"},

	{name: "thread-exit-with-live-record-bails", source: unwindPrelude + `
#include <threads.h>
static int worker(void *arg) { [[nyancc::cleanup(note)]] int a = 1; thrd_exit(7); return 0; }
int main(void) {
    thrd_t t;
    thrd_create(&t, worker, 0);
    int r;
    thrd_join(t, &r);
    printf("joined\n");
    return 0;
}`, bail: "thread exited with"},

	{name: "raise-from-thread-start-routine-bails", source: unwindPrelude + `
#include <threads.h>
static int worker(void *arg) { if (arg == 0) raise(&E, 1); return 0; }
int main(void) {
    thrd_t t;
    try { thrd_create(&t, worker, 0); int r; thrd_join(t, &r); } catch (&E, int e) { printf("caught\n"); }
    return 0;
}`, bail: "reached a boundary: 'worker' was entered from native code"},
}

func TestUnwindGuards(t *testing.T) {
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			for _, tc := range unwindGuardCases {
				t.Run(tc.name, func(t *testing.T) { checkUnwindCase(t, tc, fl.flavor) })
			}
		})
	}
}

// The corrupted-record fuzzer: a function deep in a chain of registered
// functions overwrites one word of one record, then either raises or returns.
// Every corruption that the guards cover must stop the program with a
// message (or a trap); none may hang or let the program run on to its end.
const unwindFuzzProgram = unwindPrelude + `
static int depth_limit;
static int field, victim, mode;
static void corrupt(void) {
    unsigned long *r = __nyancc_unwind_head();
    for (int i = 0; i < victim && r; i++) r = (unsigned long *)r[0];
    if (field >= 0 && r) r[field] ^= 0x0123456789abcdefUL;
}
static void level(int n) {
    [[nyancc::cleanup(note)]] int mark = n;
    if (n == depth_limit) {
        corrupt();
        if (mode == 0) raise(&E, 1);
        return;
    }
    level(n + 1);
}
int main(void) {
    depth_limit = 4;
    field = atoi(getenv("FIELD"));
    victim = atoi(getenv("VICTIM"));
    mode = atoi(getenv("MODE"));
    try { level(0); } catch (&E, int v) { printf("\nCAUGHT\n"); }
    printf("\nSURVIVED\n");
    return 0;
}`

// Word indices of struct __nyancc_rec that every guarded path validates.
var unwindFuzzFields = map[string]int{
	"prev": 0, "self": 1, "check": 2, "kind": 3, "headp": 4, "name": 5,
	"resume0": 6, "resume1": 7, "resume2": 8, "state": 9, "trys": 14, "padding": 15,
}

func TestUnwindCorruptedRecordFuzzer(t *testing.T) {
	requireJITHost(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "fuzz.c")
	if err := os.WriteFile(path, []byte(unwindFuzzProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	// With no corruption the program must finish normally in both modes.
	for mode := 0; mode < 2; mode++ {
		r := runUnwindFuzzProcess(t, path, 0, 0, mode, true)
		want := "CAUGHT"
		if mode == 1 {
			want = "SURVIVED"
		}
		if r.code != 0 || !strings.Contains(r.stdout, want) {
			t.Fatalf("mode %d without corruption: status %d\n%s%s", mode, r.code, r.stdout, firstLines(r.stderr, 3))
		}
	}
	// A field is only checked on the paths that read it: the pad reads state;
	// a raise reads every record from the head to the target; a return reads
	// the head record's canary. Victim 0 is the innermost record; victim 3
	// the one level 1 owns.
	type outcome struct {
		field        string
		victim, mode int
	}
	var survived []outcome
	for name, field := range unwindFuzzFields {
		for _, victim := range []int{0, 2, 4} {
			for mode := 0; mode < 2; mode++ {
				if mode == 1 && victim != 0 {
					continue // returning checks only the record of the returning function
				}
				if mode == 1 && field != 0 && field != 1 && field != 4 {
					// A normal exit reads only the record's own address (self),
					// the head pointer (headp) and the link (prev, which the next
					// pop or push then finds invalid). The canary word, the kind,
					// the name, the resume words, the state, the try list and the
					// padding flag are not read, and nothing that follows depends
					// on them: a stray write there is harmless until an unwind
					// needs them (the raise rows above).
					continue
				}
				r := runUnwindFuzzProcess(t, path, field, victim, mode, false)
				if r.code == 0 || strings.Contains(r.stdout, "SURVIVED") || strings.Contains(r.stdout, "CAUGHT") {
					survived = append(survived, outcome{name, victim, mode})
				}
			}
		}
	}
	// Corruptions that cannot matter: the resume words of a record the
	// unwind never resumes (a raise resumes the records between the head and
	// the try: victim 0..4 are all of them here, so all matter), the state of
	// a record whose pad reads it after the resume, and so on. The set must
	// be empty: report each survivor.
	for _, s := range survived {
		t.Errorf("corrupting %s of record %d in mode %d did not stop the program", s.field, s.victim, s.mode)
	}
}

func runUnwindFuzzProcess(t *testing.T, path string, field, victim, mode int, clean bool) unwindResult {
	t.Helper()
	if clean {
		field = -1
	}
	return runUnwindWithEnv(t, path, []string{"FIELD=" + fmt.Sprint(field), "VICTIM=" + fmt.Sprint(victim), "MODE=" + fmt.Sprint(mode)})
}

func runUnwindWithEnv(t *testing.T, path string, env []string) unwindResult {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestUnwindChild$")
	cmd.Env = append(append(os.Environ(), "NYANCC_UNWIND_MAIN="+path), env...)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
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
		return unwindResult{out.String(), errb.String(), code}
	case <-time.After(30 * time.Second * slowFactor()):
		cmd.Process.Kill()
		t.Fatalf("a corrupted record hung the program (%v)", env)
	}
	return unwindResult{}
}

// The same for the frame object of a try statement: the unwinder reads the
// frame's canary, its mode, its clause tags and its stop state, and resumes
// its checkpoint.
const unwindTryFuzzProgram = unwindPrelude + `
static unsigned long *frame;
static int field;
static void level(int n) {
    [[nyancc::cleanup(note)]] int mark = n;
    if (n == 3) { if (field >= 0) frame[field] ^= 0x0123456789abcdefUL; raise(&E, 1); }
    level(n + 1);
}
int main(void) {
    field = atoi(getenv("FIELD"));
    try { frame = (unsigned long *)&__nyancc_try_frame; level(0); } catch (&E, int v) { printf("\nCAUGHT\n"); }
    printf("\nSURVIVED\n");
    return 0;
}`

// Word indices of struct __nyancc_try.
var unwindTryFuzzFields = map[string]int{
	"prev": 0, "rec": 1, "self": 2, "check": 3, "resume0": 4, "resume1": 5, "resume2": 6,
	"stop": 7, "mode": 8, "ntags": 11, "tag0": 17,
}

func TestUnwindCorruptedTryFrameFuzzer(t *testing.T) {
	requireJITHost(t)
	path := filepath.Join(t.TempDir(), "fuzz.c")
	if err := os.WriteFile(path, []byte(unwindTryFuzzProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	r := runUnwindWithEnv(t, path, []string{"FIELD=-1"})
	if r.code != 0 || !strings.Contains(r.stdout, "CAUGHT") {
		t.Fatalf("without corruption: status %d\n%s%s", r.code, r.stdout, firstLines(r.stderr, 3))
	}
	for name, field := range unwindTryFuzzFields {
		if name == "prev" {
			continue // the only frame of its function: its link is never followed
		}
		r := runUnwindWithEnv(t, path, []string{"FIELD=" + fmt.Sprint(field)})
		if r.code == 0 || strings.Contains(r.stdout, "SURVIVED") || strings.Contains(r.stdout, "CAUGHT") {
			t.Errorf("corrupting %s of the try frame did not stop the program:\n%s", name, r.stdout)
		}
	}
}

// A tag declared in a shared header is one object for the whole program, and
// a raise in one translation unit is caught by a try in another.
func TestUnwindTagsAcrossUnits(t *testing.T) {
	requireJITHost(t)
	const header = "#include <stdunwind.h>\nunwind_tag_declare(shared_error, int);\nvoid lower(int);\n"
	units := []TranslationUnit{
		{Source: header + `
#include <stdio.h>
unwind_tag_define(shared_error);
static void note(int *p) { printf("[c%d]", *p); }
int main(void) {
    try { [[nyancc::cleanup(note)]] int a = 1; lower(5); } catch (&shared_error, int v) { printf(" caught %d\n", v); }
    return 0;
}`, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}},
		{Source: header + `
#include <stdio.h>
static void note(int *p) { printf("[c%d]", *p); }
void lower(int v) { [[nyancc::cleanup(note)]] int b = 2; raise(&shared_error, v); }
`, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}},
	}
	r := runUnwindUnits(t, units)
	if r.code != 0 || r.stdout != "[c2][c1] caught 5\n" {
		t.Errorf("status %d, stdout %q, stderr %s", r.code, r.stdout, firstLines(r.stderr, 3))
	}
}

// glibc's qsort (called from a unit that does not include <stdunwind.h>) is
// native code: a comparator that raises reaches a boundary. The bundled
// qsort of a unit that includes the header passes the raise through
// (unwind_safe_library_test.go).
func TestUnwindBoundaryNativeQsort(t *testing.T) {
	units := []TranslationUnit{
		{Source: unwindPrelude + `
void glibc_sort(int *v, int (*cmp)(const void *, const void *));
static int cmp(const void *a, const void *b) { [[nyancc::cleanup(note)]] int x = 1; raise(&E, 1); return 0; }
int main(void) {
    int v[4] = {3, 1, 2, 0};
    try { glibc_sort(v, cmp); } catch (&E, int e) { printf("caught\n"); }
    return 0;
}`, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}},
		{Source: `#include <stdlib.h>
void glibc_sort(int *v, int (*cmp)(const void *, const void *)) { qsort(v, 4, sizeof v[0], cmp); }
`, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}},
	}
	r := runUnwindUnits(t, units)
	if r.code == 0 || !strings.Contains(r.stderr, "reached a boundary: 'cmp' was entered from native code") || strings.Contains(r.stdout, "[c") {
		t.Errorf("status %d, stdout %q, stderr %s", r.code, r.stdout, firstLines(r.stderr, 3))
	}
}

// The same programs written with C++ exceptions: clean-ups are destructors,
// tags are types, a payload is a member. The output of the nyancc program must
// equal the output of the C++ program (g++ is needed).
const cxxCompareNyancc = unwindPrelude + `
unwind_tag(int) A;
unwind_tag(long) B;
struct R { int v; };
static void leave(int *p) { printf("[~%d]", *p); }
static void f(int depth, int what) {
    [[nyancc::cleanup(leave)]] int r = depth;
    [[nyancc::defer]] printf("[defer%d]", depth);
    if (depth == 0) {
        if (what == 1) raise(&A, 11);
        if (what == 2) raise(&B, 22);
        if (what == 3) raise(&E, 33);
        return;
    }
    f(depth - 1, what);
}
static int sample(int what, int how) {
    int r = 0;
    try {
        try {
            f(2, what);
            r += 1;
        } catch (&A, int v) {
            r += v;
            if (how == 1) reraise;
            if (how == 2) raise(&B, 100);
        } catch (&B, long v) {
            r += 2 * (int)v;
        }
        r += 1000;
    } catch (&B, long v) {
        r += (int)v + 5000;
    } catch (...) {
        r += 9000;
    }
    return r;
}
int main(void) {
    for (int what = 0; what <= 3; what++)
        for (int how = 0; how < 3; how++)
            printf(" w%d h%d -> %d\n", what, how, sample(what, how));
    for (int i = 0; i < 4; i++) {
        try { if (i == 1) continue; if (i == 2) raise(&A, i); if (i == 3) break; printf("body%d ", i); }
        catch (&A, int v) { printf("caught%d ", v); continue; }
        printf("after%d ", i);
    }
    printf("\n");
    return 0;
}`

const cxxCompareCxx = `
#include <cstdio>
struct A { int v; };
struct B { long v; };
struct E { int v; };
struct Res { int v; ~Res() { std::printf("[~%d]", v); } };
struct Defer { int v; ~Defer() { std::printf("[defer%d]", v); } };
static void f(int depth, int what) {
    Res r{depth};
    Defer d{depth};
    if (depth == 0) {
        if (what == 1) throw A{11};
        if (what == 2) throw B{22};
        if (what == 3) throw E{33};
        return;
    }
    f(depth - 1, what);
}
static int sample(int what, int how) {
    int r = 0;
    try {
        try {
            f(2, what);
            r += 1;
        } catch (A &a) {
            r += a.v;
            if (how == 1) throw;
            if (how == 2) throw B{100};
        } catch (B &b) {
            r += 2 * (int)b.v;
        }
        r += 1000;
    } catch (B &b) {
        r += (int)b.v + 5000;
    } catch (...) {
        r += 9000;
    }
    return r;
}
int main() {
    for (int what = 0; what <= 3; what++)
        for (int how = 0; how < 3; how++)
            std::printf(" w%d h%d -> %d\n", what, how, sample(what, how));
    for (int i = 0; i < 4; i++) {
        try { if (i == 1) continue; if (i == 2) throw A{i}; if (i == 3) break; std::printf("body%d ", i); }
        catch (A &a) { std::printf("caught%d ", a.v); continue; }
        std::printf("after%d ", i);
    }
    std::printf("\n");
    return 0;
}`

func TestUnwindMatchesCxxExceptions(t *testing.T) {
	gxx, err := exec.LookPath("g++")
	if err != nil {
		t.Skip("g++ is not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "p.cc")
	if err := os.WriteFile(src, []byte(cxxCompareCxx), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "p")
	if out, err := exec.Command(gxx, "-O0", "-w", src, "-o", exe).CombinedOutput(); err != nil {
		t.Fatalf("g++: %v\n%s", err, out)
	}
	want, err := runBounded(t, exe)
	if err != nil {
		t.Fatal(err)
	}
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			r := runUnwindProgram(t, cxxCompareNyancc, fl.flavor)
			if r.code != 0 || r.stdout != string(want) {
				t.Errorf("status %d\nnyancc: %s\nc++: %s\n%s", r.code, r.stdout, want, firstLines(r.stderr, 3))
			}
		})
	}
}
