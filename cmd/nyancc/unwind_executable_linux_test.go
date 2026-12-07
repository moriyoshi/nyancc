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

// The unwind chain in executables: -o hosted, -ffreestanding -nostdlib, and
// two -emit-object objects linked together (their embedded libraries share
// one chain head). Guard failures die from SIGABRT with one line on stderr.

const unwindExecutableProgram = `#include <stdio.h>
#include <stdlib.h>
#include <setjmp.h>
#include <threads.h>
#include <stdunwind.h>
unwind_tag(int) E;
unwind_tag(long) L;
static jmp_buf jb;
static void note(int *p) { printf("[c%d]", *p); }
static void work(int d) {
    [[nyancc::cleanup(note)]] int a = d;
    [[nyancc::defer]] printf("[d%d]", d);
    if (d == 0) raise(&E, 42);
    work(d - 1);
}
static void bad(int *p) { raise(&L, 1); }
static int cmp(const void *a, const void *b) { raise(&E, 1); return 0; }
void glibc_sort(void *, unsigned long, unsigned long, int (*)(const void *, const void *));
static void jumper(void) { [[nyancc::cleanup(note)]] int a = 9; longjmp(jb, 1); }
static int thread_main(void *arg) { [[nyancc::cleanup(note)]] int a = 3; thrd_exit(0); return 0; }
int main(int argc, char **argv) {
    int mode = argc > 1 ? atoi(argv[1]) : 0;
    int values[3] = {3, 1, 2};
    switch (mode) {
    case 0:
        try { work(2); } catch (&E, int v) { printf(" caught %d\n", v); }
        try { try { work(0); } catch (&E, int v) { reraise; } } catch (...) { printf(" all\n"); }
        return 0;
    case 1: work(1); return 0;
    case 2: try { [[nyancc::cleanup(bad)]] int x = 1; work(0); } catch (&E, int v) { printf("no\n"); } catch (&L, long w) { printf("no\n"); } return 0;
    case 3: try { glibc_sort(values, 3, sizeof values[0], cmp); } catch (&E, int v) { printf("no\n"); } return 0;
    case 6: try { qsort(values, 3, sizeof values[0], cmp); } catch (&E, int v) { printf("bundled qsort: caught %d\n", v); } return 0;
    case 4: if (setjmp(jb) == 0) jumper(); return 0;
    case 5: { thrd_t t; thrd_create(&t, thread_main, 0); thrd_join(t, 0); } return 0;
    }
    return 1;
}
`

// A unit without <stdunwind.h>: its qsort is glibc's.
const unwindExecutableNative = `#include <stdlib.h>
void glibc_sort(void *base, unsigned long n, unsigned long size, int (*cmp)(const void *, const void *)) { qsort(base, n, size, cmp); }
`

const unwindExecutableOutput = "[d0][c0][d1][c1][d2][c2] caught 42\n[d0][c0] all\n"

func TestExecutableUnwind(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "unwind.c", unwindExecutableProgram)
	native := writeExecutableTestSource(t, dir, "native.c", unwindExecutableNative)
	check := func(t *testing.T, path string) {
		t.Helper()
		got, err := exec.Command(path).CombinedOutput()
		if err != nil || string(got) != unwindExecutableOutput {
			t.Fatalf("run: %v, output %q, want %q", err, got, unwindExecutableOutput)
		}
		if got, err := exec.Command(path, "6").CombinedOutput(); err != nil || string(got) != "bundled qsort: caught 1\n" {
			t.Errorf("mode 6: %v, output %q", err, got)
		}
		for mode, want := range map[string]string{
			"1": "raise of &E: no handler",
			"2": "double fault: raise of &L while a clean-up of 'main' is running",
			"3": "reached a boundary: 'cmp'",
			"4": "longjmp would skip 1 clean-up scope: 'jumper'",
			"5": "thread exited with",
		} {
			stderr, sig := runBailing(t, path, mode)
			if sig.String() != "aborted" || !strings.Contains(stderr, want) {
				t.Errorf("mode %s: signal %v, stderr %q, want %q", mode, sig, stderr, want)
			}
		}
	}
	t.Run("-o", func(t *testing.T) {
		output := filepath.Join(dir, "program")
		var stdout, stderr bytes.Buffer
		if status := run([]string{"-o", output, "-cc", driver, source, native}, &stdout, &stderr); status != 0 {
			t.Fatalf("compile returned %d, stderr %q", status, &stderr)
		}
		check(t, output)
	})
	t.Run("-emit-object", func(t *testing.T) {
		var object, stderr bytes.Buffer
		if status := run([]string{"-emit-object", source, native}, &object, &stderr); status != 0 {
			t.Fatalf("emit returned %d, stderr %q", status, &stderr)
		}
		objectPath := filepath.Join(dir, "unwind.o")
		if err := os.WriteFile(objectPath, object.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		output := filepath.Join(dir, "linked")
		if out, err := exec.Command(driver, objectPath, "-o", output, "-pthread").CombinedOutput(); err != nil {
			t.Fatalf("link: %v\n%s", err, out)
		}
		check(t, output)
	})
}

func runFreestandingBail(t *testing.T, path string) (stderr string, aborted bool) {
	t.Helper()
	var errBuf bytes.Buffer
	cmd := exec.Command(path)
	cmd.Stderr = &errBuf
	err := cmd.Run()
	return errBuf.String(), err != nil && strings.Contains(err.Error(), "abort")
}

