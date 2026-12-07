//go:build linux

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// -funwind-longjmp in executables (docs/DESIGN-unwind.md, "longjmp"): -o
// hosted, -emit-object linked by the system linker, -o freestanding, and
// objects made with and without the flag linked together.

const longjmpExecutableProgram = `#include <stdio.h>
#include <stdlib.h>
#include <setjmp.h>
#include <signal.h>
#include <stdunwind.h>
unwind_tag(int) E;
static jmp_buf jb, other;
static sigjmp_buf sb;
static void note(int *p) { printf("[c%d]", *p); }
static void bad(int *p) { longjmp(other, 1); }
static void work(int d) {
    [[nyancc::cleanup(note)]] int a = d;
    [[nyancc::defer]] printf("[d%d]", d);
    if (d == 0) longjmp(jb, 9);
    work(d - 1);
}
static void cleaner(void) { [[nyancc::cleanup(bad)]] int a = 1; longjmp(jb, 1); }
long write(int, const void *, unsigned long);
static void hnote(int *p) { write(1, "[hc]", 4); }
static void handler(int s) { [[nyancc::cleanup(hnote)]] int a = 1; siglongjmp(sb, 4); }
int main(int argc, char **argv) {
    int mode = argc > 1 ? atoi(argv[1]) : 0;
    switch (mode) {
    case 0: {
        int r = setjmp(jb);
        if (r == 0) work(2);
        printf(" r=%d\n", r);
        try { [[nyancc::cleanup(note)]] int c = 7; raise(&E, 5); } catch (&E, int v) { printf(" caught %d\n", v); }
        return 0;
    }
    case 1: if (setjmp(other) == 0) { if (setjmp(jb) == 0) cleaner(); } return 0;
    case 2: {
        signal(SIGUSR1, handler);
        int r = sigsetjmp(sb, 1);
        if (r == 0) (raise)(SIGUSR1);
        printf(" r=%d\n", r);
        return 0;
    }
    }
    return 1;
}
`

const longjmpExecutableOutput = "[d0][c0][d1][c1][d2][c2] r=9\n[c7] caught 5\n"

func TestExecutableUnwindLongjmp(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "lj.c", longjmpExecutableProgram)
	check := func(t *testing.T, path string) {
		t.Helper()
		got, err := exec.Command(path).CombinedOutput()
		want := longjmpExecutableOutput
		if err != nil || string(got) != want {
			t.Fatalf("run: %v, output %q, want %q", err, got, want)
		}
		stderr, sig := runBailing(t, path, "1")
		if sig.String() != "aborted" || !strings.Contains(stderr, "double fault: longjmp out of a clean-up of 'cleaner' that is running during an unwind") {
			t.Errorf("mode 1: signal %v, stderr %q", sig, stderr)
		}
		got, err = exec.Command(path, "2").CombinedOutput()
		if err != nil || string(got) != "[hc] r=4\n" {
			t.Errorf("mode 2: %v, output %q", err, got)
		}
	}
	t.Run("-o", func(t *testing.T) {
		output := filepath.Join(dir, "program")
		var stdout, stderr bytes.Buffer
		if status := run([]string{"-funwind-longjmp", "-o", output, "-cc", driver, source}, &stdout, &stderr); status != 0 {
			t.Fatalf("compile returned %d, stderr %q", status, &stderr)
		}
		check(t, output)
	})
	t.Run("-emit-object", func(t *testing.T) {
		var object, stderr bytes.Buffer
		if status := run([]string{"-funwind-longjmp", "-emit-object", source}, &object, &stderr); status != 0 {
			t.Fatalf("emit returned %d, stderr %q", status, &stderr)
		}
		objectPath := filepath.Join(dir, "lj.o")
		if err := os.WriteFile(objectPath, object.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		output := filepath.Join(dir, "linked")
		if out, err := exec.Command(driver, objectPath, "-o", output, "-pthread").CombinedOutput(); err != nil {
			t.Fatalf("link: %v\n%s", err, out)
		}
		check(t, output)
	})
	t.Run("without-the-flag", func(t *testing.T) {
		output := filepath.Join(dir, "plain")
		var stdout, stderr bytes.Buffer
		if status := run([]string{"-o", output, "-cc", driver, source}, &stdout, &stderr); status != 0 {
			t.Fatalf("compile returned %d, stderr %q", status, &stderr)
		}
		stderr.Reset()
		message, sig := runBailing(t, output)
		if sig.String() != "aborted" || !strings.Contains(message, "longjmp would skip 3 clean-up scopes: 'work', 'work', 'work'") {
			t.Errorf("signal %v, stderr %q", sig, message)
		}
	})
}

