//go:build linux && (amd64 || arm64 || 386)

package nyancc

// Tests of the unwind chain, raise and try (docs/DESIGN-unwind.md). A guard
// failure ends the process, so every program runs in a child test process
// (TestUnwindChild); the parent checks standard output, the exit status and,
// for a bail, the one-line message on standard error.

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// TestUnwindChild is the child entry point of the tests below.
func TestUnwindChild(t *testing.T) {
	path := os.Getenv("NYANCC_UNWIND_MAIN")
	if path == "" {
		t.Skip("child helper")
	}
	flavor := abi.C
	if os.Getenv("NYANCC_UNWIND_ABI") == "go" {
		flavor = abi.Go
	}
	var units []TranslationUnit
	paths := []string{path}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		// A directory holds one translation unit per file, in name order.
		paths, _ = filepath.Glob(filepath.Join(path, "*.c"))
	}
	for _, p := range paths {
		src, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, TranslationUnit{Source: string(src), Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders(), UContextNoSigmask: os.Getenv("NYANCC_UCONTEXT_NO_SIGMASK") != "", UnwindLongjmp: os.Getenv("NYANCC_UNWIND_LONGJMP") != ""}})
	}
	symbols := NativeSymbols{}
	for env, name := range map[string]string{"NYANCC_UNWIND_NATIVE_GETCONTEXT": "getcontext", "NYANCC_UNWIND_NATIVE_SETJMP": "_setjmp"} {
		if os.Getenv(env) == "" {
			continue
		}
		// The C library's own function, under a name the program may call: it
		// makes the glibc-made contexts and jump buffers that nyancc must refuse.
		lookup, closeLibc, err := openNativeLibc()
		if err != nil {
			t.Skipf("host libc unavailable: %v", err)
		}
		defer closeLibc()
		address, err := lookup(name)
		if err != nil {
			t.Skipf("%s unavailable: %v", name, err)
		}
		if symbols.Functions == nil {
			symbols.Functions = map[string]uintptr{}
		}
		symbols.Functions["native_"+strings.TrimPrefix(name, "_")] = address
	}
	p, err := CompileProgramWithSymbols(units, compile.TargetSpec{}, flavor, symbols)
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

type unwindResult struct {
	stdout, stderr string
	code           int
}

func runUnwindProgram(t *testing.T, source string, flavor abi.Flavor, env ...string) unwindResult {
	t.Helper()
	requireJITHost(t)
	path := filepath.Join(t.TempDir(), "p.c")
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	return runUnwindPath(t, path, flavor, env...)
}

// runUnwindUnits runs a program of several translation units.
func runUnwindUnits(t *testing.T, units []TranslationUnit, env ...string) unwindResult {
	t.Helper()
	requireJITHost(t)
	dir := t.TempDir()
	for i, unit := range units {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("u%d.c", i)), []byte(unit.Source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return runUnwindPath(t, dir, abi.C, env...)
}

func runUnwindPath(t *testing.T, path string, flavor abi.Flavor, env ...string) unwindResult {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestUnwindChild$")
	cmd.Env = append(os.Environ(), "NYANCC_UNWIND_MAIN="+path)
	if flavor == abi.Go {
		cmd.Env = append(cmd.Env, "NYANCC_UNWIND_ABI=go")
	}
	cmd.Env = append(cmd.Env, env...)
	var out, errb bytes.Buffer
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
	case <-time.After(60 * time.Second * slowFactor()):
		cmd.Process.Kill()
		t.Fatalf("timeout (a hang is a failed guard)\n%s", out.String())
	}
	return unwindResult{}
}

var unwindFlavors = []struct {
	name   string
	flavor abi.Flavor
}{{"C", abi.C}, {"Go", abi.Go}}

type unwindCase struct {
	name   string
	source string
	// want is the exact standard output of a program that returns 0.
	want string
	// bail is set for a program that must stop at a failed guard: the message
	// must appear on standard error and the status must not be 0. Output
	// before the failure is checked against want (a prefix) when set.
	bail string
	// forbid is text that must not appear in the standard output.
	forbid string
	// env is added to the child's environment.
	env []string
}

func checkUnwindCase(t *testing.T, tc unwindCase, flavor abi.Flavor) {
	t.Helper()
	r := runUnwindProgram(t, tc.source, flavor, tc.env...)
	if tc.bail != "" {
		if r.code == 0 || r.code == 252 {
			t.Fatalf("expected the guard to stop the program, got status %d\nstdout: %s\nstderr: %s", r.code, r.stdout, r.stderr)
		}
		if !strings.Contains(r.stderr, tc.bail) {
			t.Errorf("stderr lacks %q:\n%s", tc.bail, firstLines(r.stderr, 3))
		}
		if tc.want != "" && r.stdout != tc.want {
			t.Errorf("stdout before the failure = %q, want %q", r.stdout, tc.want)
		}
		if tc.forbid != "" && strings.Contains(r.stdout, tc.forbid) {
			t.Errorf("stdout contains %q: %q", tc.forbid, r.stdout)
		}
		return
	}
	if r.code != 0 {
		t.Fatalf("status %d\nstdout: %s\nstderr: %s", r.code, r.stdout, firstLines(r.stderr, 5))
	}
	if r.stdout != tc.want {
		t.Errorf("stdout = %q, want %q", r.stdout, tc.want)
	}
}

