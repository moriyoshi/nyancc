//go:build linux

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Variable length arrays and alloca on 386 (docs/IMPLEMENTATION_DEFINED.md,
// "386 (ILP32) code generation"): small blocks live in the frame, the others
// in a mapping of the freestanding helper (mmap2 and munmap through int $0x80)
// or glibc's posix_memalign and free.

// The same program in two nyancc builds and in the gcc -m32 build must print
// the same bytes: freestanding (the mapping helper) and hosted (glibc).
func TestI386VLADifferential(t *testing.T) {
	env := i386Tools(t)
	dir := t.TempDir()
	nc := filepath.Join(dir, "nc")
	var stdout, stderr bytes.Buffer
	args := []string{"-std=gnu23", "-ffreestanding", "-nostdlib", "-target", "386", "-cc", env.cc, "-o", nc,
		filepath.Join(i386Dir, "vla.c"), filepath.Join(i386Dir, "start.c")}
	if status := run(args, &stdout, &stderr); status != 0 {
		t.Fatalf("nyancc %v returned %d: %s%s", args, status, &stdout, &stderr)
	}
	var objects []string
	for _, unit := range []string{"vla.c", "sys.c", "refstring.c"} {
		object := filepath.Join(dir, unit+".o")
		env.gccObject(t, object, filepath.Join(i386Dir, unit))
		objects = append(objects, object)
	}
	gcc := filepath.Join(dir, "gcc")
	env.link(t, gcc, objects...)
	want, wantStatus := env.execute(t, gcc)
	if len(want) == 0 {
		t.Fatal("the oracle printed nothing")
	}
	got, status := env.execute(t, nc)
	if !bytes.Equal(got, want) || status != wantStatus {
		t.Errorf("freestanding: status %d, want %d; output differs:\n--- nyancc\n%s\n--- gcc\n%s", status, wantStatus, got, want)
	}

	h := i386HostedTools(t)
	hosted := filepath.Join(dir, "hosted")
	h.nyancc(t, hosted, []string{"-std=gnu23", "-I", i386Dir}, filepath.Join(i386Dir, "hosted", "vla.c"))
	got, status = h.run32(t, hosted)
	if !bytes.Equal(got, want) || status != wantStatus {
		t.Errorf("hosted: status %d, want %d; output differs:\n--- nyancc\n%s\n--- gcc\n%s", status, wantStatus, got, want)
	}
}

// VLAs and alloca beside records by value, variadic definitions, large frames,
// floating-point arrays, switch cases and VLA parameters: hosted, compared with
// gcc -m32.
func TestI386VLAMixed(t *testing.T) {
	h := i386HostedTools(t)
	dir := t.TempDir()
	source := filepath.Join(i386Dir, "hosted", "vla_mix.c")
	nc, gcc := filepath.Join(dir, "nc"), filepath.Join(dir, "gcc")
	h.nyancc(t, nc, []string{"-std=gnu23"}, source)
	h.gccBuild(t, gcc, source)
	want, wantStatus := h.run32(t, gcc)
	got, status := h.run32(t, nc)
	if len(want) < 20 || !bytes.Equal(got, want) || status != wantStatus {
		t.Errorf("status %d, want %d; output differs:\n--- nyancc\n%s\n--- gcc\n%s", status, wantStatus, got, want)
	}
}

// Which blocks reach the allocator and that every one is released: glibc's
// posix_memalign and free are wrapped by the linker with counters.
func TestI386VLAAllocatorCounts(t *testing.T) {
	h := i386HostedTools(t)
	dir := t.TempDir()
	object, wrap, image := filepath.Join(dir, "count.o"), filepath.Join(dir, "wrap.o"), filepath.Join(dir, "count")
	var stdout, stderr bytes.Buffer
	args := []string{"-std=gnu23", "-c", "-target", "386", "-o", object, filepath.Join(i386Dir, "hosted", "vla_count.c")}
	if status := run(args, &stdout, &stderr); status != 0 {
		t.Fatalf("nyancc %v returned %d: %s%s", args, status, &stdout, &stderr)
	}
	if _, err := h.output(t, h.gcc, append(append([]string(nil), h.gccArgs...), "-w", "-c", "-o", wrap, filepath.Join(i386Dir, "hosted", "vla_count_wrap.c"))...); err != nil {
		t.Fatal(err)
	}
	link := append(append([]string(nil), h.gccArgs...), "-no-pie", "-o", image, object, wrap, "-Wl,--wrap=posix_memalign", "-Wl,--wrap=free")
	if _, err := h.output(t, h.gcc, link...); err != nil {
		t.Fatalf("link: %v", err)
	}
	out, status := h.run32(t, image)
	if status != 0 {
		t.Fatalf("status %d: %s", status, out)
	}
	const want = `small VLA                    allocs 0 frees 0 live 0 misaligned 0
VLA of 260 bytes             allocs 1 frees 1 live 0 misaligned 0
VLA of 400000 bytes          allocs 1 frees 1 live 0 misaligned 0
VLA aligned to 64            allocs 1 frees 1 live 0 misaligned 0
two big VLAs                 allocs 2 frees 2 live 0 misaligned 0
loop with break              allocs 8 frees 8 live 0 misaligned 0
goto out of a VLA scope      allocs 1 frees 1 live 0 misaligned 0
return inside a VLA scope    allocs 1 frees 1 live 0 misaligned 0
alloca 300 bytes             allocs 0 frees 0 live 0 misaligned 0
alloca 2 x 1000 bytes        allocs 2 frees 2 live 0 misaligned 0
alloca mixed                 allocs 2 frees 2 live 0 misaligned 0
alloca 100 x 40 bytes        allocs 90 frees 90 live 0 misaligned 0
alloca aligned to 1024       allocs 1 frees 1 live 0 misaligned 0
recursion                    allocs 50 frees 50 live 0 misaligned 0
results 2 2 1 3
`
	if string(out) != want {
		t.Errorf("counts differ:\n%s\nwant\n%s", out, want)
	}
}

// A size that overflows, a bound that is not positive and a request the
// kernel refuses stop the program: abort in a hosted image, ud2 (SIGILL) in a
// freestanding one.
func TestI386VLAFailStop(t *testing.T) {
	h := i386HostedTools(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "f.c")
	const program = `#include <stdlib.h>
static int vla(int n) { char a[n]; a[0] = 1; return a[0]; }
static int vla2(unsigned n) { int a[n][n]; a[0][0] = 1; return a[0][0]; }
static int al(unsigned n) { char *p = __builtin_alloca(n); p[0] = 1; return p[0]; }
int main(int c, char **v) {
	switch (atoi(v[1])) {
	case 0: return vla(-1);
	case 1: return vla(0);
	case 2: return vla2(70000);
	case 3: return al(0xfffffff0u);
	case 4: return al(0x7ffffff0u);
	case 5: return vla2(65536);
	}
	return 9;
}
`
	if err := os.WriteFile(source, []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(dir, "f")
	h.nyancc(t, image, []string{"-std=gnu23"}, source)
	for _, k := range []string{"0", "1", "2", "3", "4", "5"} {
		_, status := h.execute(t, image, k)
		if status == 0 || status == 9 {
			t.Errorf("hosted case %s: status %d, want a stop", k, status)
		}
	}
	if _, status := h.execute(t, image, "6"); status != 9 {
		t.Errorf("hosted case 6: status %d, want 9", status)
	}

	free := filepath.Join(dir, "g.c")
	const freestanding = `int _start(void) {
	volatile int n = -1;
	char a[n];
	a[0] = 1;
	return a[0];
}
`
	if err := os.WriteFile(free, []byte(freestanding), 0o600); err != nil {
		t.Fatal(err)
	}
	img := filepath.Join(dir, "g")
	var stdout, stderr bytes.Buffer
	args := []string{"-std=gnu23", "-ffreestanding", "-nostdlib", "-target", "386", "-cc", h.cc, "-o", img, free}
	if status := run(args, &stdout, &stderr); status != 0 {
		t.Fatalf("nyancc %v returned %d: %s%s", args, status, &stdout, &stderr)
	}
	if _, status := h.execute(t, img); status == 0 || status == 1 {
		t.Errorf("freestanding: status %d, want a stop", status)
	}
}

// A hosted object with a VLA refers to glibc's allocator and abort.
func TestI386VLAObjectSymbols(t *testing.T) {
	h := i386HostedTools(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "x.c")
	if err := os.WriteFile(source, []byte("int f(int n) { int a[n]; a[0] = n; return a[0]; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	object := filepath.Join(dir, "x.o")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-c", "-target", "386", "-o", object, source}, &stdout, &stderr); status != 0 {
		t.Fatalf("%s%s", &stdout, &stderr)
	}
	out, err := h.output(t, h.objdump, "-t", object)
	if err != nil {
		t.Skip(err)
	}
	for _, name := range []string{"posix_memalign", "free", "abort"} {
		if !strings.Contains(out, name) {
			t.Errorf("a hosted object with a VLA does not refer to %s:\n%s", name, out)
		}
	}
}
