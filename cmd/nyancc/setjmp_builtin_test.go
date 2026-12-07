//go:build linux

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// The built-in setjmp family in executables: hosted with -o, linked from
// -emit-object, and freestanding with -nostdlib. The hosted program is also
// built by gcc -O0, and its output is the expected output.
var regexpSetjmpImport = regexp.MustCompile(`\b_*(sig)?(set|long)jmp\b`)

const setjmpBuiltinProgram = `#include <setjmp.h>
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
static jmp_buf env;
static void jump(int value) { longjmp(env, value); }
static void descend(int depth) {
    volatile char pad[200];
    pad[0] = (char)depth;
    if (depth == 0) jump(-7);
    descend(depth - 1);
    pad[1] = 0;
}
static int compare(const void *a, const void *b) { jump(31); return 0; }
static int thread_body(void *arg) {
    jmp_buf local;
    int total = 0;
    for (int i = 1; i <= 20; i++) {
        int r = setjmp(local);
        if (r == 0) longjmp(local, i);
        total += r;
    }
    return total;
}
static int vla(int n) {
    int r = setjmp(env);
    int a[n];
    for (int i = 0; i < n; i++) a[i] = i + r;
    if (r == 0) jump(2);
    int s = 0;
    for (int i = 0; i < n; i++) s += a[i];
    return s;
}
static void big(void) {
    volatile int a[40000];
    a[0] = 9;
    a[39999] = 3;
    jump(a[0] + a[39999]);
}
int main(void) {
    int r = setjmp(env);
    if (r == 0) jump(0);
    printf("zero becomes %d\n", r);
    r = setjmp(env);
    if (r == 0) descend(500);
    printf("deep %d\n", r);
    int v[3] = {3, 2, 1};
    r = setjmp(env);
    if (r == 0) qsort(v, 3, sizeof v[0], compare);
    printf("qsort %d\n", r);
    printf("vla %d\n", vla(6));
    r = setjmp(env);
    if (r == 0) big();
    printf("big %d\n", r);
    thrd_t t[3];
    int sum = 0, status;
    for (int i = 0; i < 3; i++) thrd_create(&t[i], thread_body, 0);
    for (int i = 0; i < 3; i++) { thrd_join(t[i], &status); sum += status; }
    printf("threads %d\n", sum);
    sigjmp_buf sb;
    if (!sigsetjmp(sb, 1)) { set_mask(0); siglongjmp(sb, 1); }
    printf("restored %lu\n", mask_bit_set());
    if (!sigsetjmp(sb, 0)) { set_mask(0); siglongjmp(sb, 1); }
    printf("not restored %lu\n", mask_bit_set());
    return 0;
}
`

const setjmpBuiltinOutput = `zero becomes 1
deep -7
qsort 31
vla 27
big 12
threads 630
restored 0
not restored 1
`

// skipForeignCompiler skips a test that links with the system cc when that cc
// builds for another architecture than the test binary (an amd64 test binary
// under QEMU on an arm64 host: its cc makes arm64 objects and cannot link the
// amd64 ones; there is no amd64 cross compiler here).
func skipForeignCompiler(t *testing.T, driver string) {
	t.Helper()
	out, err := exec.Command(driver, "-dumpmachine").Output()
	if err != nil {
		return
	}
	machine := strings.TrimSpace(string(out))
	if (runtime.GOARCH == "amd64" && !strings.HasPrefix(machine, "x86_64")) || (runtime.GOARCH == "arm64" && !strings.HasPrefix(machine, "aarch64")) {
		t.Skipf("system compiler %s targets %s, not %s", driver, machine, runtime.GOARCH)
	}
}

func setjmpTestDriver(t *testing.T) string {
	t.Helper()
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("requires a Linux amd64 or arm64 linker")
	}
	driver, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("system compiler driver unavailable")
	}
	skipForeignCompiler(t, driver)
	crt, err := exec.Command(driver, "-print-file-name=Scrt1.o").Output()
	if err != nil {
		t.Skipf("could not locate C startup objects: %v", err)
	}
	if _, err := os.Stat(strings.TrimSpace(string(crt))); err != nil {
		t.Skipf("C startup object unavailable: %v", err)
	}
	return driver
}

