package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit/backend"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/moriyoshi/nyanjit/backend/op"
	"github.com/moriyoshi/nyanjit/backend/target/amd64"
)

const amd64AdapterStackLimit = 4096
const amd64MaxOutboundStackWords = (1<<20 - 8) / 8

func outboundAMD64Frame(stack, stackAlign int, result abiRecordReturn) (bytes, padding int) {
	// Entry RSP is 8 modulo 16. Reserve eight bytes for a register
	// result pointer when the adapter needs to save one across the call.
	if stackAlign > 16 {
		return stack*8 + 16, stackAlign - 1
	}
	bytes = stack/2*16 + 8
	if result.gp != 0 || result.fp != 0 || result.x87 {
		bytes = (stack*8+8)/16*16 + 8
	}
	return bytes, 0
}

// outboundCallAMD64 builds a SysV C ABI adapter taking a target pointer and a
// pointer to packed argument slots. It leaves the target's return registers intact.
func outboundCallAMD64(gp, fp, stack, stackAlign int, result abiRecordReturn) ([]byte, int, error) {
	code, frame, _, err := outboundCallAMD64Frame(gp, fp, stack, stackAlign, result)
	return code, frame, err
}

// outboundCallAMD64Frame is outboundCallAMD64 with the call frame table of
// the adapter. A dynamically aligned frame (stackAlign above 16) keeps the
// caller's stack pointer in the frame, which no CFA offset describes: it has
// no table.
func outboundCallAMD64Frame(gp, fp, stack, stackAlign int, result abiRecordReturn) ([]byte, int, objectFrame, error) {
	if gp < 0 || gp > 6 || fp < 0 || fp > 8 || stack < 0 || stack > amd64MaxOutboundStackWords {
		return nil, 0, objectFrame{}, fmt.Errorf("invalid AMD64 outbound argument counts: gp=%d fp=%d stack=%d", gp, fp, stack)
	}
	if stackAlign != 0 && (stackAlign < 1 || stackAlign > 64 || stackAlign&(stackAlign-1) != 0) {
		return nil, 0, objectFrame{}, fmt.Errorf("invalid AMD64 outbound stack alignment %d", stackAlign)
	}
	if result.gp < 0 || result.gp > 2 || result.fp < 0 || result.fp > 2 || (result.memory && (result.gp != 0 || result.fp != 0 || result.x87)) {
		return nil, 0, objectFrame{}, fmt.Errorf("invalid AMD64 aggregate return")
	}
	if result.x87 && (result.memory || result.gp != 0 || result.fp != 0) {
		return nil, 0, objectFrame{}, fmt.Errorf("invalid AMD64 x87 return")
	}
	if result.x87Complex && !result.x87 {
		return nil, 0, objectFrame{}, fmt.Errorf("invalid AMD64 complex x87 return")
	}
	frame, padding := outboundAMD64Frame(stack, stackAlign, result)
	if frame > 1<<20 {
		return nil, 0, objectFrame{}, fmt.Errorf("AMD64 outbound frame exceeds encodable size")
	}
	dynamic := padding != 0
	const rsp backend.Register = 4
	const rax backend.Register = 0
	const rcx backend.Register = 1
	const rdi backend.Register = 7
	const rsi backend.Register = 6
	const r10 backend.Register = 10
	const r11 backend.Register = 11

	a := amd64.NewByteAssembler(abi.StackPlatform, 0)
	var trace frameTrace
	trace.at(0, amd64FrameRow(0))
	pushed := 0
	if dynamic {
		a.Move(r10, rsp)
	}
	// Touch each intervening page before allocating a large platform stack
	// frame, so an argument area cannot jump over the stack guard page.
	remaining := frame
	if remaining > amd64AdapterStackLimit {
		a.Constant(rax, 0)
		for remaining > amd64AdapterStackLimit {
			a.FrameEnter(amd64AdapterStackLimit)
			pushed += amd64AdapterStackLimit
			trace.at(a.AssembledSize(), amd64FrameRow(pushed))
			a.Store8(rsp, rax)
			remaining -= amd64AdapterStackLimit
		}
	}
	a.FrameEnter(remaining)
	trace.at(a.AssembledSize(), amd64FrameRow(pushed+remaining))
	if frame+padding > amd64AdapterStackLimit {
		a.Constant(rax, 0)
		a.Store8(rsp, rax)
	}
	if dynamic {
		a.BinaryImmediate(op.OpAnd, 64, rsp, rsp, uint64(-int64(stackAlign)))
		if frame+padding > amd64AdapterStackLimit {
			a.Store8(rsp, rax)
		}
		a.StoreOffset(rsp, r10, uint64(stack*8+8))
	}
	a.Move(r11, rdi)
	a.Move(r10, rsi)
	if result.gp != 0 || result.fp != 0 || result.x87 {
		a.LoadOffset(rax, r10, vaCaptureReturn)
		a.StoreOffset(rsp, rax, uint64(stack*8))
	}
	// SysV requires the direction flag to be clear at function boundaries.
	// Copying large stack arguments with REP MOVSQ keeps adapter code size
	// bounded; argument registers are loaded only after this clobbers them.
	copyOffset := -1
	if stack > 0 {
		a.Move(rdi, rsp)
		a.BinaryImmediate(op.OpAdd, 64, rsi, r10, vaCaptureSize)
		a.Constant(rcx, uint64(stack))
		copyOffset = a.AssembledSize()
	}
	for i := 0; i < fp; i++ {
		a.LoadOffset(backend.VectorRegister(uint8(i)), r10, uint64(vaCaptureFPAMD64+i*16))
	}
	regs := [...]backend.Register{7, 6, 2, 1, 8, 9}
	for i, reg := range regs[:gp] {
		a.LoadOffset(reg, r10, uint64(vaCaptureGP+i*8))
	}
	a.CallCInstruction(machine.Instruction{Imm: uint64(fp)})
	x87Offset := -1
	if result.gp != 0 || result.fp != 0 || result.x87 {
		a.LoadOffset(r10, rsp, uint64(stack*8))
		if result.x87 {
			x87Offset = a.AssembledSize()
		}
		for i, reg := range []backend.Register{0, 2}[:result.gp] {
			a.StoreOffset(r10, reg, uint64(abiResultGP+i*8))
		}
		for i := 0; i < result.fp; i++ {
			a.StoreOffset(r10, backend.VectorRegister(uint8(i)), uint64(abiResultFP+i*16))
		}
	}
	if dynamic {
		a.LoadOffset(rsp, rsp, uint64(stack*8+8))
	} else {
		a.FrameLeave(frame)
	}
	leave := a.AssembledSize()
	a.Ret()
	if err := a.Err(); err != nil {
		return nil, 0, objectFrame{}, fmt.Errorf("emit AMD64 outbound call: %w", err)
	}
	code := append([]byte(nil), a.Bytes()...)
	if copyOffset >= 0 {
		// REP MOVSQ, using RSI, RDI and RCX prepared above.
		code = append(code[:copyOffset], append([]byte{0xf3, 0x48, 0xa5}, code[copyOffset:]...)...)
		leave += 3
		if x87Offset >= copyOffset {
			x87Offset += 3
		}
	}
	if x87Offset >= 0 {
		// FSTPT m80real stores and pops ST(0), leaving padding untouched.
		insn := []byte{0x41, 0xdb, 0x7a, byte(abiResultFP)}
		if result.x87Complex {
			insn = append(insn, 0x41, 0xdb, 0x7a, byte(abiResultFP+16))
		}
		code = append(code[:x87Offset], append(insn, code[x87Offset:]...)...)
		leave += len(insn)
	}
	if dynamic {
		return code, frame + padding, objectFrame{reason: "outbound call adapter with a dynamically aligned frame"}, nil
	}
	trace.at(leave, amd64FrameRow(0))
	return code, frame + padding, handFrame("amd64", len(code), trace.rows...), nil
}
