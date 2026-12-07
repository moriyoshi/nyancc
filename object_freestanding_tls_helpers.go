package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
)

// freestandingTLSHelpers supplies the system interfaces needed before libc exists.
func freestandingTLSHelpers(target compile.Target) ([]objectFunction, error) {
	var mmap uintptr
	var setCode []byte
	switch target.Architecture() {
	case "386":
		return freestandingTLSHelpers386(), nil
	case "amd64":
		mmap = 9
		// mov rsi,rdi; mov edi,ARCH_SET_FS; mov eax,arch_prctl; syscall; ret
		setCode = []byte{0x48, 0x89, 0xfe, 0xbf, 0x02, 0x10, 0, 0, 0xb8, 0x9e, 0, 0, 0, 0x0f, 0x05, 0xc3}
	case "arm64":
		mmap = 222
		// msr tpidr_el0,x0; mov w0,#0; ret
		setCode = []byte{0x40, 0xd0, 0x1b, 0xd5, 0x00, 0x00, 0x80, 0x52, 0xc0, 0x03, 0x5f, 0xd6}
	default:
		return nil, fmt.Errorf("freestanding TLS is unavailable on %s", target.Architecture())
	}
	b := nyanjit.NewBuilder()
	length := b.ParamBits(64)
	zero := b.ConstBits(64, 0)
	const protReadWrite = 3
	const mapPrivateAnonymous = 0x22
	base := b.Syscall(b.ConstBits(64, uint64(mmap)), zero, length, b.ConstBits(64, uint64(protReadWrite)),
		b.ConstBits(64, mapPrivateAnonymous), b.ConstBits(64, ^uint64(0)), zero)
	failure, success := b.NewLabel(), b.NewLabel()
	b.Branch(b.Compare(base, ir.BranchAboveEqual, b.ConstBits(64, ^uint64(4094))), failure)
	b.Jump(success)
	b.Bind(success)
	b.Return(base)
	b.Bind(failure)
	b.Return(zero)
	program, err := b.Finish()
	if err != nil {
		return nil, fmt.Errorf("build freestanding TLS map helper: %w", err)
	}
	config := compile.Func{ABI: abi.C, Context: compile.ContextExternal, Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 4096}}
	stub, err := compileIntTemplate(target, loweredIntFunction{program: program}, config, freestandingTLSMapSymbol)
	if err != nil {
		return nil, fmt.Errorf("encode freestanding TLS map helper: %w", err)
	}
	return []objectFunction{{name: stub.name, internal: true, template: stub.template}, {name: freestandingTLSSetSymbol, internal: true, code: setCode, frame: leafFrame(target.Architecture(), len(setCode))}}, nil
}

// freestandingTLSHelpers386 are the two helpers in machine code: map(bytes)
// returns zeroed memory from mmap2 (or zero), and set(tp) makes tp the base
// of %gs with set_thread_area, returning zero on success. Both are cdecl and
// keep EBX, ESI, EDI and EBP.
func freestandingTLSHelpers386() []objectFunction {
	m := newHand386()
	for _, r := range []struct {
		push  byte
		dwarf uint16
	}{{0x53, 3}, {0x56, 6}, {0x57, 7}, {0x55, 5}} {
		m.emit(r.push)
		m.save(r.dwarf)
	}
	m.emit(0x8b, 0x4c, 0x24, 0x14)       // mov ecx, [esp+20]: bytes
	m.emit(0x31, 0xdb)                   // xor ebx, ebx
	m.emit(0xba, 3, 0, 0, 0)             // mov edx, PROT_READ|PROT_WRITE
	m.emit(0xbe, 0x22, 0, 0, 0)          // mov esi, MAP_PRIVATE|MAP_ANONYMOUS
	m.emit(0xbf, 0xff, 0xff, 0xff, 0xff) // mov edi, -1
	m.emit(0x31, 0xed)                   // xor ebp, ebp
	m.emit(0xb8, 192, 0, 0, 0)           // mov eax, mmap2
	m.emit(0xcd, 0x80)                   // int 0x80
	m.emit(0x3d, 0x01, 0xf0, 0xff, 0xff) // cmp eax, -4095
	m.emit(0x72, 2)                      // jb done
	m.emit(0x31, 0xc0)                   // xor eax, eax
	for _, r := range []struct {
		pop   byte
		dwarf uint16
	}{{0x5d, 5}, {0x5f, 7}, {0x5e, 6}, {0x5b, 3}} {
		m.emit(r.pop)
		m.restore(r.dwarf)
	}
	m.emit(0xc3)

	s := newHand386()
	s.emit(0x53) // push ebx
	s.save(3)
	s.emit(0x83, 0xec, 16) // sub esp, 16: struct user_desc
	s.move(16)
	s.emit(0xc7, 0x04, 0x24, 0xff, 0xff, 0xff, 0xff)       // entry_number = -1
	s.emit(0x8b, 0x44, 0x24, 24)                           // mov eax, [esp+24]: tp
	s.emit(0x89, 0x44, 0x24, 0x04)                         // base_addr = tp
	s.emit(0xc7, 0x44, 0x24, 0x08, 0xff, 0xff, 0x0f, 0x00) // limit = 0xfffff
	s.emit(0xc7, 0x44, 0x24, 0x0c, 0x51, 0, 0, 0)          // 32-bit, limit in pages, useable
	s.emit(0x89, 0xe3)                                     // mov ebx, esp
	s.emit(0xb8, 243, 0, 0, 0)                             // mov eax, set_thread_area
	s.emit(0xcd, 0x80)                                     // int 0x80
	s.emit(0x85, 0xc0)                                     // test eax, eax
	s.emit(0x75, 14)                                       // jnz done
	s.emit(0x8b, 0x04, 0x24)                               // mov eax, [esp]: the entry the kernel chose
	s.emit(0x8d, 0x04, 0xc5, 3, 0, 0, 0)                   // lea eax, [eax*8+3]: its selector
	s.emit(0x8e, 0xe8)                                     // mov gs, ax
	s.emit(0x31, 0xc0)                                     // xor eax, eax
	s.emit(0x83, 0xc4, 16)                                 // done: add esp, 16
	s.move(-16)
	s.emit(0x5b) // pop ebx
	s.restore(3)
	s.emit(0xc3)
	return []objectFunction{
		{name: freestandingTLSMapSymbol, internal: true, code: m.code, frame: m.frame()},
		{name: freestandingTLSSetSymbol, internal: true, code: s.code, frame: s.frame()},
	}
}