func TestExecutableSetjmpBuiltin(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "builtin.c", setjmpBuiltinProgram)
	reference := filepath.Join(dir, "reference")
	if out, err := exec.Command(driver, "-O0", "-w", source, "-o", reference).CombinedOutput(); err != nil {
		t.Fatalf("gcc build: %v\n%s", err, out)
	}
	want, err := exec.Command(reference).Output()
	if err != nil || string(want) != setjmpBuiltinOutput {
		t.Fatalf("gcc -O0 output %q (%v), expected %q", want, err, setjmpBuiltinOutput)
	}
	check := func(t *testing.T, path string) {
		t.Helper()
		got, err := exec.Command(path).CombinedOutput()
		if err != nil || string(got) != string(want) {
			t.Fatalf("run: %v, output %q, want %q", err, got, want)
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
		// The object has no libc setjmp or longjmp import.
		out, err := exec.Command("nm", "-u", objectPath).Output()
		if err == nil && regexpSetjmpImport.Match(out) {
			t.Errorf("object imports a libc jump function:\n%s", out)
		}
		output := filepath.Join(dir, "linked")
		if out, err := exec.Command(driver, objectPath, "-o", output, "-pthread").CombinedOutput(); err != nil {
			t.Fatalf("link: %v\n%s", err, out)
		}
		check(t, output)
	})
}

