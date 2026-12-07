//go:build linux

package main

import (
	"bytes"
	"path/filepath"
	"testing"
)

// A freestanding static executable links no C library, but generated code can
// still call compiler runtime routines. On arm64 a long double (IEEE binary128)
// conversion calls libgcc, which -nostdlib omits unless the link adds it.
func TestAuditR6FreestandingExecutableLinksCompilerRuntime(t *testing.T) {
	driver := freestandingTestCompiler(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "start.c", `
int _start(void) {
    volatile long double wide = 3.5L;
    volatile double narrow = (double)wide * 2.0;
    volatile long double back = narrow;
    return (int)(back + 0.5L);
}
`)
	image := filepath.Join(dir, "image")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, source}, &stdout, &stderr); status != 0 {
		t.Fatalf("compile returned %d, stdout %q, stderr %q", status, &stdout, &stderr)
	}
	if status := runFreestandingImage(t, image); status != 7 {
		t.Fatalf("image returned %d, want 7", status)
	}
}