func TestExecutableUnwindFreestanding(t *testing.T) {
	driver := freestandingTestCompiler(t)
	const body = `#include <stdunwind.h>
unwind_tag(int) E;
static unsigned long trace;
static void note(int *p) { trace = trace * 10 + (unsigned long)*p; }
static void work(int d) {
    [[nyancc::cleanup(note)]] int a = d + 1;
    if (d == 0) raise(&E, 7);
    work(d - 1);
}
static int run(void) {
    int caught = 0;
    try { work(2); } catch (&E, int v) { caught = v; }
    return caught == 7 && trace == 123 ? 42 : 1;
}
`
	dir := t.TempDir()
	good := writeExecutableTestSource(t, dir, "good.c", body+"int _start(void) { return run(); }\n")
	image := filepath.Join(dir, "good")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, good}, &stdout, &stderr); status != 0 {
		t.Fatalf("compile returned %d, stderr %q", status, &stderr)
	}
	if status := runFreestandingImage(t, image); status != 42 {
		t.Errorf("image returned %d, want 42", status)
	}
	bad := writeExecutableTestSource(t, dir, "bad.c", body+"int _start(void) { work(1); return 0; }\n")
	badImage := filepath.Join(dir, "bad")
	stdout.Reset()
	stderr.Reset()
	if status := run([]string{"-ffreestanding", "-nostdlib", "-o", badImage, "-cc", driver, bad}, &stdout, &stderr); status != 0 {
		t.Fatalf("compile returned %d, stderr %q", status, &stderr)
	}
	message, aborted := runFreestandingBail(t, badImage)
	if !aborted || !strings.Contains(message, "raise of &E: no handler") {
		t.Errorf("freestanding bail: aborted %v, stderr %q", aborted, message)
	}
}

// The bundled qsort and bsearch in a freestanding executable: no malloc, so a
// large array is sorted in place (heap sort) and the scratch buffer of a
// small one is on the stack; a comparator that raises passes through.
func TestExecutableUnwindSafeFreestanding(t *testing.T) {
	driver := freestandingTestCompiler(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "safe.c", `#include <stdlib.h>
#include <stdunwind.h>
unwind_tag(int) E;
static unsigned long trace;
static long limit, calls;
static int cmp(const void *a, const void *b) { if (++calls == limit) raise(&E, 7); int x=*(const int*)a, y=*(const int*)b; return (x>y)-(x<y); }
static int run(void) {
    int big[700], small[20];
    for (int i = 0; i < 700; i++) big[i] = (i * 389) % 700;
    for (int i = 0; i < 20; i++) small[i] = (i * 7) % 20;
    qsort(big, 700, sizeof big[0], cmp);
    for (int i = 0; i < 700; i++) if (big[i] != i) return 1;
    int caught = 0;
    for (int i = 0; i < 700; i++) big[i] = (i * 389) % 700;
    limit = calls + 1000;
    try { qsort(big, 700, sizeof big[0], cmp); } catch (&E, int v) { caught = v; }
    int sum = 0; for (int i = 0; i < 700; i++) sum += big[i];
    limit = 0;
    qsort(small, 20, sizeof small[0], cmp);
    for (int i = 0; i < 20; i++) if (small[i] != i) return 2;
    int k = 13; int *p = bsearch(&k, small, 20, sizeof small[0], cmp);
    return caught == 7 && sum == 700*699/2 && p == small + 13 ? 42 : 3;
}
int _start(void) { return run(); }
`)
	image := filepath.Join(dir, "safe")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, source}, &stdout, &stderr); status != 0 {
		t.Fatalf("compile returned %d, stderr %q", status, &stderr)
	}
	if status := runFreestandingImage(t, image); status != 42 {
		t.Errorf("image returned %d, want 42", status)
	}
}

// Two objects embed the library separately; the linker keeps one copy (one
// chain head per thread), so a raise in one object is caught by a try in the
// other. The tag is declared in a shared header.
func TestExecutableUnwindTwoObjects(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	writeExecutableTestSource(t, dir, "shared.h", "#include <stdunwind.h>\nunwind_tag_declare(shared_error, int);\nvoid lower(int);\n")
	first := writeExecutableTestSource(t, dir, "first.c", `#include "shared.h"
#include <stdio.h>
unwind_tag_define(shared_error);
static void note(int *p) { printf("[c%d]", *p); }
int main(void) {
    try { [[nyancc::cleanup(note)]] int a = 1; lower(5); } catch (&shared_error, int v) { printf(" caught %d\n", v); }
    return 0;
}
`)
	second := writeExecutableTestSource(t, dir, "second.c", `#include "shared.h"
#include <stdio.h>
static void note(int *p) { printf("[c%d]", *p); }
void lower(int v) { [[nyancc::cleanup(note)]] int b = 2; raise(&shared_error, v); }
`)
	var objects []string
	for _, src := range []string{first, second} {
		var object, stderr bytes.Buffer
		if status := run([]string{"-emit-object", src}, &object, &stderr); status != 0 {
			t.Fatalf("emit %s: %d %q", src, status, &stderr)
		}
		path := strings.TrimSuffix(src, ".c") + ".o"
		if err := os.WriteFile(path, object.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		objects = append(objects, path)
	}
	output := filepath.Join(dir, "linked")
	if out, err := exec.Command(driver, append(objects, "-o", output, "-pthread")...).CombinedOutput(); err != nil {
		t.Fatalf("link: %v\n%s", err, out)
	}
	got, err := exec.Command(output).CombinedOutput()
	if err != nil || string(got) != "[c2][c1] caught 5\n" {
		t.Fatalf("run: %v %q", err, got)
	}
}