// Two objects that both embed the library share one key, one thread token and
// one buffer format: a checkpoint in one and a jump in the other work.
func TestExecutableSetjmpTwoObjects(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	first := writeExecutableTestSource(t, dir, "first.c", `#include <setjmp.h>
#include <stdio.h>
jmp_buf shared;
void jump_elsewhere(int);
int main(void) {
    int r = setjmp(shared);
    if (r == 0) jump_elsewhere(21);
    printf("%d\n", r * 2);
    return 0;
}
`)
	second := writeExecutableTestSource(t, dir, "second.c", `#include <setjmp.h>
extern jmp_buf shared;
void jump_elsewhere(int v) { longjmp(shared, v); }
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
	if out, err := exec.Command(driver, append(objects, "-o", output)...).CombinedOutput(); err != nil {
		t.Fatalf("link: %v\n%s", err, out)
	}
	got, err := exec.Command(output).CombinedOutput()
	if err != nil || string(got) != "42\n" {
		t.Fatalf("run: %v %q", err, got)
	}
}

// runBailing runs an executable that must die from SIGABRT (or the trap
// signals when trap is set) and returns its standard error.
func runBailing(t *testing.T, path string, args ...string) (stderr string, sig syscall.Signal) {
	t.Helper()
	var errBuf bytes.Buffer
	cmd := exec.Command(path, args...)
	cmd.Stderr = &errBuf
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("executable survived (%v), stderr %q", err, errBuf.String())
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() {
		t.Fatalf("executable did not die from a signal: %v, stderr %q", err, errBuf.String())
	}
	return errBuf.String(), status.Signal()
}

const setjmpBailProgram = `#include <setjmp.h>
#include <stdlib.h>
#include <threads.h>
static jmp_buf env, zeroed;
static jmp_buf *saved;
static void remember(void) { jmp_buf local; saved = &local; if (setjmp(local) == 0) return; }
static int from_thread(void *arg) { longjmp(env, 1); return 0; }
int native_fill(void *);
int main(int argc, char **argv) {
    int mode = argc > 1 ? atoi(argv[1]) : 0;
    switch (mode) {
    case 1: longjmp(zeroed, 1);
    case 2: remember(); longjmp(*saved, 1);
    case 3: if (setjmp(env) == 0) { thrd_t t; thrd_create(&t, from_thread, 0); thrd_join(t, 0); } break;
    case 4: if (setjmp(env) == 0) { env->__record[1] ^= 4; longjmp(env, 1); } break;
    case 5: if (setjmp(env) == 0) { env->__magic ^= 4; longjmp(env, 1); } break;
    case 6: native_fill(env); longjmp(env, 1);
    }
    return 0;
}
`

func TestExecutableSetjmpBails(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "bail.c", setjmpBailProgram)
	helper := writeExecutableTestSource(t, dir, "native.c", "#include <setjmp.h>\nint native_fill(jmp_buf b) { return setjmp(b); }\n")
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
	trap := syscall.SIGTRAP
	if runtime.GOARCH == "amd64" {
		trap = syscall.SIGILL
	}
	for _, tc := range []struct {
		mode   string
		want   string
		signal syscall.Signal
	}{
		{"1", "jmp_buf not created by nyancc's setjmp", syscall.SIGABRT},
		{"2", "has already returned", syscall.SIGABRT},
		{"3", "filled in by another thread or program", syscall.SIGABRT},
		{"4", "", trap},
		{"5", "jmp_buf not created by nyancc's setjmp", syscall.SIGABRT},
		{"6", "jmp_buf not created by nyancc's setjmp", syscall.SIGABRT},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			text, sig := runBailing(t, output, tc.mode)
			if sig != tc.signal || !strings.Contains(text, tc.want) {
				t.Fatalf("died from %v with %q, want %v and %q", sig, text, tc.signal, tc.want)
			}
		})
	}
}

const setjmpFreestandingProgram = `#include <setjmp.h>
long __nyancc_syscall(long, long, long, long, long, long);
#if defined(__NYANCC_LONG_DOUBLE_BINARY128__)
#define SYS_RT_SIGPROCMASK 135
#else
#define SYS_RT_SIGPROCMASK 14
#endif
static jmp_buf env;
static jmp_buf zeroed;
static jmp_buf *saved;
static void remember(void) { jmp_buf local; saved = &local; if (setjmp(local) == 0) return; }
static void jump(int v) { longjmp(env, v); }
static void descend(int n) { volatile int pad[16]; pad[0] = n; if (n == 0) jump(0); descend(n - 1); pad[1] = 1; }
static unsigned long mask(void) { unsigned long m = 0; __nyancc_syscall(SYS_RT_SIGPROCMASK, 0, 0, (long)&m, 8, 0); return m; }
int _start(int argc, char **argv) {
    if (argc == 2) {
        switch (argv[1][0]) {
        case '1': longjmp(zeroed, 1);
        case '2': remember(); longjmp(*saved, 1);
        case '3': if (setjmp(env) == 0) { env->__record[2] ^= 1; longjmp(env, 1); } break;
        }
        return 0;
    }
    int r = setjmp(env);
    if (r == 0) descend(100);
    int ok = r == 1;
    sigjmp_buf sb;
    unsigned long bit = 1UL << 9;
    if (!sigsetjmp(sb, 1)) { __nyancc_syscall(SYS_RT_SIGPROCMASK, 0, (long)&bit, 0, 8, 0); siglongjmp(sb, -4); }
    ok += !(mask() & bit);
    if (!sigsetjmp(sb, 0)) { __nyancc_syscall(SYS_RT_SIGPROCMASK, 0, (long)&bit, 0, 8, 0); siglongjmp(sb, 4); }
    ok += !!(mask() & bit);
    return ok == 3 ? 42 : 1;
}
`

func TestFreestandingSetjmpBuiltin(t *testing.T) {
	driver := freestandingTestCompiler(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "start.c", setjmpFreestandingProgram)
	image := filepath.Join(dir, "image")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, source}, &stdout, &stderr); status != 0 {
		t.Fatalf("compile returned %d, stderr %q", status, &stderr)
	}
	if status := runFreestandingImage(t, image); status != 42 {
		t.Errorf("image returned %d, want 42", status)
	}
	trap := syscall.SIGTRAP
	if runtime.GOARCH == "amd64" {
		trap = syscall.SIGILL
	}
	for _, tc := range []struct {
		arg, want string
		signal    syscall.Signal
	}{
		{"1", "jmp_buf not created by nyancc's setjmp", syscall.SIGABRT},
		{"2", "has already returned", syscall.SIGABRT},
		{"3", "", trap},
	} {
		t.Run(tc.arg, func(t *testing.T) {
			text, sig := runBailing(t, image, tc.arg)
			if sig != tc.signal || !strings.Contains(text, tc.want) {
				t.Fatalf("died from %v with %q, want %v and %q", sig, text, tc.signal, tc.want)
			}
		})
	}
}
