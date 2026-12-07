//go:build linux && !386 && !arm

package frontend

import (
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// Source offsets are 32-bit (source_loc.go), so a source of 4 GiB or more is
// rejected before it is read. The string is an untouched anonymous mapping.
func TestLexRejectsSourceOf4GiB(t *testing.T) {
	const size = 1<<32 - 4
	mem, err := syscall.Mmap(-1, 0, size, syscall.PROT_READ, syscall.MAP_PRIVATE|syscall.MAP_ANON|syscall.MAP_NORESERVE)
	if err != nil {
		t.Skipf("cannot map %d bytes: %v", size, err)
	}
	defer syscall.Munmap(mem)
	source := unsafe.String(&mem[0], len(mem))
	if _, err := LexSourceFile(source, 1); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("lexSourceFile of %d bytes: %v, want a too-large error", size, err)
	}
}
