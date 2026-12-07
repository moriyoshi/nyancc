package nyancc

import (
	"encoding/binary"

	"github.com/moriyoshi/nyanjit/backend"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/moriyoshi/nyanjit/backend/op"
	"github.com/moriyoshi/nyanjit/backend/target/arm64"
	"github.com/moriyoshi/nyanjit/compile"
)

// variadicEntryARM64 saves the incoming AAPCS64 scalar argument registers and
// original SP, then calls the body through its stable, pinned address slot.
func variadicEntryARM64(bodySlot uintptr, result abiRecordReturn) (code []byte, stackBytes int, err error) {
	code, stackBytes, _, _, err = assembleCEntryARM64(result, func(a *arm64.ByteAssembler) { a.Constant(16, uint64(bodySlot)) })
	return
}

func encodeELFCEntryARM64(body string, result abiRecordReturn) ([]byte, []machine.Relocation, []compile.FrameRow, error) {
	code, _, relocs, rows, err := assembleCEntryARM64(result, func(a *arm64.ByteAssembler) { a.Symbol(16, body) })
	return code, relocs, rows, err
}

func assembleCEntryARM64(result abiRecordReturn, emitBodySlot func(*arm64.ByteAssembler)) (code []byte, stackBytes int, relocations []machine.Relocation, rows []compile.FrameRow, err error) {
	// The register capture starts at SP and the AAPCS64 frame record
	// (previous FP, LR) follows it.
	frameRecord := vaCaptureSize
	if result.gp != 0 || result.fp != 0 {
		frameRecord += abiResultSize
	}
	frame := frameRecord + 16
	// The general-purpose assembler API excludes SP as an arithmetic
	// destination. Encode the two fixed SP adjustments directly.
	code = binary.LittleEndian.AppendUint32(nil, 0xd10003ff|uint32(frame)<<10) // sub sp, sp, #frame
	a := arm64.NewByteAssembler(abi.StackPlatform, 0)
	var vectorOps []arm64VectorOp
	a.StoreOffset(31, 29, uint64(frameRecord))
	a.StoreOffset(31, 30, uint64(frameRecord+8))
	saved := len(code) + a.AssembledSize()
	a.BinaryImmediateNoFlags(op.OpAdd, 64, 29, 31, uint64(frameRecord))
	for i := 0; i < 8; i++ {
		a.StoreOffset(31, backend.Register(i), uint64(vaCaptureGP+i*8))
		arm64VectorStore(a, &vectorOps, 31, i, vaCaptureFP+i*16)
	}
	a.BinaryImmediateNoFlags(op.OpAdd, 64, 9, 31, uint64(frame))
	a.StoreOffset(31, 9, vaCaptureStack)
	if result.memory {
		a.StoreOffset(31, 8, vaCaptureReturn)
	} else if result.gp != 0 || result.fp != 0 {
		a.BinaryImmediateNoFlags(op.OpAdd, 64, 9, 31, vaCaptureSize)
		a.StoreOffset(31, 9, vaCaptureReturn)
	}
	a.BinaryImmediateNoFlags(op.OpAdd, 64, 0, 31, 0)
	emitBodySlot(a)
	a.LoadOffset(16, 16, 0)
	a.CallC()
	for i := 0; i < result.gp; i++ {
		a.LoadOffset(backend.Register(i), 31, uint64(vaCaptureSize+abiResultGP+i*8))
	}
	for i := 0; i < result.fp; i++ {
		arm64VectorLoad(a, &vectorOps, i, 31, vaCaptureSize+abiResultFP+i*16)
	}
	a.LoadOffset(30, 31, uint64(frameRecord+8))
	a.LoadOffset(29, 31, uint64(frameRecord))
	if err := a.Err(); err != nil {
		return nil, 0, nil, nil, err
	}
	assembled := a.Bytes()
	patchARM64VectorOps(assembled, vectorOps)
	code = append(code, assembled...)
	code = binary.LittleEndian.AppendUint32(code, 0x910003ff|uint32(frame)<<10) // add sp, sp, #frame
	released := len(code)
	code = binary.LittleEndian.AppendUint32(code, 0xd65f03c0) // ret
	// The frame record is the pair of the previous FP and LR at the top of
	// the frame; X29 is set after both are stored.
	var trace frameTrace
	trace.at(0, arm64FrameRow(0))
	trace.at(4, arm64FrameRow(frame))
	trace.at(saved, arm64FrameRow(frame, compile.FrameSave{Register: 29, Offset: -16}, compile.FrameSave{Register: 30, Offset: -8}))
	trace.at(released, arm64FrameRow(0))
	rows = trace.rows
	relocations = append([]machine.Relocation(nil), a.Relocations()...)
	for i := range relocations {
		relocations[i].Offset += 4 // SP adjustment precedes the assembler output.
	}
	return code, frame, relocations, rows, nil
}

// The backend's vector offset operations transfer 64 bits. ABI slots hold
// 128-bit registers, so replace those instructions with Q-register transfers.
type arm64VectorOp struct {
	pos, reg, base, offset int
	load                   bool
}

func arm64VectorStore(a *arm64.ByteAssembler, ops *[]arm64VectorOp, base, reg, offset int) {
	*ops = append(*ops, arm64VectorOp{pos: a.AssembledSize(), reg: reg, base: base, offset: offset})
	a.StoreOffset(backend.Register(base), backend.VectorRegister(uint8(reg)), uint64(offset))
}
func arm64VectorLoad(a *arm64.ByteAssembler, ops *[]arm64VectorOp, reg, base, offset int) {
	*ops = append(*ops, arm64VectorOp{pos: a.AssembledSize(), reg: reg, base: base, offset: offset, load: true})
	a.LoadOffset(backend.VectorRegister(uint8(reg)), backend.Register(base), uint64(offset))
}
func patchARM64VectorOps(code []byte, ops []arm64VectorOp) {
	for _, v := range ops {
		word := uint32(0x3d800000) // str q, [base, #offset]
		if v.load {
			word = 0x3dc00000
		}
		word |= uint32(v.offset/16)<<10 | uint32(v.base)<<5 | uint32(v.reg)
		binary.LittleEndian.PutUint32(code[v.pos:], word)
	}
}
