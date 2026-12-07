package nyancc

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/moriyoshi/nyanjit/backend"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/op"
	"github.com/moriyoshi/nyanjit/backend/target/arm64"
	"github.com/moriyoshi/nyanjit/compile"
)

const arm64MaxOutboundStackWords = (math.MaxInt - vaCaptureSize) / 8

// outboundARM64Frame requires stack to be within arm64MaxOutboundStackWords.
func outboundARM64Frame(stack int) int {
	return (stack*8+15)&^15 + 16
}

// outboundCallARM64 emits a C ABI adapter taking the callee in X0 and the
// packed argument block in X1. Outgoing stack arguments begin at SP.
func outboundCallARM64(gp, fp, stack int, result abiRecordReturn) ([]byte, int, error) {
	code, frame, _, err := outboundCallARM64Frame(gp, fp, stack, result)
	return code, frame, err
}

// outboundCallARM64Frame is outboundCallARM64 with the call frame table of
// the adapter. A frame of 4096 bytes or more is allocated page by page in a
// loop whose stack pointer no CFA offset describes: it has no table.
func outboundCallARM64Frame(gp, fp, stack int, result abiRecordReturn) ([]byte, int, objectFrame, error) {
	if gp < 0 || gp > 8 || fp < 0 || fp > 8 || stack < 0 {
		return nil, 0, objectFrame{}, fmt.Errorf("invalid ARM64 outbound argument counts: gp=%d fp=%d stack=%d", gp, fp, stack)
	}
	// The packed block and aligned frame must both be representable as ints.
	if stack > arm64MaxOutboundStackWords {
		return nil, 0, objectFrame{}, fmt.Errorf("ARM64 outbound stack argument count %d exceeds addressable frame", stack)
	}
	stackArea := (stack*8 + 15) &^ 15
	frame := outboundARM64Frame(stack)
	var code []byte
	a := arm64.NewByteAssembler(abi.StackPlatform, 0)
	var vectorOps []arm64VectorOp
	flush := func() error {
		if err := a.Err(); err != nil {
			return fmt.Errorf("emit ARM64 outbound call: %w", err)
		}
		assembled := a.Bytes()
		patchARM64VectorOps(assembled, vectorOps)
		code = append(code, assembled...)
		a = arm64.NewByteAssembler(abi.StackPlatform, 0)
		vectorOps = nil
		return nil
	}
	emit := func(words ...uint32) {
		for _, word := range words {
			code = binary.LittleEndian.AppendUint32(code, word)
		}
	}

	// Keep the return address and optional result pointer above the outgoing
	// arguments, so neither depends on the size of the argument area.
	emit(0xd10043ff) // sub sp, sp, #16
	var trace frameTrace
	trace.at(0, arm64FrameRow(0))
	trace.at(len(code), arm64FrameRow(16))
	a.StoreOffset(31, 30, 0)
	trace.at(len(code)+a.AssembledSize(), arm64FrameRow(16, compile.FrameSave{Register: 30, Offset: -16}))
	if !result.memory && (result.gp != 0 || result.fp != 0) {
		a.LoadOffset(10, 1, vaCaptureReturn)
		a.StoreOffset(31, 10, 8)
	}
	pages, remainder := stackArea/4096, stackArea%4096
	if pages != 0 {
		a.Constant(17, uint64(pages))
		if err := flush(); err != nil {
			return nil, 0, objectFrame{}, err
		}
		// Probe every page before allocating the next one.
		emit(0xd14007ff, 0xf90003ff, 0xf1000631, 0x54ffffa1) // sub sp, #4096; str xzr, [sp]; subs x17, #1; b.ne
	}
	if remainder != 0 {
		if err := flush(); err != nil {
			return nil, 0, objectFrame{}, err
		}
		emit(0xd10003ff|uint32(remainder)<<10, 0xf90003ff)
		trace.at(len(code)-4, arm64FrameRow(16+remainder, compile.FrameSave{Register: 30, Offset: -16}))
	}
	a.Move(16, 0) // CallC uses X16.
	a.Move(9, 1)  // Keep the packed block address while loading X0-X7.
	if result.memory {
		a.LoadOffset(8, 9, vaCaptureReturn)
	}
	if stack != 0 {
		a.BinaryImmediateNoFlags(op.OpAdd, 64, 10, 9, vaCaptureSize)
		a.BinaryImmediateNoFlags(op.OpAdd, 64, 11, 31, 0)
		a.Constant(12, uint64(stack))
		if err := flush(); err != nil {
			return nil, 0, objectFrame{}, err
		}
		// ldr x13, [x10], #8; str x13, [x11], #8;
		// subs x12, x12, #1; b.ne loop
		emit(0xf840854d, 0xf800856d, 0xf100058c, 0x54ffffa1)
	}
	for i := 0; i < fp; i++ {
		arm64VectorLoad(a, &vectorOps, i, 9, vaCaptureFP+i*16)
	}
	for i := 0; i < gp; i++ {
		a.LoadOffset(backend.Register(i), 9, uint64(vaCaptureGP+i*8))
	}
	a.CallC()
	// Undo the allocation using scratch registers, preserving all result
	// registers until the record has been saved.
	if pages != 0 {
		a.Constant(9, uint64(pages))
		if err := flush(); err != nil {
			return nil, 0, objectFrame{}, err
		}
		emit(0x914007ff, 0xf1000529, 0x54ffffc1) // add sp, #4096; subs x9, #1; b.ne
	}
	if remainder != 0 {
		if err := flush(); err != nil {
			return nil, 0, objectFrame{}, err
		}
		emit(0x910003ff | uint32(remainder)<<10)
		trace.at(len(code), arm64FrameRow(16, compile.FrameSave{Register: 30, Offset: -16}))
	}
	if !result.memory && (result.gp != 0 || result.fp != 0) {
		a.LoadOffset(9, 31, 8)
		for i := 0; i < result.gp; i++ {
			a.StoreOffset(9, backend.Register(i), uint64(abiResultGP+i*8))
		}
		for i := 0; i < result.fp; i++ {
			arm64VectorStore(a, &vectorOps, 9, i, abiResultFP+i*16)
		}
	}
	a.LoadOffset(30, 31, 0)
	if err := flush(); err != nil {
		return nil, 0, objectFrame{}, err
	}
	emit(0x910043ff, 0xd65f03c0) // add sp, sp, #16; ret
	if pages != 0 {
		return code, frame, objectFrame{reason: "outbound call adapter with a stack argument area of 4096 bytes or more"}, nil
	}
	trace.at(len(code)-4, arm64FrameRow(0))
	return code, frame, handFrame("arm64", len(code), trace.rows...), nil
}
