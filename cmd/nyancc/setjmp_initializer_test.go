package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// setjmp as the whole initializer of an integer object, or the whole right
// operand of an assignment (an extension, docs/IMPLEMENTATION_DEFINED.md), in a
// hosted executable made with -o and one linked from -emit-object. The expected
// output is what gcc -O0 prints.
const setjmpInitializerSource = `#include <setjmp.h>
#include <stdio.h>
#include <stdlib.h>
static jmp_buf jb;
static int g;
static long gl;
static void jump(int v) { longjmp(jb, v); }
static int basic(void) {
    int r = setjmp(jb);
    int count = 0;
    volatile int vcount = 0;
    if (r == 0) { count = 5; vcount = 7; jump(3); }
    return r * 1000 + count * 10 + vcount;
}
static int loops(void) {
    int total = 0;
    for (int i = 0; i < 4; i++) {
        volatile int n = 0;
        int r = setjmp(jb);
        n += 1;
        total += r;
        if (r < 3) jump(r + 1);
        total += n * 100;
    }
    return total;
}
static int assign(void) {
    int r; long l; unsigned u; char c; _Bool b; short s;
    volatile int w;
    int calls = 0;
    r = setjmp(jb);
    calls++; /* non-volatile modified: indeterminate in C; compare via volatile only */
    if (r == 0) jump(300);
    l = setjmp(jb); if (l == 0) jump(-5);
    u = setjmp(jb); if (u == 0) jump(-1);
    c = setjmp(jb); if (c == 0) jump(300);
    b = setjmp(jb); if (b == 0) jump(7);
    s = setjmp(jb); if (s == 0) jump(70000);
    g = setjmp(jb); if (g == 0) jump(11);
    gl = setjmp(jb); if (gl == 0) jump(-9);
    w = setjmp(jb); if (w == 0) jump(12);
    printf("%d %ld %u %d %d %d %d %ld %d\n", r, l, u, c, b, s, g, gl, w);
    return 0;
}
static int cq(void) {
    const int r = setjmp(jb);
    volatile const long vr = setjmp(jb);
    unsigned long long u = setjmp(jb);
    static int count;
    if (count++ < 2) jump(count + 10);
    printf("cq %d %ld %llu\n", r, vr, u);
    return r;
}
static int vla(int n) {
    int r = setjmp(jb);
    int a[n];
    for (int i = 0; i < n; i++) a[i] = i * r;
    volatile int k = 0;
    if (r < 2) { k = 1; jump(r + 1); }
    int s = 0;
    for (int i = 0; i < n; i++) s += a[i];
    return s + r;
}
static int nested(int d) {
    if (d == 0) return 0;
    int r = setjmp(jb);
    if (r == 0) { jump(d); }
    return r + nested(d - 1);
}
static int voidc(void) {
    static volatile int n;
    n = 0;
    (void)setjmp(jb);
    if (n++ < 3) jump(1);
    return n;
}
static int mod_after(void) {
    volatile int v = 1;
    int x = 1;
    int r = setjmp(jb);
    if (r == 0) { v = 2; x = 2; jump(1); }
    printf("mod_after v=%d\n", v);
    return v;
}
int main(void) {
    printf("%d\n", basic());
    printf("%d\n", loops());
    assign();
    cq();
    printf("%d %d\n", vla(5), vla(1));
    printf("%d\n", nested(5));
    printf("%d\n", voidc());
    mod_after();
    return 0;
}
`

const setjmpInitializerOutput = `3000
1624
300 -5 4294967295 44 1 4464 11 -9 12
cq 0 0 12
22 2
15
4
mod_after v=2
`

func TestExecutableSetjmpInitializer(t *testing.T) {
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("requires a Linux amd64 or arm64 linker")
	}
	driver, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("system compiler driver unavailable")
	}
	crt, err := exec.Command(driver, "-print-file-name=Scrt1.o").Output()
	if err != nil {
		t.Skipf("could not locate C startup objects: %v", err)
	}
	if _, err := os.Stat(strings.TrimSpace(string(crt))); err != nil {
		t.Skipf("C startup object unavailable: %v", err)
	}
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "setjmp.c", setjmpInitializerSource)
	check := func(t *testing.T, path string) {
		t.Helper()
		if result, err := exec.Command(path).CombinedOutput(); err != nil || string(result) != setjmpInitializerOutput {
			t.Fatalf("run executable: %v, output %q, want %q", err, result, setjmpInitializerOutput)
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
		objectPath := filepath.Join(dir, "setjmp.o")
		if err := os.WriteFile(objectPath, object.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		output := filepath.Join(dir, "linked")
		if out, err := exec.Command(driver, objectPath, "-o", output).CombinedOutput(); err != nil {
			t.Fatalf("link: %v\n%s", err, out)
		}
		check(t, output)
	})
}
