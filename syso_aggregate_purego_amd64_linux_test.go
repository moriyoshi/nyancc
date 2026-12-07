//go:build linux && amd64

package nyancc

import (
	"runtime"
	"syscall"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"
)

// This stub independently implements the SysV ABI for { char a; long b; }:
// read RDI and RSI, and return the adjusted fields in RAX and RDX.
func TestPureGoPaddedIntegerStructABI(t *testing.T) {
	code := []byte{0x8d, 0x47, 0x02, 0x48, 0x8d, 0x56, 0x11, 0xc3}
	page, err := syscall.Mmap(-1, 0, len(code), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Munmap(page)
	copy(page, code)
	if err := syscall.Mprotect(page, syscall.PROT_READ|syscall.PROT_EXEC); err != nil {
		t.Fatal(err)
	}
	type padded struct {
		A int8
		_ uint8
		_ uint8
		_ uint8
		_ uint8
		_ uint8
		_ uint8
		_ uint8
		B int64
	}
	var call func(padded) padded
	purego.RegisterFunc(&call, uintptr(unsafe.Pointer(&page[0])))
	got := call(padded{A: 4, B: 100})
	runtime.KeepAlive(page)
	if got.A != 6 || got.B != 117 {
		t.Fatalf("got %+v, want A=6 B=117", got)
	}
}

// The stub returns { long a; float b; float c; } in RAX and XMM0.
func TestPureGoMixedTwoFloatReturn(t *testing.T) {
	code := []byte{
		0xb8, 7, 0, 0, 0, // mov $7, %eax
		0x31, 0xd2, // xor %edx, %edx (make the wrong register deterministic)
		0x48, 0xb9, 0, 0, 0, 0x40, 0, 0, 0x40, 0x40, // movabs $0x4040000040000000, %rcx
		0x66, 0x48, 0x0f, 0x6e, 0xc1, // movq %rcx, %xmm0
		0xc3,
	}
	page, err := syscall.Mmap(-1, 0, len(code), syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_PRIVATE|syscall.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Munmap(page)
	copy(page, code)
	if err := syscall.Mprotect(page, syscall.PROT_READ|syscall.PROT_EXEC); err != nil {
		t.Fatal(err)
	}
	type mixed struct {
		A    int64
		B, C float32
	}
	var call func() mixed
	purego.RegisterFunc(&call, uintptr(unsafe.Pointer(&page[0])))
	got := call()
	runtime.KeepAlive(page)
	if got == (mixed{7, 2, 3}) {
		t.Skip("PureGo now decodes this return correctly")
	}
	if got != (mixed{7, 0, 0}) {
		t.Fatalf("unexpected PureGo result: %+v", got)
	}
}
