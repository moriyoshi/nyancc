package nyancc

import (
	"encoding/binary"
	"fmt"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/moriyoshi/nyanjit/backend/op"
	"github.com/moriyoshi/nyanjit/backend/target/amd64"
	"github.com/moriyoshi/nyanjit/backend/target/arm64"
)

// encodeFreestandingEntry initializes TLS before calling the C entry point.
func encodeFreestandingEntry(arch string, startupSymbol string, start string, tlsInit string, receivesArgs, returnsStatus bool) (objectFunction, error) {
	fn := objectFunction{name: startupSymbol}
	switch arch {
	case "amd64":
		const rsp, rax, rdi, rsi, r11, r12 = 4, 0, 7, 6, 11, 12
		a := amd64.NewByteAssembler(abi.StackPlatform, 0)
		a.Move(r12, rsp) // Callee-saved original Linux entry stack.
		a.Move(rdi, r12)
		a.BinaryImmediate(op.OpAnd, 64, rsp, rsp, ^uint64(15))
		a.Symbol(r11, tlsInit)
		a.Load64(r11, r11)
		a.CallC()
		a.Constant(rdi, 127)
		// Test the C int result, whose upper 32 bits need not be defined.
		a.Shift(op.OpShiftLeft, 64, rax, rax, 32)
		a.CompareImmediate(rax, 0)
		branch := a.AssembledSize()
		a.SetPC(branch)
		a.JumpIf(op.BranchNotEqual, branch) // Patched to the exit path.
		if receivesArgs {
			a.Load64(rdi, r12)
			a.BinaryImmediate(op.OpAdd, 64, rsi, r12, 8)
		}
		a.Symbol(r11, start)
		a.Load64(r11, r11)
		a.CallC()
		if returnsStatus {
			a.Move(rdi, rax)
		} else {
			a.Constant(rdi, 0)
		}
		exit := a.AssembledSize()
		a.Constant(rax, 231) // exit_group
		a.Syscall()
		if err := a.Err(); err != nil {
			return objectFunction{}, fmt.Errorf("emit AMD64 freestanding entry: %w", err)
		}
		fn.code = append(append([]byte(nil), a.Bytes()...), 0x0f, 0x0b) // ud2
		binary.LittleEndian.PutUint32(fn.code[branch+2:], uint32(exit-branch-6))
		fn.relocs = a.Relocations()
	case "arm64":
		a := arm64.NewByteAssembler(abi.StackPlatform, 0)
		a.BinaryImmediateNoFlags(op.OpAdd, 64, 19, 31, 0) // preserve initial SP in x19
		a.Move(0, 19)
		a.Symbol(16, tlsInit)
		a.LoadOffset(16, 16, 0)
		a.CallC()
		a.Move(17, 0)
		a.Constant(0, 127)
		branch := a.AssembledSize()
		a.SetPC(branch)
		a.BranchZero(17, 32, true, branch, false) // Patched to the exit path.
		if receivesArgs {
			a.LoadOffset(0, 19, 0)
			a.BinaryImmediateNoFlags(op.OpAdd, 64, 1, 19, 8)
		}
		a.Symbol(16, start)
		a.LoadOffset(16, 16, 0)
		a.CallC()
		if !returnsStatus {
			a.Constant(0, 0)
		}
		exit := a.AssembledSize()
		a.Constant(8, 94) // exit_group
		a.Syscall()
		if err := a.Err(); err != nil {
			return objectFunction{}, fmt.Errorf("emit ARM64 freestanding entry: %w", err)
		}
		fn.code = binary.LittleEndian.AppendUint32(append([]byte(nil), a.Bytes()...), 0xd4200000) // brk #0
		instruction := binary.LittleEndian.Uint32(fn.code[branch:])
		binary.LittleEndian.PutUint32(fn.code[branch:], instruction|uint32((exit-branch)/4)<<5)
		fn.relocs = a.Relocations()
	case "386":
		// The initial stack holds argc, argv[0..], NULL, environment, then the
		// auxiliary vector. The thread pointer is set up first (zero when the
		// program has no thread-local storage), then start is called.
		code := []byte{
			0x31, 0xed, // xor ebp, ebp
			0x89, 0xe6, // mov esi, esp        the initial stack (callee-saved)
			0x83, 0xe4, 0xf0, // and esp, -16
			0x83, 0xec, 0x0c, // sub esp, 12
			0x56,             // push esi
			0xb9, 0, 0, 0, 0, // mov ecx, &tlsInit slot (R_386_32)
		}
		initOffset := len(code) - 4 - 1
		code = append(code,
			0x8b, 0x09, // mov ecx, [ecx]
			0xff, 0xd1, // call ecx
			0x83, 0xc4, 0x10, // add esp, 16
			0x85, 0xc0, // test eax, eax
			0x74, 12, // jz ok
			0xbb, 127, 0, 0, 0, // mov ebx, 127
			0xb8, 0xfc, 0, 0, 0, // mov eax, 252 (exit_group)
			0xcd, 0x80, // int 0x80
		)
		if receivesArgs {
			code = append(code,
				0x8b, 0x0e, // mov ecx, [esi]      argc
				0x8d, 0x56, 0x04, // lea edx, [esi+4]  argv
				0x83, 0xec, 0x08, // sub esp, 8
				0x52, // push edx
				0x51, // push ecx
			)
		}
		code = append(code, 0xb9, 0, 0, 0, 0) // mov ecx, &start slot (R_386_32)
		offset := len(code) - 4 - 1
		code = append(code,
			0x8b, 0x09, // mov ecx, [ecx]
			0xff, 0xd1, // call ecx
		)
		if returnsStatus {
			code = append(code, 0x89, 0xc3) // mov ebx, eax
		} else {
			code = append(code, 0x31, 0xdb) // xor ebx, ebx
		}
		code = append(code,
			0xb8, 0xfc, 0, 0, 0, // mov eax, 252 (exit_group)
			0xcd, 0x80, // int 0x80
			0x0f, 0x0b, // ud2
		)
		fn.code = code
		fn.relocs = []machine.Relocation{
			{Symbol: tlsInit, Offset: initOffset, Encoding: machine.Reloc386Immediate},
			{Symbol: start, Offset: offset, Encoding: machine.Reloc386Immediate},
		}
	default:
		return objectFunction{}, fmt.Errorf("unsupported freestanding entry architecture %q", arch)
	}
	fn.frame = endOfStackFrame(arch, len(fn.code))
	return fn, nil
}
