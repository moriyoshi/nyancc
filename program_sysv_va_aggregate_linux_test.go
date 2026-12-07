//go:build linux && amd64

package nyancc

import (
	"runtime"
	"structs"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestSysVNativeVariadicRecords(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <stdarg.h>
struct Mixed { double x; long y; };
struct Big { long a; long b; long c; };
long records(int fixed, ...) {
    va_list ap; va_start(ap);
    struct Mixed m = va_arg(ap, struct Mixed);
    struct Big b = va_arg(ap, struct Big);
    double after = va_arg(ap, double);
    va_end(ap);
    return fixed + (long)m.x + m.y + b.a + b.b + b.c + (long)after;
}
long rollback(long a, long b, long c, long d, long e, long f, ...) {
    va_list ap; va_start(ap);
    struct Mixed m = va_arg(ap, struct Mixed);
    double after = va_arg(ap, double);
    va_end(ap);
    return a + b + c + d + e + f + (long)m.x + m.y + (long)after;
}
long generated_records(void) {
    struct Mixed m = { 2.0, 3 }; struct Big b = { 4, 5, 6 };
    return records(1, m, b, 7.0);
}
long generated_rollback(void) {
    struct Mixed m = { 2.0, 3 };
    return rollback(1, 2, 3, 4, 5, 6, m, 7.0);
}
`
	type mixed struct {
		_ structs.HostLayout
		X float64
		Y int64
	}
	type big struct {
		_       structs.HostLayout
		A, B, C int64
	}
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "generated_records", 28)
			assertProgramResult(t, p, "generated_rollback", 33)
			addr, err := p.native.codes["records"].EntryAddress()
			if err != nil {
				t.Fatal(err)
			}
			var records func(...any) int64
			purego.RegisterFunc(&records, addr)
			if got := records(int32(1), mixed{X: 2, Y: 3}, big{A: 4, B: 5, C: 6}, float64(7)); got != 28 {
				t.Fatalf("native records = %d, want 28", got)
			}
			addr, err = p.native.codes["rollback"].EntryAddress()
			if err != nil {
				t.Fatal(err)
			}
			// Hand-written SysV caller: fill all six GP registers, put the
			// whole mixed record on the stack, and leave XMM0 for the next
			// double. Purego's struct placement spills only the INTEGER half
			// when that bank is full, so it cannot serve as this fixture.
			code := []byte{
				0x49, 0x89, 0xfb, // mov r11,rdi (target)
				0x48, 0x83, 0xec, 0x18, // sub rsp,24
				0x48, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0x40, // mov rax, bits(2.0)
				0x48, 0x89, 0x04, 0x24, // mov [rsp],rax
				0x48, 0xc7, 0x44, 0x24, 0x08, 3, 0, 0, 0, // mov qword [rsp+8],3
				0x48, 0xb8, 0, 0, 0, 0, 0, 0, 0x1c, 0x40, // mov rax, bits(7.0)
				0x66, 0x48, 0x0f, 0x6e, 0xc0, // movq xmm0,rax
				0xbf, 1, 0, 0, 0, 0xbe, 2, 0, 0, 0, 0xba, 3, 0, 0, 0, // rdi,rsi,rdx
				0xb9, 4, 0, 0, 0, 0x41, 0xb8, 5, 0, 0, 0, 0x41, 0xb9, 6, 0, 0, 0, // rcx,r8,r9
				0xb8, 1, 0, 0, 0, // eax = one SSE argument
				0x41, 0xff, 0xd3, // call r11
				0x48, 0x83, 0xc4, 0x18, 0xc3, // add rsp,24; ret
			}
			stub, err := execution.NewCode(code, execution.CodeOptions{ABI: abi.C, Signature: wordSignature(1), Foreign: true, StackBytes: 24}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer stub.Close()
			stubAddr, err := stub.EntryAddress()
			if err != nil {
				t.Fatal(err)
			}
			var rollback func(uintptr) int64
			purego.RegisterFunc(&rollback, stubAddr)
			if got := rollback(addr); got != 33 {
				t.Fatalf("native rollback = %d, want 33", got)
			}
			runtime.KeepAlive(p)
		})
	}
}
