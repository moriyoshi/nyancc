package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit/backend"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/moriyoshi/nyanjit/backend/target/amd64"
	"github.com/moriyoshi/nyanjit/compile"
)

// variadicEntryAMD64 captures the SysV argument registers before calling the
// private body. bodySlot remains live and pinned for the lifetime of the stub;
// dereferencing it at each call permits the body address to be installed later.
func variadicEntryAMD64(bodySlot uintptr, result abiRecordReturn) (code []byte, stackBytes int, err error) {
	code, stackBytes, _, _, err = assembleCEntryAMD64(result, func(a *amd64.ByteAssembler) { a.Constant(11, uint64(bodySlot)) })
	return
}

func assembleCEntryAMD64(result abiRecordReturn, emitBodySlot func(*amd64.ByteAssembler)) (code []byte, stackBytes int, relocations []machine.Relocation, rows []compile.FrameRow, err error) {
	// On entry RSP is 8 modulo 16. Include eight bytes of padding so RSP
	// is 16-byte aligned at the call and the capture starts at aligned RSP.
	frame := (vaCaptureSize+15)&^15 + 8
	if result.gp != 0 || result.fp != 0 || result.x87 {
		frame = (vaCaptureSize+abiResultSize+15)&^15 + 8
	}
	if result.gp < 0 || result.gp > 2 || result.fp < 0 || result.fp > 2 || (result.memory && (result.gp != 0 || result.fp != 0 || result.x87)) {
		return nil, 0, nil, nil, fmt.Errorf("invalid AMD64 aggregate return")
	}
	if result.x87 && (result.memory || result.gp != 0 || result.fp != 0) {
		return nil, 0, nil, nil, fmt.Errorf("invalid AMD64 x87 return")
	}
	if result.x87Complex && !result.x87 {
		return nil, 0, nil, nil, fmt.Errorf("invalid AMD64 complex x87 return")
	}
	const rsp backend.Register = 4
	const rax backend.Register = 0
	const rdi backend.Register = 7
	const r11 backend.Register = 11

	a := amd64.NewByteAssembler(abi.StackPlatform, 0)
	a.FrameEnter(frame)
	enter := a.AssembledSize()
	for i, reg := range [...]backend.Register{7, 6, 2, 1, 8, 9} {
		a.StoreOffset(rsp, reg, uint64(vaCaptureGP+i*8))
	}
	for i := 0; i < 8; i++ {
		if e := a.Vector(machine.Instruction{Op: machine.OpVectorSpill, A: backend.VectorRegister(uint8(i)), Slot: (vaCaptureFPAMD64 + i*16) / 8}); e != nil {
			return nil, 0, nil, nil, fmt.Errorf("emit AMD64 variadic FP capture: %w", e)
		}
	}
	// At the original entry RSP points to the return address.
	a.SlotAddress(rax, (frame+8)/8)
	a.StoreOffset(rsp, rax, vaCaptureStack)
	if result.memory {
		a.LoadOffset(rax, rsp, vaCaptureGP)
		a.StoreOffset(rsp, rax, vaCaptureReturn)
	} else if result.gp != 0 || result.fp != 0 || result.x87 {
		a.SlotAddress(rax, vaCaptureSize/8)
		a.StoreOffset(rsp, rax, vaCaptureReturn)
	}
	a.Move(rdi, rsp)
	emitBodySlot(a)
	a.Load64(r11, r11)
	a.CallC()
	if result.memory {
		a.LoadOffset(rax, rsp, vaCaptureReturn)
	} else {
		for i, reg := range []backend.Register{0, 2}[:result.gp] {
			a.LoadOffset(reg, rsp, uint64(vaCaptureSize+abiResultGP+i*8))
		}
		for i := 0; i < result.fp; i++ {
			a.LoadOffset(backend.VectorRegister(uint8(i)), rsp, uint64(vaCaptureSize+abiResultFP+i*16))
		}
	}
	// FLDT m80real loads the low 80 bits; the six padding bytes are ignored.
	x87Offset := -1
	if result.x87 {
		a.SlotAddress(rax, (vaCaptureSize+abiResultFP)/8)
		x87Offset = a.AssembledSize()
	}
	a.FrameLeave(frame)
	leave := a.AssembledSize()
	a.Ret()
	if e := a.Err(); e != nil {
		return nil, 0, nil, nil, fmt.Errorf("emit AMD64 variadic entry: %w", e)
	}
	code = append([]byte(nil), a.Bytes()...)
	if x87Offset >= 0 {
		insn := []byte{0xdb, 0x28}
		if result.x87Complex {
			insn = []byte{0xdb, 0x68, 0x10, 0xdb, 0x28}
		}
		code = append(code[:x87Offset], append(insn, code[x87Offset:]...)...)
		leave += len(insn)
	}
	var trace frameTrace
	trace.at(0, amd64FrameRow(0))
	trace.at(enter, amd64FrameRow(frame))
	trace.at(leave, amd64FrameRow(0))
	return code, frame, a.Relocations(), trace.rows, nil
}

// encodeELFCEntry emits the same C entry adapter as the JIT, with a symbolic
// reference to the body-address slot for the object writer to relocate.
func encodeELFCEntry(arch string, body string, result abiRecordReturn) ([]byte, []machine.Relocation, error) {
	code, relocs, _, err := encodeELFCEntryFrame(arch, body, result)
	return code, relocs, err
}

// encodeELFCEntryFrame is encodeELFCEntry with the call frame table of the entry.
func encodeELFCEntryFrame(arch string, body string, result abiRecordReturn) ([]byte, []machine.Relocation, objectFrame, error) {
	switch arch {
	case "amd64":
		code, _, relocs, rows, err := assembleCEntryAMD64(result, func(a *amd64.ByteAssembler) { a.Symbol(11, body) })
		return code, relocs, handFrame(arch, len(code), rows...), err
	case "arm64":
		code, relocs, rows, err := encodeELFCEntryARM64(body, result)
		return code, relocs, handFrame(arch, len(code), rows...), err
	default:
		return nil, nil, objectFrame{}, fmt.Errorf("unsupported C entry architecture %q", arch)
	}
}
