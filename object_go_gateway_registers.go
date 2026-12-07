package nyancc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"github.com/moriyoshi/nyanjit/backend"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/moriyoshi/nyanjit/backend/op"
	"github.com/moriyoshi/nyanjit/backend/target/amd64"
	"github.com/moriyoshi/nyanjit/backend/target/arm64"
	"github.com/nyanjit/nyancc/internal/frontend"
)

var errScalarGatewayFrame = errors.New("scalar gateway frame exceeds one stack page")

var goGatewayAMD64GP = [...]backend.Register{0, 3, 1, 7, 6, 8, 9, 10, 11}
var cGatewayAMD64GP = [...]backend.Register{7, 6, 2, 1, 8, 9}
var goGatewayARM64GP = [...]backend.Register{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}

type goGatewayArgument struct {
	typ          frontend.CType
	source       backend.Register // first Go register, when goStack is -1
	goStack      int              // byte offset in Go ABIInternal's stack arguments, or -1
	cStack       int              // byte offset in the platform ABI's stack arguments, or -1
	cIntegerSlot int              // integer argument register index, when cStack is -1
	cFloatSlot   int              // first FP argument register index, when cStack is -1
}

func supportedGoGatewayScalar(typ frontend.CType) bool {
	if typ.IsComplex() {
		return !typ.ComplexComponent().IsLongDouble()
	}
	size := typ.Size()
	return typ.IsScalar() && size > 0 && size <= 8 && size&(size-1) == 0
}

func encodeGoSystemStackGateway(arch string, fn *frontend.IntFunction, worker string) ([]byte, []machine.Relocation, error) {
	if !fn.Result.IsVoid() && !supportedGoGatewayScalar(fn.Result) {
		return nil, nil, fmt.Errorf("unsupported result type %s", fn.Result.Name)
	}
	types := make([]frontend.CType, len(fn.Params))
	for i, param := range fn.Params {
		if !supportedGoGatewayScalar(param.Typ) {
			return nil, nil, fmt.Errorf("unsupported parameter %d of type %s", i+1, param.Typ.Name)
		}
		types[i] = param.Typ.Unqualified()
	}
	cPlan, err := planCall(arch, fn.Result, types)
	if err != nil {
		return nil, nil, err
	}
	switch arch {
	case "amd64":
		args := planGoGatewayArguments(types, cPlan, goGatewayAMD64GP[:], 15, vaCaptureFPAMD64)
		return encodeGoGatewayAMD64(args, cPlan.registers, worker, fn.Result)
	case "arm64":
		args := planGoGatewayArguments(types, cPlan, goGatewayARM64GP[:], 16, vaCaptureFP)
		return encodeGoGatewayARM64(args, cPlan.registers, worker)
	default:
		return nil, nil, fmt.Errorf("unsupported Go ABI ELF architecture %s", arch)
	}
}

func planGoGatewayArguments(types []frontend.CType, cPlan abiCallPlan, goGP []backend.Register, goFPLimit, cFPOffset int) []goGatewayArgument {
	args := make([]goGatewayArgument, len(types))
	gp, fp, stack := 0, 0, 0
	for i, typ := range types {
		arg := goGatewayArgument{typ: typ, goStack: -1, cStack: -1}
		_, floatSlots := goGatewayFPParts(typ)
		switch {
		case floatSlots > 0 && fp+floatSlots <= goFPLimit:
			arg.source = backend.VectorRegister(uint8(fp))
			fp += floatSlots
		case floatSlots == 0 && gp < len(goGP):
			arg.source = goGP[gp]
			gp++
		default:
			// A complex value spills as a whole and leaves the remaining
			// FP registers available to later arguments.
			align := typ.Align()
			stack = (stack + align - 1) &^ (align - 1)
			arg.goStack = stack
			stack += typ.Size()
		}
		slot := cPlan.args[i].parts[0].packed
		if slot >= vaCaptureSize {
			arg.cStack = slot - vaCaptureSize
		} else if floatSlots > 0 {
			arg.cFloatSlot = (slot - cFPOffset) / 16
		} else {
			arg.cIntegerSlot = (slot - vaCaptureGP) / 8
		}
		args[i] = arg
	}
	return args
}

// goGatewayFPParts gives the element type and number of Go FP registers
// occupied by a floating-point argument, including both parts of a complex value.
func goGatewayFPParts(typ frontend.CType) (frontend.CType, int) {
	if typ.IsComplex() {
		return typ.ComplexComponent(), 2
	}
	if typ.IsFloating() {
		return typ, 1
	}
	return frontend.CType{}, 0
}