// Objects made with and without the flag: the linker keeps one copy of the
// setjmp library (the first object that has one), so the link unit behaves
// as that copy's object was built. Either way a longjmp over scopes runs them
// or stops the program; it never skips them silently.
func TestExecutableUnwindLongjmpMixedObjects(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	first := writeExecutableTestSource(t, dir, "first.c", `#include <stdio.h>
#include <setjmp.h>
jmp_buf jb;
void lower(void);
int main(void) { int r = setjmp(jb); if (r == 0) lower(); printf(" r=%d\n", r); return 0; }
`)
	second := writeExecutableTestSource(t, dir, "second.c", `#include <stdio.h>
#include <setjmp.h>
extern jmp_buf jb;
static void note(int *p) { printf("[c%d]", *p); }
void lower(void) { [[nyancc::cleanup(note)]] int a = 2; longjmp(jb, 3); }
`)
	build := func(src string, flag bool) string {
		args := []string{"-emit-object", src}
		if flag {
			args = []string{"-funwind-longjmp", "-emit-object", src}
		}
		var object, stderr bytes.Buffer
		if status := run(args, &object, &stderr); status != 0 {
			t.Fatalf("emit %s: %d %q", src, status, &stderr)
		}
		path := strings.TrimSuffix(src, ".c") + map[bool]string{true: "_f", false: "_p"}[flag] + ".o"
		if err := os.WriteFile(path, object.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	link := func(t *testing.T, objects ...string) string {
		output := filepath.Join(dir, "mixed")
		if out, err := exec.Command(driver, append(objects, "-o", output, "-pthread")...).CombinedOutput(); err != nil {
			t.Fatalf("link: %v\n%s", err, out)
		}
		return output
	}
	t.Run("both-with-the-flag", func(t *testing.T) {
		output := link(t, build(first, true), build(second, true))
		if got, err := exec.Command(output).CombinedOutput(); err != nil || string(got) != "[c2] r=3\n" {
			t.Fatalf("run: %v %q", err, got)
		}
	})
	t.Run("the-first-object-decides-flagged-first", func(t *testing.T) {
		output := link(t, build(first, true), build(second, false))
		if got, err := exec.Command(output).CombinedOutput(); err != nil || string(got) != "[c2] r=3\n" {
			t.Fatalf("run: %v %q", err, got)
		}
	})
	t.Run("the-first-object-decides-plain-first", func(t *testing.T) {
		output := link(t, build(first, false), build(second, true))
		message, sig := runBailing(t, output)
		if sig.String() != "aborted" || !strings.Contains(message, "longjmp would skip 1 clean-up scope: 'lower'") {
			t.Errorf("signal %v, stderr %q", sig, message)
		}
	})
}

func TestExecutableUnwindLongjmpFreestanding(t *testing.T) {
	driver := freestandingTestCompiler(t)
	dir := t.TempDir()
	const body = `#include <setjmp.h>
#include <stdunwind.h>
static jmp_buf jb;
static unsigned long trace;
static void note(int *p) { trace = trace * 10 + (unsigned long)*p; }
static void work(int d) {
    [[nyancc::cleanup(note)]] int a = d + 1;
    if (d == 0) longjmp(jb, 7);
    work(d - 1);
}
static int run(void) {
    int r = setjmp(jb);
    if (r == 0) work(2);
    return r == 7 && trace == 123 ? 42 : 1;
}
int _start(void) { return run(); }
`
	source := writeExecutableTestSource(t, dir, "free.c", body)
	image := filepath.Join(dir, "free")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-funwind-longjmp", "-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, source}, &stdout, &stderr); status != 0 {
		t.Fatalf("compile returned %d, stderr %q", status, &stderr)
	}
	if status := runFreestandingImage(t, image); status != 42 {
		t.Errorf("image returned %d, want 42", status)
	}
	plain := filepath.Join(dir, "plain")
	stdout.Reset()
	stderr.Reset()
	if status := run([]string{"-ffreestanding", "-nostdlib", "-o", plain, "-cc", driver, source}, &stdout, &stderr); status != 0 {
		t.Fatalf("compile returned %d, stderr %q", status, &stderr)
	}
	message, aborted := runFreestandingBail(t, plain)
	if !aborted || !strings.Contains(message, "longjmp would skip 3 clean-up scopes") {
		t.Errorf("freestanding without the flag: aborted %v, stderr %q", aborted, message)
	}
}