func firstLines(s string, n int) string {
	lines := strings.SplitN(s, "\n", n+1)
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

const unwindPrelude = `
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <stdunwind.h>
unwind_tag(int) E;
unwind_tag(long) L;
struct P { int line; char msg[12]; };
unwind_tag(struct P) PE;
unwind_tag(void) V;
static void note(int *p) { printf("[c%d]", *p); }
static void noteL(long *p) { printf("[l%ld]", *p); }
`

var unwindCases = []unwindCase{
	{name: "cleanup-order-depths", source: unwindPrelude + `
static void down(int d, int raise_at) {
    [[nyancc::cleanup(note)]] int a = d;
    if (d == raise_at) raise(&E, d * 10);
    if (d < 5) down(d + 1, raise_at);
}
int main(void) {
    for (int at = 0; at <= 5; at += 5) {
        try { down(0, at); } catch (&E, int v) { printf(" caught %d\n", v); }
    }
    try { down(0, 3); } catch (&E, int v) { printf(" caught %d\n", v); }
    try { down(0, 9); printf(" none\n"); } catch (&E, int v) { printf(" no\n"); }
    return 0;
}`, want: "[c0] caught 0\n[c5][c4][c3][c2][c1][c0] caught 50\n[c3][c2][c1][c0] caught 30\n[c5][c4][c3][c2][c1][c0] none\n"},

	{name: "defer-runs-during-unwind", source: unwindPrelude + `
static void work(void) {
    [[nyancc::defer]] printf("[defer1]");
    [[nyancc::cleanup(note)]] int x = 7;
    [[nyancc::defer]] { printf("[defer2 x=%d]", x); }
    x = 8;
    raise(&E, 1);
}
int main(void) {
    try { work(); } catch (&E, int v) { printf(" got %d\n", v); }
    return 0;
}`, want: "[defer2 x=8][c8][defer1] got 1\n"},

	{name: "match-by-tag-and-payload", source: unwindPrelude + `
static void go(int k) {
    if (k == 0) raise(&E, 5);
    if (k == 1) raise(&L, 123456789012L);
    if (k == 2) raise(&PE, (struct P){ .line = 9, .msg = "oops" });
    if (k == 3) raise(&V);
}
int main(void) {
    for (int k = 0; k < 4; k++) {
        try { go(k); }
        catch (&L, long v) { printf("L %ld\n", v); }
        catch (&PE, struct P p) { printf("PE %d %s\n", p.line, p.msg); }
        catch (&V, unwind_none) { printf("V\n"); }
        catch (&E, int v) { printf("E %d\n", v); }
    }
    return 0;
}`, want: "E 5\nL 123456789012\nPE 9 oops\nV\n"},

	{name: "catch-all-and-order", source: unwindPrelude + `
static void go(int k) { if (k == 0) raise(&E, 1); else raise(&L, 2); }
int main(void) {
    for (int k = 0; k < 2; k++) {
        try { go(k); }
        catch (...) { printf("all\n"); }
        catch (&E, int v) { printf("never\n"); }
    }
    return 0;
}`, want: "all\nall\n"},

	{name: "nested-try-and-reraise", source: unwindPrelude + `
static void inner(void) { [[nyancc::cleanup(note)]] int a = 1; raise(&E, 7); }
int main(void) {
    try {
        try { inner(); }
        catch (&L, long v) { printf("wrong\n"); }
        printf("not reached\n");
    } catch (&E, int v) { printf("outer %d\n", v); }
    try {
        try { inner(); }
        catch (&E, int v) { printf("first %d\n", v); reraise; }
        printf("not reached\n");
    } catch (...) { printf("then all\n"); }
    try {
        try { inner(); }
        catch (...) { printf("all, "); reraise; }
    } catch (&E, int v) { printf("payload %d\n", v); }
    return 0;
}`, want: "[c1]outer 7\n[c1]first 7\nthen all\n[c1]all, payload 7\n"},

	{name: "raise-in-handler-not-caught-by-own-try", source: unwindPrelude + `
int main(void) {
    try {
        try { raise(&E, 1); }
        catch (&E, int v) { printf("h%d ", v); raise(&L, 2); }
        catch (&L, long w) { printf("own try caught L?!\n"); }
        printf("not reached\n");
    } catch (&L, long w) { printf("outer L %ld\n", w); }
    return 0;
}`, want: "h1 outer L 2\n"},

	{name: "handler-falls-off-continues-after-statement", source: unwindPrelude + `
static int f(int k) {
    int r = 0;
    try { if (k) raise(&E, k); r += 1; } catch (&E, int v) { r += 10 * v; }
    r += 100;
    return r;
}
int main(void) { printf("%d %d\n", f(0), f(2)); return 0; }`, want: "101 120\n"},

	{name: "break-continue-return-through-try", source: unwindPrelude + `
static void thrower(int i) { [[nyancc::cleanup(note)]] int a = i; if (i % 2) raise(&E, i); }
static int run(void) {
    int total = 0;
    for (int i = 0; i < 8; i++) {
        try {
            if (i == 6) break;
            if (i == 0) continue;
            thrower(i);
            total += 1;
        } catch (&E, int v) {
            total += 100;
            if (v == 3) continue;
        }
        total += 1000;
    }
    try { return total; } catch (...) { }
    return -1;
}
int main(void) { printf("\n%d\n", run()); return 0; }`, want: "[c1][c2][c3][c4][c5]\n4302\n"},

	{name: "objects-modified-in-try", source: unwindPrelude + `
int main(void) {
    int count = 0;
    double d = 1.5;
    char buf[8] = "ab";
    try {
        count = 5; d += 1; buf[0] = 'z';
        raise(&E, 1);
    } catch (&E, int v) { printf("%d %.1f %s\n", count, d, buf); }
    return 0;
}`, want: "5 2.5 zb\n"},

	{name: "vla-and-large-frames", source: unwindPrelude + `
static long freed;
static void big(long n) {
    volatile char pad[6000];
    int vla[n + 1];
    long block[900];
    block[0] = n; vla[0] = (int)n; pad[0] = 1;
    [[nyancc::cleanup(noteL)]] long tag = n;
    if (n == 0) raise(&E, (int)(block[0] + pad[0] + vla[0]));
    big(n - 1);
}
int main(void) {
    try { big(4); } catch (&E, int v) { printf("\ncaught %d\n", v); }
    return 0;
}`, want: "[l0][l1][l2][l3][l4]\ncaught 1\n"},

	{name: "recursion-100-deep", source: unwindPrelude + `
static int deep(int n) {
    [[nyancc::cleanup(note)]] int a = n % 10;
    if (n == 0) raise(&E, 3);
    return deep(n - 1) + 1;
}
int main(void) { try { deep(100); } catch (&E, int v) { printf("\n%d\n", v); } return 0; }`, want: strings.Repeat("[c0][c1][c2][c3][c4][c5][c6][c7][c8][c9]", 10) + "[c0]\n3\n"},

	{name: "uncaught-raise-bails-without-cleanups", source: unwindPrelude + `
static void f(void) { [[nyancc::cleanup(note)]] int a = 1; printf("raising\n"); fflush(stdout); raise(&E, 5); }
int main(void) { [[nyancc::cleanup(note)]] int m = 2; f(); return 0; }`,
		want: "raising\n", bail: "unwind: raise of &E: no handler", forbid: "[c"},

	{name: "double-fault-bails", source: unwindPrelude + `
static void bad(int *p) { raise(&L, 1); }
static void f(void) { [[nyancc::cleanup(bad)]] int a = 1; raise(&E, 5); }
int main(void) { try { f(); } catch (&E, int v) { printf("no\n"); } catch (&L, long w) { printf("no\n"); } return 0; }`,
		bail: "double fault: raise of &L while a clean-up of 'f' is running"},

	{name: "raise-in-cleanup-caught-inside-it", source: unwindPrelude + `
static void inner(int *p) {
    try { raise(&L, 9); } catch (&L, long w) { printf("[inner caught %ld]", w); }
}
static void f(void) { [[nyancc::cleanup(inner)]] int a = 1; [[nyancc::cleanup(note)]] int b = 2; raise(&E, 5); }
int main(void) { try { f(); } catch (&E, int v) { printf(" outer %d\n", v); } return 0; }`,
		want: "[c2][inner caught 9] outer 5\n"},

	{name: "cleanup-raising-on-normal-exit", source: unwindPrelude + `
static void bad(int *p) { printf("[bad]"); raise(&E, 4); }
static void f(void) { [[nyancc::cleanup(note)]] int a = 1; [[nyancc::cleanup(bad)]] int b = 2; printf("body"); }
int main(void) { try { f(); } catch (&E, int v) { printf(" caught %d\n", v); } return 0; }`,
		want: "body[bad][c1] caught 4\n"},

	{name: "payload-too-large-is-compile-error", source: unwindPrelude + `
struct Big { char x[300]; };
unwind_tag(struct Big) B;
int main(void) { raise(&B); return 0; }`, bail: "COMPILE ERROR"},

	{name: "payload-mismatch-is-compile-error", source: unwindPrelude + `
int main(void) { try { raise(&PE, 5); } catch (...) { } return 0; }`, bail: "COMPILE ERROR"},

	{name: "catch-outside-try-is-compile-error", source: unwindPrelude + `
int main(void) { reraise; return 0; }`, bail: "catch or reraise outside a try statement"},

	{name: "goto-into-try-is-compile-error", source: unwindPrelude + `
int main(void) { goto in; try { in: printf("x"); } catch (...) { } return 0; }`, bail: "enters scope of object"},
}

func TestUnwindCases(t *testing.T) {
	skipOnILP32Host(t)
	for _, fl := range unwindFlavors {
		t.Run(fl.name, func(t *testing.T) {
			for _, tc := range unwindCases {
				t.Run(tc.name, func(t *testing.T) { checkUnwindCase(t, tc, fl.flavor) })
			}
		})
	}
}