type goGatewayAssembler interface {
	LoadOffset(dst, base backend.Register, disp uint64)
	StoreOffset(base, value backend.Register, disp uint64)
	NarrowMemory(machine.Instruction) error
	Move(dst, src backend.Register)
	Shift(operation op.Opcode, width uint8, dst, src backend.Register, count uint8)
}

func loadGoGatewayArgument(a goGatewayAssembler, dst, base backend.Register, offset int, typ frontend.CType) error {
	return loadGoFrameValue(a, dst, base, offset, typ.Size())
}

func normalizeGoGatewayInteger(a goGatewayAssembler, dst, src backend.Register, typ frontend.CType) {
	if !typ.IsInteger() || typ.Width == 64 {
		if dst != src {
			a.Move(dst, src)
		}
		return
	}
	// Go supplies the value at its own width. Materialize a full C
	// argument word, including the sign of a narrow signed integer.
	shift := uint8(64 - typ.Width)
	a.Shift(op.OpShiftLeft, 64, dst, src, shift)
	right := op.OpShiftRight
	if !typ.Unsigned && !typ.IsBool() {
		right = op.OpShiftRightArithmetic
	}
	a.Shift(right, 64, dst, dst, shift)
}

func encodeGoGatewayAMD64(args []goGatewayArgument, cArgs vaArguments, worker string, result frontend.CType) ([]byte, []machine.Relocation, error) {
	const rsp backend.Register = 4
	const scratch backend.Register = 2 // RDX is outside Go's integer argument registers.
	const callTarget backend.Register = 11
	vectorScratch := backend.VectorRegister(15) // X15 is outside Go's FP argument registers.
	stackBytes := cArgs.stack * 8
	fpBase := stackBytes + cArgs.gp*8
	fpBytes := cArgs.fp * 8
	if result.IsComplex() && result.ComplexComponent().Size() == 4 && fpBytes < 8 {
		fpBytes = 8
	}
	// Save all register-bound arguments before loading C registers. This also
	// packs the two Go float32 components into SysV's single SSE slot.
	frame := (fpBase+fpBytes+15)&^15 + 8
	if frame > amd64AdapterStackLimit {
		return nil, nil, errScalarGatewayFrame
	}
	a := amd64.NewByteAssembler(abi.StackPlatform, 0)
	a.FrameEnter(frame)
	for _, arg := range args {
		if component, count := goGatewayFPParts(arg.typ); count > 0 {
			size := component.Size()
			for j := 0; j < count; j++ {
				reg := arg.source + backend.Register(j)
				if arg.goStack >= 0 {
					reg = vectorScratch
					if err := loadGoGatewayArgument(a, reg, rsp, frame+8+arg.goStack+j*size, component); err != nil {
						return nil, nil, err
					}
				}
				dst := arg.cStack + j*size
				if arg.cStack < 0 {
					dst = fpBase + arg.cFloatSlot*8 + j*size
				}
				if err := storeGoFrameValue(a, rsp, reg, dst, size); err != nil {
					return nil, nil, err
				}
			}
			continue
		}
		reg := arg.source
		if arg.goStack >= 0 {
			reg = scratch
			if err := loadGoGatewayArgument(a, reg, rsp, frame+8+arg.goStack, arg.typ); err != nil {
				return nil, nil, err
			}
		}
		normalizeGoGatewayInteger(a, scratch, reg, arg.typ)
		if arg.cStack >= 0 {
			a.StoreOffset(rsp, scratch, uint64(arg.cStack))
		} else {
			a.StoreOffset(rsp, scratch, uint64(stackBytes+arg.cIntegerSlot*8))
		}
	}
	for i, reg := range cGatewayAMD64GP[:cArgs.gp] {
		a.LoadOffset(reg, rsp, uint64(stackBytes+i*8))
	}
	for i := 0; i < cArgs.fp; i++ {
		a.LoadOffset(backend.VectorRegister(uint8(i)), rsp, uint64(fpBase+i*8))
	}
	a.Symbol(callTarget, worker)
	a.Load64(callTarget, callTarget)
	a.CallCInstruction(machine.Instruction{Imm: uint64(cArgs.fp)})
	if result.IsComplex() && result.ComplexComponent().Size() == 4 {
		// SysV returns both float32 values packed in X0; Go returns one per register.
		a.StoreOffset(rsp, backend.VectorRegister(0), uint64(fpBase))
		if err := loadGoGatewayArgument(a, backend.VectorRegister(1), rsp, fpBase+4, result.ComplexComponent()); err != nil {
			return nil, nil, err
		}
		if err := loadGoGatewayArgument(a, backend.VectorRegister(0), rsp, fpBase, result.ComplexComponent()); err != nil {
			return nil, nil, err
		}
	}
	// SysV treats X15 as volatile; Go ABIInternal returns with X15 zero.
	if err := a.Vector(machine.Instruction{Op: machine.OpVector, Arithmetic: op.OpVZero, A: vectorScratch}); err != nil {
		return nil, nil, err
	}
	a.FrameLeave(frame)
	a.Ret()
	if err := a.Err(); err != nil {
		return nil, nil, err
	}
	return slices.Clone(a.Bytes()), slices.Clone(a.Relocations()), nil
}

