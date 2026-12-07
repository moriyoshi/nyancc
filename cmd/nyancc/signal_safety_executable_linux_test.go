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

// The async-signal-safety guard in executables (docs/DESIGN-unwind.md 2.4):
// the entry thunk and the checks of library/signal.c in a hosted -o
// executable and in two -emit-object objects linked together, with real
// signals; a compile-time violation is reported by the driver.

const signalExecutableProgram = `#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <errno.h>
#include <setjmp.h>
long write(int, const void *, unsigned long);
static void say(const char *s) { write(1, s, strlen(s)); }
static volatile sig_atomic_t got;
static sigjmp_buf jb;
static void h(int s) { got = s; errno = 99; say("[h]"); }
static void helper(void) { printf("unsafe\n"); }
static void (*volatile fp)(void) = helper;
static void bad(int s) { say("[bad]"); fp(); say("[not reached]"); }
static void jump(int s) { say("[jump]"); siglongjmp(jb, 1); }
static int (*volatile pf)(const char *, ...) = printf;
static void badnative(int s) { pf("x"); say("[not reached]"); }
int main(int argc, char **argv) {
    int mode = argc > 1 ? atoi(argv[1]) : 0;
    switch (mode) {
    case 0:
        signal(SIGUSR1, h);
        errno = 7;
        raise(SIGUSR1);
        if (got != SIGUSR1 || errno != 7) return 1;
        say("[ok]");
        return 0;
    case 1: signal(SIGUSR1, bad); raise(SIGUSR1); return 0;
    case 2: signal(SIGUSR1, badnative); raise(SIGUSR1); return 0;
    case 3:
        signal(SIGUSR1, jump);
        if (sigsetjmp(jb, 1) == 0) raise(SIGUSR1);
        fp();
        return 0;
    }
    return 1;
}
`

const signalExecutableOther = `#include <stdio.h>
void helper_in_other_unit(void) { printf("other\n"); }
`

func TestExecutableSignalSafety(t *testing.T) {
	driver := setjmpTestDriver(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "signal.c", signalExecutableProgram)
	other := writeExecutableTestSource(t, dir, "other.c", signalExecutableOther)
	check := func(t *testing.T, path string) {
		t.Helper()
		got, err := exec.Command(path).CombinedOutput()
		if err != nil || string(got) != "[h][ok]" {
			t.Fatalf("run: %v, output %q", err, got)
		}
		for mode, want := range map[string]string{
			"1": "call to 'printf' from a signal handler: it is not async-signal-safe",
			"2": "call to 'printf' from a signal handler: it is not async-signal-safe",
		} {
			stderr, sig := runBailing(t, path, mode)
			if sig.String() != "aborted" || !strings.Contains(stderr, want) {
				t.Errorf("mode %s: signal %v, stderr %q, want %q", mode, sig, stderr, want)
			}
		}
		// siglongjmp out of a handler, then an unsafe call through a pointer:
		// the thread is no longer in a handler.
		got, err = exec.Command(path, "3").CombinedOutput()
		if err != nil || string(got) != "[jump]unsafe\n" {
			t.Errorf("mode 3: %v, output %q", err, got)
		}
	}
	t.Run("-o", func(t *testing.T) {
		output := filepath.Join(dir, "program")
		var stdout, stderr bytes.Buffer
		if status := run([]string{"-o", output, "-cc", driver, source, other}, &stdout, &stderr); status != 0 {
			t.Fatalf("compile returned %d, stderr %q", status, &stderr)
		}
		check(t, output)
	})
	t.Run("-emit-object", func(t *testing.T) {
		var object, stderr bytes.Buffer
		if status := run([]string{"-emit-object", source}, &object, &stderr); status != 0 {
			t.Fatalf("emit returned %d, stderr %q", status, &stderr)
		}
		objectPath := filepath.Join(dir, "signal.o")
		if err := os.WriteFile(objectPath, object.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		output := filepath.Join(dir, "linked")
		if out, err := exec.Command(driver, objectPath, "-o", output, "-pthread").CombinedOutput(); err != nil {
			t.Fatalf("link: %v\n%s", err, out)
		}
		check(t, output)
	})
	t.Run("compile-time error", func(t *testing.T) {
		bad := writeExecutableTestSource(t, dir, "violation.c", `#include <signal.h>
#include <stdio.h>
static void inner(int s) { printf("%d", s); }
static void h(int s) { inner(s); }
int main(void) { signal(SIGINT, h); return 0; }
`)
		var stdout, stderr bytes.Buffer
		if status := run([]string{"-o", filepath.Join(dir, "never"), "-cc", driver, bad}, &stdout, &stderr); status == 0 {
			t.Fatal("the violation was accepted")
		}
		for _, want := range []string{"violation.c:3:", `call to "printf" in a signal handler`, "h", "inner"} {
			if !strings.Contains(stderr.String(), want) {
				t.Errorf("stderr lacks %q: %s", want, &stderr)
			}
		}
	})
}
