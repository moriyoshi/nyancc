//go:build linux

package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The built-in context functions in executables (docs/DESIGN-unwind.md 3.3):
// hosted with -o, linked from -emit-object, and freestanding with -nostdlib.
// The hosted program is also built by gcc -O0 against glibc's own
// getcontext family, and its output is the expected output.

const contextBuiltinProgram = `#include <ucontext.h>
#include <stdio.h>
#include <stdlib.h>
#include <threads.h>
#include <signal.h>
typedef sigset_t mask_t;
#define MASK_WORD(m) ((m).__val[0])
#define MASK_INIT {{1UL << 9}}
static unsigned long mask_bit_set(void) {
    mask_t current;
    sigprocmask(0, 0, &current);
    return (MASK_WORD(current) >> 9) & 1;
}
static void set_mask(int how) {
    mask_t bit = MASK_INIT;
    sigprocmask(how, &bit, 0);
}
static ucontext_t m, c, gen_ctx, a, b, d;
static char stk[65536], sa[16384], sb[16384], sd[16384];
static long produced;
static void make(ucontext_t *ctx, char *stack, size_t size, void (*fn)(void), ucontext_t *link) {
    getcontext(ctx);
    ctx->uc_stack.ss_sp = stack;
    ctx->uc_stack.ss_size = size;
    ctx->uc_link = link;
    makecontext(ctx, fn, 0);
}
static void gen(void) { for (long i = 1;; i++) { produced = i; swapcontext(&gen_ctx, &m); } }
static void six(int p, int q, int r, int s, int t, int u) { printf("six %d %d %d %d %d %d\n", p, q, r, s, t, u); }
static void fa(void) { printf("a "); }
static void fb(void) { printf("b "); }
static void fd(void) { printf("d "); }
static void tail(int v) { printf("tail %d\n", v); }
static void exit_hook(void) { printf("atexit ran\n"); }
static volatile int phase;
static void blocker(void) { set_mask(1); swapcontext(&c, &m); }
struct job { ucontext_t m, c; char stack[32768]; long id, sum; };
static _Thread_local struct job *current;
static void co(void) {
    struct job *j = current;
    for (long i = 1; i <= 500; i++) { j->sum += i * j->id; swapcontext(&j->c, &j->m); }
}
static int worker(void *arg) {
    struct job j = { .id = (long)arg };
    current = &j;
    getcontext(&j.c);
    j.c.uc_stack.ss_sp = j.stack;
    j.c.uc_stack.ss_size = sizeof j.stack;
    j.c.uc_link = &j.m;
    makecontext(&j.c, co, 0);
    for (int i = 0; i < 500; i++) swapcontext(&j.m, &j.c);
    return (int)(j.sum % 1000);
}
int main(int argc, char **argv) {
    if (argc > 1) {
        atexit(exit_hook);
        getcontext(&c);
        c.uc_stack.ss_sp = stk;
        c.uc_stack.ss_size = sizeof stk;
        c.uc_link = 0;
        makecontext(&c, (void (*)(void))tail, 1, 7);
        setcontext(&c);
        return 3;
    }
    make(&gen_ctx, stk, sizeof stk, gen, &m);
    long sum = 0;
    for (int i = 0; i < 100000; i++) { swapcontext(&m, &gen_ctx); sum += produced; }
    printf("sum %ld\n", sum);
    getcontext(&c);
    c.uc_stack.ss_sp = stk;
    c.uc_stack.ss_size = sizeof stk;
    c.uc_link = &m;
    makecontext(&c, (void (*)(void))six, 6, -1, 2, 3, -4, 5, 2147483647);
    swapcontext(&m, &c);
    make(&a, sa, sizeof sa, fa, &b);
    make(&b, sb, sizeof sb, fb, &d);
    make(&d, sd, sizeof sd, fd, &m);
    swapcontext(&m, &a);
    printf("chain\n");
    set_mask(0);
    make(&c, stk, sizeof stk, blocker, &m);
    swapcontext(&m, &c);
    printf("mask after swap %lu\n", mask_bit_set());
    set_mask(0);
    getcontext(&m);
    if (phase == 0) { phase = 1; set_mask(1); setcontext(&m); }
    printf("mask after set %lu\n", mask_bit_set());
    thrd_t t[3];
    int total = 0, status;
    for (long i = 0; i < 3; i++) thrd_create(&t[i], worker, (void *)(i + 1));
    for (int i = 0; i < 3; i++) { thrd_join(t[i], &status); total += status; }
    printf("threads %d\n", total);
    return 0;
}
`

const contextBuiltinOutput = `sum 5000050000
six -1 2 3 -4 5 2147483647
a b d chain
mask after swap 1
mask after set 1
threads 1500
`

// contextExitOutput is what the program prints when a context with no uc_link
// ends: glibc calls exit(0), so the atexit handler runs.
const contextExitOutput = "tail 7\natexit ran\n"

