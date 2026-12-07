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

// alloca (docs/IMPLEMENTATION_DEFINED.md, "alloca"): compiled for both object
// targets under -std=gnu23, rejected as undeclared by strict C23, and run in
// executables written by -o, hosted (with a heap check) and freestanding.
const allocaObjectSource = `
#include <alloca.h>
#include <stdlib.h>
long fill(int n) {
    int *a = alloca(n * sizeof(int));
    char *b = __builtin_alloca_with_align(n, 256);
    for (int i = 0; i < n; ++i) { a[i] = i; b[i] = 1; }
    long s = 0;
    for (int i = 0; i < n; ++i) s += a[i] + b[i];
    return s;
}
`

func TestAllocaObjects(t *testing.T) {
	skipOnILP32Host(t)
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			dir := t.TempDir()
			src := writeExecutableTestSource(t, dir, "a.c", allocaObjectSource)
			if _, stderr, status := runCLI(t, "-c", "-std=gnu23", "-target", arch, "-o", filepath.Join(dir, "a.o"), src); status != 0 {
				t.Fatalf("gnu23: status %d: %s", status, stderr)
			}
			if _, stderr, status := runCLI(t, "-emit-object", "-std=gnu23", "-target", arch, src); status != 0 {
				t.Fatalf("emit-object: status %d: %s", status, stderr)
			}
			// Strict C23: the GNU spelling is an undeclared identifier, and
			// <alloca.h> declares an ordinary external function only.
			_, stderr, status := runCLI(t, "-c", "-std=c23", "-target", arch, "-o", filepath.Join(dir, "b.o"), src)
			if status == 0 || !strings.Contains(stderr, "__builtin_alloca") {
				t.Fatalf("strict c23: status %d, stderr %q", status, stderr)
			}
			// The reserved spelling needs no mode.
			reserved := writeExecutableTestSource(t, dir, "r.c", "void *f(unsigned long n) { return __nyancc_alloca(n); }\n")
			if _, stderr, status := runCLI(t, "-c", "-std=c23", "-target", arch, "-o", filepath.Join(dir, "r.o"), reserved); status != 0 {
				t.Fatalf("reserved spelling: status %d: %s", status, stderr)
			}
			// A strict-C23 program may define its own alloca.
			own := writeExecutableTestSource(t, dir, "o.c", "void *alloca(unsigned long n) { return 0; }\nvoid *g(void) { return alloca(4); }\n")
			if _, stderr, status := runCLI(t, "-c", "-std=c23", "-target", arch, "-o", filepath.Join(dir, "o.o"), own); status != 0 {
				t.Fatalf("own alloca: status %d: %s", status, stderr)
			}
		})
	}
}

const allocaExecutableBody = `
static unsigned long trace;
static void note(long **p) { trace = trace * 10 + (unsigned long)(*p)[0]; }
static int run(int n) {
    long *a = __builtin_alloca(4 * sizeof(long));
    a[0] = 1;
    [[nyancc::cleanup(note)]] long *b = a;
    for (int i = 0; i < n; ++i) {
        long *c = __builtin_alloca_with_align(24, 512);
        c[0] = i + 2;
        if (((unsigned long)c & 63) != 0) return 90;
        if (i == 1) continue;
        a[0] += c[0];
    }
    return a[0] == 1 + 2 + 4 + 5 ? 7 : 0;
}
`

func TestAllocaExecutables(t *testing.T) {
	driver := freestandingTestCompiler(t)
	for _, tc := range []struct {
		name, source string
		flags        []string
		status       int
	}{
		{"hosted", `#include <stdlib.h>
#include <string.h>
struct mi { unsigned long f[10]; };
struct mi mallinfo2(void);
static long churn(int n) {
    long s = 0;
    for (int i = 0; i < n; ++i) { char *p = alloca(64); memset(p, i, 64); s += (unsigned char)p[63]; }
    return s;
}
static int cmp(const void *x, const void *y) { return *(const int *)x - *(const int *)y; }
static int sorted(int n) {
    int *v = alloca(n * sizeof(int));
    for (int i = 0; i < n; ++i) v[i] = (i * 7) % n;
    qsort(v, n, sizeof(int), cmp);
    for (int i = 1; i < n; ++i) if (v[i - 1] > v[i]) return 0;
    return 1;
}
` + allocaExecutableBody + `
int main(void) {
    unsigned long before = mallinfo2().f[7];
    for (int k = 0; k < 100; ++k) if (churn(20000) < 0) return 3;
    unsigned long after = mallinfo2().f[7];
    if (after > before + 65536) return 4;
    return run(4) == 7 && trace == 12 && sorted(33) ? 0 : 1;
}
`, []string{"-std=gnu23"}, 0},
		{"freestanding", allocaExecutableBody + `
int _start(void) { return run(4) == 7 && trace == 12 ? 42 : 1; }
`, []string{"-std=gnu23", "-ffreestanding", "-nostdlib"}, 42},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "hosted" {
				crt, err := exec.Command(driver, "-print-file-name=Scrt1.o").Output()
				if err != nil {
					t.Skipf("could not locate C startup objects: %v", err)
				}
				if _, err := os.Stat(strings.TrimSpace(string(crt))); err != nil {
					t.Skipf("C startup object unavailable: %v", err)
				}
			}
			dir := t.TempDir()
			source := writeExecutableTestSource(t, dir, "c.c", tc.source)
			image := filepath.Join(dir, "image")
			var stdout, stderr bytes.Buffer
			args := append(append([]string{}, tc.flags...), "-o", image, "-cc", driver, source)
			if status := run(args, &stdout, &stderr); status != 0 {
				t.Fatalf("compile returned %d, stdout %q, stderr %q", status, &stdout, &stderr)
			}
			if status := runFreestandingImage(t, image); status != tc.status {
				t.Errorf("image returned %d, want %d", status, tc.status)
			}
		})
	}
}