func encodeGoGatewayARM64(args []goGatewayArgument, cArgs vaArguments, worker string) ([]byte, []machine.Relocation, error) {
	const sp backend.Register = 31
	const callTarget backend.Register = 16
	const scratch backend.Register = 17
	frameRecord := (cArgs.stack*8 + 15) &^ 15
	frame := frameRecord + 16
	// AAPCS64 stack arguments start at SP, below the saved FP and LR.
	// The unshifted SP adjustment and Go argument base must both fit.
	if frame+8 > 4095 {
		return nil, nil, errScalarGatewayFrame
	}
	code := binary.LittleEndian.AppendUint32(nil, 0xd10003ff|uint32(frame)<<10) // sub sp, sp, #frame
	a := arm64.NewByteAssembler(abi.StackPlatform, 0)
	a.StoreOffset(sp, 29, uint64(frameRecord))
	a.StoreOffset(sp, 30, uint64(frameRecord+8))
	a.BinaryImmediateNoFlags(op.OpAdd, 64, 29, sp, uint64(frameRecord))
	// Before X16 holds the call target, it addresses the incoming Go
	// stack arguments after the caller's link-register slot.
	a.BinaryImmediateNoFlags(op.OpAdd, 64, callTarget, sp, uint64(frame+8))
	for _, arg := range args {
		if arg.typ.IsFloating() || arg.typ.IsComplex() {
			// AAPCS64 and Go use the same FP registers until the first
			// C stack spill. After that all C FP arguments use the stack.
			if arg.cStack >= 0 {
				if err := storeARM64GoGatewayFloat(a, arg, callTarget, sp); err != nil {
					return nil, nil, err
				}
			}
			continue
		}
		reg := arg.source
		if arg.goStack >= 0 {
			reg = scratch
			if err := loadGoGatewayArgument(a, reg, callTarget, arg.goStack, arg.typ); err != nil {
				return nil, nil, err
			}
		}
		if arg.cStack >= 0 {
			normalizeGoGatewayInteger(a, scratch, reg, arg.typ)
			a.StoreOffset(sp, scratch, uint64(arg.cStack))
		} else {
			// Go and C use the same order for the first eight registers.
			normalizeGoGatewayInteger(a, reg, reg, arg.typ)
		}
	}
	a.Symbol(callTarget, worker)
	a.Load64(callTarget, callTarget)
	a.CallC()
	a.LoadOffset(29, sp, uint64(frameRecord))
	a.LoadOffset(30, sp, uint64(frameRecord+8))
	if err := a.Err(); err != nil {
		return nil, nil, err
	}
	relocations := slices.Clone(a.Relocations())
	for i := range relocations {
		relocations[i].Offset += len(code)
	}
	code = append(code, a.Bytes()...)
	code = binary.LittleEndian.AppendUint32(code, 0x910003ff|uint32(frame)<<10) // add sp, sp, #frame
	code = binary.LittleEndian.AppendUint32(code, 0xd65f03c0)                   // ret
	return code, relocations, nil
}

func storeARM64GoGatewayFloat(a *arm64.ByteAssembler, arg goGatewayArgument, sourceBase, targetBase backend.Register) error {
	component, count := goGatewayFPParts(arg.typ)
	size := component.Size()
	for i := 0; i < count; i++ {
		reg := arg.source + backend.Register(i)
		if arg.goStack >= 0 {
			reg = backend.VectorRegister(31)
			if err := loadGoGatewayArgument(a, reg, sourceBase, arg.goStack+i*size, component); err != nil {
				return err
			}
		}
		if err := storeGoFrameValue(a, targetBase, reg, arg.cStack+i*size, size); err != nil {
			return err
		}
	}
	return nil
}