func TestExecutableContextBuiltin(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "builtin.c", contextBuiltinProgram)
	reference := filepath.Join(dir, "reference")
	if out, err := exec.Command(driver, "-O0", "-w", source, "-o", reference, "-pthread").CombinedOutput(); err != nil {
		t.Fatalf("gcc build: %v\n%s", err, out)
	}
	want, err := exec.Command(reference).Output()
	if err != nil || string(want) != contextBuiltinOutput {
		t.Fatalf("gcc -O0 output %q (%v), expected %q", want, err, contextBuiltinOutput)
	}
	if out, err := exec.Command(reference, "x").Output(); err != nil || string(out) != contextExitOutput {
		t.Fatalf("gcc -O0 exit behaviour %q (%v), expected %q", out, err, contextExitOutput)
	}
	check := func(t *testing.T, path string) {
		t.Helper()
		got, err := exec.Command(path).CombinedOutput()
		if err != nil || string(got) != string(want) {
			t.Fatalf("run: %v, output %q, want %q", err, got, want)
		}
		got, err = exec.Command(path, "x").CombinedOutput()
		if err != nil || string(got) != contextExitOutput {
			t.Fatalf("no uc_link: %v, output %q, want %q (exit(0) with the atexit handler)", err, got, contextExitOutput)
		}
	}
	t.Run("-o", func(t *testing.T) {
		output := filepath.Join(dir, "program")
		var stdout, stderr bytes.Buffer
		if status := run([]string{"-o", output, "-cc", driver, source}, &stdout, &stderr); status != 0 {
			t.Fatalf("compile returned %d, stderr %q", status, &stderr)
		}
		check(t, output)
	})
	t.Run("-emit-object", func(t *testing.T) {
		var object, stderr bytes.Buffer
		if status := run([]string{"-emit-object", source}, &object, &stderr); status != 0 {
			t.Fatalf("emit returned %d, stderr %q", status, &stderr)
		}
		objectPath := filepath.Join(dir, "builtin.o")
		if err := os.WriteFile(objectPath, object.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		// The object imports no libc context function.
		out, err := exec.Command("nm", "-u", objectPath).Output()
		if err == nil {
			for _, name := range []string{"getcontext", "setcontext", "makecontext", "swapcontext"} {
				if strings.Contains(string(out), name) {
					t.Errorf("object imports %s:\n%s", name, out)
				}
			}
		}
		output := filepath.Join(dir, "linked")
		if out, err := exec.Command(driver, objectPath, "-o", output, "-pthread").CombinedOutput(); err != nil {
			t.Fatalf("link: %v\n%s", err, out)
		}
		check(t, output)
	})
}

// -fucontext-no-sigmask: the mask is neither saved nor restored. The program
// unblocks a signal, saves a context, blocks it and resumes: the mask comes
// back unblocked (0) unless the flag leaves it as it is (1).
func TestExecutableContextNoSigmask(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "mask.c", `#include <ucontext.h>
#include <stdio.h>
#include <signal.h>
typedef sigset_t mask_t;
#define MASK_WORD(m) ((m).__val[0])
static unsigned long bit_set(void) { mask_t cur; sigprocmask(0, 0, &cur); return (MASK_WORD(cur) >> 9) & 1; }
static void change(int how) { mask_t b = {{1UL << 9}}; sigprocmask(how, &b, 0); }
static ucontext_t here;
static volatile int phase;
int main(void) {
    change(1);
    getcontext(&here);
    if (phase == 0) { phase = 1; change(0); setcontext(&here); }
    printf("%lu\n", bit_set());
    return 0;
}
`)
	for _, tc := range []struct {
		flags []string
		want  string
	}{{nil, "0\n"}, {[]string{"-fucontext-no-sigmask"}, "1\n"}} {
		output := filepath.Join(dir, "program"+strings.Join(tc.flags, ""))
		var stdout, stderr bytes.Buffer
		args := append(append([]string{"-o", output, "-cc", driver}, tc.flags...), source)
		if status := run(args, &stdout, &stderr); status != 0 {
			t.Fatalf("compile %v returned %d, stderr %q", tc.flags, status, &stderr)
		}
		got, err := exec.Command(output).CombinedOutput()
		if err != nil || string(got) != tc.want {
			t.Fatalf("flags %v: %v, output %q, want %q", tc.flags, err, got, tc.want)
		}
	}
}

