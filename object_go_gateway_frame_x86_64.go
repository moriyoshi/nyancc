package nyancc

import (
	"fmt"
	"slices"

	"github.com/moriyoshi/nyanjit/backend"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/moriyoshi/nyanjit/backend/op"
	"github.com/moriyoshi/nyanjit/backend/target/amd64"
)

// encodeGoFrameGatewayAMD64 transfers Go ABI values through a C-layout
// buffer. The worker takes a pointer to that buffer and handles the C ABI.
func encodeGoFrameGatewayAMD64(plan goFrameGatewayPlan, worker string) ([]byte, []machine.Relocation, error) {
	const rsp backend.Register = 4
	const scratch backend.Register = 2 // RDX is not a Go argument or result register.
	const oldSP backend.Register = 12  // preserved by the C worker
	const pointer backend.Register = 7
	const source backend.Register = 6
	const count backend.Register = 1
	const callTarget backend.Register = 11
	const maxDisp = 1<<31 - 1
	alignment := plan.frameAlign
	if alignment < 16 {
		alignment = 16
	}
	if alignment > 64 || alignment&(alignment-1) != 0 || plan.frameSize < 0 || plan.frameSize > maxDisp-80 {
		return nil, nil, fmt.Errorf("invalid AMD64 gateway frame size or alignment")
	}
	// The saved entry SP follows the buffer. Aligning down leaves enough room
	// for both the buffer and the saved pointer regardless of entry alignment.
	savedSP := (plan.frameSize + 7) &^ 7
	allocation := savedSP + 8 + alignment - 1
	a := amd64.NewByteAssembler(abi.StackPlatform, 0)
	type insertion struct {
		offset int
		code   []byte
	}
	var insertions []insertion
	a.Move(oldSP, rsp)
	if pages := allocation / amd64AdapterStackLimit; pages != 0 {
		a.Constant(scratch, uint64(pages))
		// SUB RSP,4096; TEST byte ptr [RSP],0; DEC RDX; JNZ loop.
		// Only RDX is clobbered, so all incoming Go registers remain live.
		insertions = append(insertions, insertion{a.AssembledSize(), []byte{0x48, 0x81, 0xec, 0x00, 0x10, 0x00, 0x00, 0xf6, 0x04, 0x24, 0x00, 0x48, 0xff, 0xca, 0x75, 0xf0}})
	}
	a.FrameEnter(allocation % amd64AdapterStackLimit)
	// Probe the remainder before rounding down: together they can span a page.
	a.Store8(rsp, scratch)
	a.BinaryImmediate(op.OpAnd, 64, rsp, rsp, uint64(-int64(alignment)))
	// Alignment can cross a page boundary after the final probe.
	a.Store8(rsp, scratch)
	a.StoreOffset(rsp, oldSP, uint64(savedSP))

	// The copy instructions clobber RSI, RDI, and RCX, which are Go argument
	// registers. Save all register arguments before copying stack arguments.
	for _, move := range plan.args {
		if move.stack < 0 {
			if err := storeGoFrameValue(a, rsp, move.reg, move.frame, move.size); err != nil {
				return nil, nil, err
			}
		}
	}
	copyStack := func(move goFrameGatewayMove, toFrame bool) {
		if toFrame {
			a.BinaryImmediate(op.OpAdd, 64, pointer, rsp, uint64(move.frame))
			a.BinaryImmediate(op.OpAdd, 64, source, oldSP, uint64(move.stack+8))
		} else {
			a.BinaryImmediate(op.OpAdd, 64, pointer, oldSP, uint64(move.stack+8))
			a.BinaryImmediate(op.OpAdd, 64, source, rsp, uint64(move.frame))
		}
		a.Constant(count, uint64(move.size))
		// The SysV and Go ABIs require the direction flag to be clear.
		insertions = append(insertions, insertion{a.AssembledSize(), []byte{0xf3, 0xa4}}) // REP MOVSB
	}
	for _, move := range plan.args {
		if move.stack >= 0 {
			copyStack(move, true)
		}
	}
	a.Move(pointer, rsp)
	a.Symbol(callTarget, worker)
	a.Load64(callTarget, callTarget)
	a.CallCInstruction(machine.Instruction{})
	a.LoadOffset(oldSP, rsp, uint64(savedSP))
	for _, move := range plan.results {
		if move.stack >= 0 {
			copyStack(move, false)
		}
	}
	for _, move := range plan.results {
		if move.stack < 0 {
			if err := loadGoFrameValue(a, move.reg, rsp, move.frame, move.size); err != nil {
				return nil, nil, err
			}
		}
	}
	// C may clobber X15, which Go ABIInternal requires to be zero.
	if err := a.Vector(machine.Instruction{Op: machine.OpVector, Arithmetic: op.OpVZero, A: backend.VectorRegister(15)}); err != nil {
		return nil, nil, err
	}
	a.Move(rsp, oldSP)
	a.Ret()
	if err := a.Err(); err != nil {
		return nil, nil, err
	}
	assembled := a.Bytes()
	originalRelocations := a.Relocations()
	relocations := slices.Clone(originalRelocations)
	var code []byte
	start := 0
	for _, ins := range insertions {
		code = append(code, assembled[start:ins.offset]...)
		code = append(code, ins.code...)
		start = ins.offset
		for j, reloc := range originalRelocations {
			if reloc.Offset >= ins.offset {
				relocations[j].Offset += len(ins.code)
			}
		}
	}
	code = append(code, assembled[start:]...)
	return code, relocations, nil
}
