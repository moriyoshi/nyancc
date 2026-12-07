//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
)

func TestEmitObjectLargeFrameInterop(t *testing.T) {
	const source = `long large(long x) { volatile unsigned char a[65536]; a[0] = x; a[65535] = x + 1; return a[0] + a[65535]; }`
	const caller = `extern long large(long); int main(void) { return large(7) != 15; }`
	dir := t.TempDir()
	object := writeObjectFixture(t, dir, "frame.o", source, abi.C)
	callerPath := filepath.Join(dir, "caller.c")
	if err := os.WriteFile(callerPath, []byte(caller), 0600); err != nil {
		t.Fatal(err)
	}
	linkObjectFixtures(t, dir, callerPath, object)
}

func TestEmitObjectLargeFrameProbes(t *testing.T) {
	const source = `
int large(int x) {
    volatile unsigned char a[65536];
    a[0] = x;
    a[65535] = x + 1;
    return a[0] + a[65535];
}`
	const caller = `
#define _GNU_SOURCE
#include <pthread.h>
#include <sys/mman.h>
#include <sys/wait.h>
#include <sys/resource.h>
#include <unistd.h>
#include <signal.h>
#include <stdint.h>
extern int large(int);
static void *stack;
static void *run(void *arg) {
    (void)arg;
    if (mprotect((char *)stack + 1024*1024 - 32768, 4096, PROT_NONE)) _exit(10);
    return (void *)(intptr_t)large(7);
}
int main(void) {
    if (large(7) != 15) return 1;
    if (sysconf(_SC_PAGESIZE) != 4096) return 0;
    pid_t p = fork();
    if (p == 0) {
        struct rlimit no_core = {0, 0};
        if (setrlimit(RLIMIT_CORE, &no_core)) _exit(14);
        stack = mmap(0, 1024*1024, PROT_READ|PROT_WRITE, MAP_PRIVATE|MAP_ANONYMOUS, -1, 0);
        if (stack == MAP_FAILED) _exit(11);
        pthread_attr_t attr;
        pthread_t thread;
        if (pthread_attr_init(&attr) || pthread_attr_setstack(&attr, stack, 1024*1024) ||
            pthread_create(&thread, &attr, run, 0)) _exit(12);
        pthread_join(thread, 0);
        _exit(13);
    }
    int status;
    if (p < 0 || waitpid(p, &status, 0) != p) return 2;
    return !(WIFSIGNALED(status) && WTERMSIG(status) == SIGSEGV);
}`
	dir := t.TempDir()
	object := writeObjectFixture(t, dir, "frame.o", source, abi.C)
	callerPath := filepath.Join(dir, "caller.c")
	if err := os.WriteFile(callerPath, []byte(caller), 0600); err != nil {
		t.Fatal(err)
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("C compiler unavailable")
	}
	binary := filepath.Join(dir, "probe")
	check := filepath.Join(dir, "check.c")
	if err := os.WriteFile(check, []byte("#include <pthread.h>\nint main(void) { pthread_attr_t a; return pthread_attr_init(&a); }"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command(cc, "-pthread", "-o", binary, check).Run(); err != nil {
		t.Skip("C compiler with hosted libc unavailable")
	}
	out, err := exec.Command(cc, "-pthread", "-o", binary, callerPath, object).CombinedOutput()
	if err != nil {
		t.Fatalf("link fixture: %v\n%s", err, out)
	}
	out, err = exec.Command(binary).CombinedOutput()
	if err != nil {
		t.Fatalf("run fixture: %v\n%s", err, out)
	}
}