const contextBailProgram = `#include <ucontext.h>
#include <setjmp.h>
#include <stdio.h>
#include <stdlib.h>
#include <stdunwind.h>
unwind_tag(int) E;
static ucontext_t m, c;
static char stk[65536];
static jmp_buf jb;
int native_getcontext(void *);
static void quiet(void) {}
static void raiser(void) { raise(&E, 1); }
static void jumper(void) { longjmp(jb, 1); }
static void prepare(void (*fn)(void), size_t size) {
    getcontext(&c);
    c.uc_stack.ss_sp = stk;
    c.uc_stack.ss_size = size;
    c.uc_link = &m;
    makecontext(&c, fn, 0);
}
int main(int argc, char **argv) {
    int mode = argc > 1 ? atoi(argv[1]) : 0;
    switch (mode) {
    case 1: native_getcontext(&c); setcontext(&c); break;
    case 2: prepare(raiser, sizeof stk); swapcontext(&m, &c); break;
    case 3: prepare(jumper, sizeof stk); if (setjmp(jb) == 0) swapcontext(&m, &c); break;
    case 4: prepare(quiet, sizeof stk); swapcontext(&m, &c); swapcontext(&m, &c); break;
    case 5: prepare(quiet, 1000); break;
    }
    return 0;
}
`

func TestExecutableContextBails(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "bail.c", contextBailProgram)
	helper := writeExecutableTestSource(t, dir, "native.c", "#include <ucontext.h>\nint native_getcontext(void *c) { return getcontext(c); }\n")
	var object, stderr bytes.Buffer
	if status := run([]string{"-emit-object", source}, &object, &stderr); status != 0 {
		t.Fatalf("emit: %d %q", status, &stderr)
	}
	objectPath := filepath.Join(dir, "bail.o")
	if err := os.WriteFile(objectPath, object.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "bail")
	if out, err := exec.Command(driver, objectPath, helper, "-o", output, "-pthread").CombinedOutput(); err != nil {
		t.Fatalf("link: %v\n%s", err, out)
	}
	for _, tc := range []struct{ mode, want string }{
		{"1", "not filled in by nyancc's getcontext"},
		{"2", "'makecontext' marks the bottom of a coroutine stack"},
		{"3", "jmp_buf was saved in another context"},
		{"4", "the context has finished"},
		{"5", "uc_stack.ss_size is too small"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			text, sig := runBailing(t, output, tc.mode)
			if sig != syscall.SIGABRT || !strings.Contains(text, tc.want) {
				t.Fatalf("died from %v with %q, want SIGABRT and %q", sig, text, tc.want)
			}
		})
	}
}

const contextFreestandingProgram = `#include <ucontext.h>
static ucontext_t m, c, d;
static char stk[16384], stk2[16384];
static int seen;
static void body(int a, int b) {
    for (int i = 0; i < 100; i++) { seen += a + b; swapcontext(&c, &m); }
}
static void tail(void) { seen += 1000; }
static void make(ucontext_t *ctx, char *stack, size_t size, void (*fn)(void), int argc, int x, int y) {
    getcontext(ctx);
    ctx->uc_stack.ss_sp = stack;
    ctx->uc_stack.ss_size = size;
    ctx->uc_link = &m;
    if (argc) makecontext(ctx, fn, 2, x, y); else makecontext(ctx, fn, 0);
}
int _start(int argc, char **argv) {
    if (argc == 2) {
        switch (argv[1][0]) {
        case '1': getcontext(&c); c.uc_stack.ss_size = 16384; makecontext(&c, tail, 0); break;
        case '2': make(&d, stk2, sizeof stk2, tail, 0, 0, 0); swapcontext(&m, &d); swapcontext(&m, &d); break;
        case '3': make(&d, stk2, sizeof stk2, tail, 0, 0, 0); d.uc_link = 0; swapcontext(&m, &d); return 9;
        }
        return 0;
    }
    make(&c, stk, sizeof stk, (void (*)(void))body, 1, 2, 3);
    for (int i = 0; i < 100; i++) swapcontext(&m, &c);
    return seen == 500 ? 42 : 1;
}
`

func TestFreestandingContextBuiltin(t *testing.T) {
	driver := freestandingTestCompiler(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "start.c", contextFreestandingProgram)
	image := filepath.Join(dir, "image")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, source}, &stdout, &stderr); status != 0 {
		t.Fatalf("compile returned %d, stderr %q", status, &stderr)
	}
	if status := runFreestandingImage(t, image); status != 42 {
		t.Errorf("image returned %d, want 42", status)
	}
	for _, tc := range []struct{ arg, want string }{
		{"1", "uc_stack.ss_sp is null"},
		{"2", "the context has finished"},
	} {
		t.Run(tc.arg, func(t *testing.T) {
			text, sig := runBailing(t, image, tc.arg)
			if sig != syscall.SIGABRT || !strings.Contains(text, tc.want) {
				t.Fatalf("died from %v with %q, want SIGABRT and %q", sig, text, tc.want)
			}
		})
	}
	// A context with no uc_link ends the program through exit_group(0).
	if status := runFreestandingImage(t, image, "3"); status != 0 {
		t.Errorf("a context with no link ended with status %d, want 0", status)
	}
}
