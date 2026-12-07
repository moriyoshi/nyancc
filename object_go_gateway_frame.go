package nyancc

import (
	"fmt"
	"math"

	"github.com/moriyoshi/nyanjit/backend"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// goFrameGatewayPlan translates Go ABI values to and from the memory
// buffer shared with a C ABI adapter.
type goFrameGatewayPlan struct {
	frameSize     int
	frameAlign    int
	args, results []goFrameGatewayMove
}

type goFrameGatewayMove struct {
	reg                backend.Register
	stack, frame, size int // a negative stack offset denotes a Go register
}

type goFrameField struct {
	goOffset, cOffset, size int
	floating                bool
}

type goFrameLayout struct {
	size, align int
	stackOnly   bool
	fields      []goFrameField
}

type goFrameABI struct {
	registers     []backend.Register
	fpLimit       int
	gp, fp, stack int
}

func goSystemStackUsesFrame(fn *frontend.IntFunction) bool {
	if fn.Result.IsMemoryValue() && !supportedGoGatewayScalar(fn.Result) {
		return true
	}
	for _, param := range fn.Params {
		if param.Typ.IsMemoryValue() && !supportedGoGatewayScalar(param.Typ) {
			return true
		}
	}
	return false
}

func encodeGoSystemStackFrameGateway(linked *frontend.LinkedIntProgram, arch string, fn *frontend.IntFunction, worker string) ([]byte, []machine.Relocation, error) {
	adapter, frame, err := addGoFrameAdapter(linked, fn, worker, "$go$frame$"+fn.Name, arch)
	if err != nil {
		return nil, nil, err
	}
	// Go records ABI stack offsets as signed 32-bit integers. Leave
	// room for stack alignment and the gateway's saved registers.
	if frame.Bytes > math.MaxInt32-128 {
		return nil, nil, fmt.Errorf("C argument frame size %d exceeds the Go ABI stack offset range", frame.Bytes)
	}
	switch arch {
	case "amd64":
		plan, err := planGoFrameGateway(fn, frame, goGatewayAMD64GP[:], 15)
		if err != nil {
			return nil, nil, err
		}
		return encodeGoFrameGatewayAMD64(plan, adapter)
	case "arm64":
		plan, err := planGoFrameGateway(fn, frame, goGatewayARM64GP[:], 16)
		if err != nil {
			return nil, nil, err
		}
		return encodeGoFrameGatewayARM64(plan, adapter)
	default:
		return nil, nil, fmt.Errorf("unsupported Go ABI ELF architecture %s", arch)
	}
}

func planGoFrameGateway(fn *frontend.IntFunction, frame *frontend.CRecord, goGP []backend.Register, fpLimit int) (goFrameGatewayPlan, error) {
	plan := goFrameGatewayPlan{frameSize: frame.Bytes, frameAlign: frame.Alignment}
	abi := goFrameABI{registers: goGP, fpLimit: fpLimit}
	argStart := len(frame.Fields) - len(fn.Params)
	for i, member := range frame.Fields[argStart:] {
		layout, err := layoutGoFrameValue(member.Typ)
		if err != nil {
			return goFrameGatewayPlan{}, fmt.Errorf("parameter %d: %w", i+1, err)
		}
		plan.args = abi.appendMoves(plan.args, layout, member.Offset)
	}
	if argStart != 0 {
		member := frame.Fields[0]
		layout, err := layoutGoFrameValue(member.Typ)
		if err != nil {
			return goFrameGatewayPlan{}, fmt.Errorf("result: %w", err)
		}
		// ABIInternal resets both register sequences for results and places
		// stack results after stack arguments, at a pointer-aligned base.
		abi.gp, abi.fp, abi.stack = 0, 0, goAssemblyAlign(abi.stack, 8)
		plan.results = abi.appendMoves(plan.results, layout, member.Offset)
	}
	return plan, nil
}

// A C struct has a Go struct with corresponding fields in declaration order.
// The Go offsets are computed independently of C alignment and padding.
// Unions, bit-field/anonymous records, and extended floats use byte arrays.
func layoutGoFrameValue(typ frontend.CType) (goFrameLayout, error) {
	if typ.IsRecord() {
		record := typ.Record
		if record == nil || !record.Complete || record.Bytes == 0 || typ.ContainsFlexibleArray() {
			return goFrameLayout{}, fmt.Errorf("cannot map %s to a fixed-size Go value", typ.Name)
		}
		if goOpaqueRecord(record) {
			return goFrameByteArray(record.Bytes), nil
		}
		layout := goFrameLayout{align: 1}
		for _, member := range record.Fields {
			field, err := layoutGoFrameValue(member.Typ)
			if err != nil {
				return goFrameLayout{}, err
			}
			offset := goAssemblyAlign(layout.size, field.align)
			layout.append(field, offset, member.Offset)
			layout.size = offset + field.size
			layout.align = max(layout.align, field.align)
		}
		layout.size = goAssemblyAlign(layout.size, layout.align)
		return layout, nil
	}
	if typ.IsArray() {
		if typ.Elem == nil || typ.Bound != nil || typ.Count <= 0 {
			return goFrameLayout{}, fmt.Errorf("cannot map %s to a fixed-size Go array", typ.Name)
		}
		elem, err := layoutGoFrameValue(*typ.Elem)
		if err != nil {
			return goFrameLayout{}, err
		}
		layout := goFrameLayout{size: elem.size * typ.Count, align: elem.align, stackOnly: typ.Count > 1}
		if layout.stackOnly && elem.size == typ.Elem.Size() && elem.sameOffsets() {
			// An array of identical C and Go elements can be moved as a
			// single block without planning a transfer for every element.
			layout.fields = []goFrameField{{size: layout.size}}
			return layout, nil
		}
		for i := 0; i < typ.Count; i++ {
			layout.append(elem, elem.size*i, typ.Elem.Size()*i)
		}
		return layout, nil
	}
	if typ.IsLongDouble() || typ.IsComplex() && typ.ComplexComponent().IsLongDouble() {
		return goFrameByteArray(typ.Size()), nil
	}
	if !supportedGoGatewayScalar(typ) {
		return goFrameLayout{}, fmt.Errorf("unsupported type %s", typ.Name)
	}
	layout := goFrameLayout{size: typ.Size(), align: typ.Unqualified().Align()}
	if component, count := goGatewayFPParts(typ); count > 0 {
		for i := 0; i < count; i++ {
			offset := i * component.Size()
			layout.fields = append(layout.fields, goFrameField{offset, offset, component.Size(), true})
		}
	} else {
		layout.fields = []goFrameField{{size: typ.Size()}}
	}
	return layout, nil
}

func goFrameByteArray(size int) goFrameLayout {
	return goFrameLayout{size: size, align: 1, stackOnly: size > 1, fields: []goFrameField{{size: size}}}
}

func (layout *goFrameLayout) append(field goFrameLayout, goOffset, cOffset int) {
	layout.stackOnly = layout.stackOnly || field.stackOnly
	for _, piece := range field.fields {
		piece.goOffset += goOffset
		piece.cOffset += cOffset
		layout.fields = append(layout.fields, piece)
	}
}

func (layout goFrameLayout) sameOffsets() bool {
	for _, field := range layout.fields {
		if field.goOffset != field.cOffset {
			return false
		}
	}
	return true
}

func (abi *goFrameABI) appendMoves(moves []goFrameGatewayMove, layout goFrameLayout, frame int) []goFrameGatewayMove {
	var ints, floats int
	for _, field := range layout.fields {
		if field.floating {
			floats++
		} else {
			ints++
		}
	}
	if !layout.stackOnly && abi.gp+ints <= len(abi.registers) && abi.fp+floats <= abi.fpLimit {
		for _, field := range layout.fields {
			move := goFrameGatewayMove{stack: -1, frame: frame + field.cOffset, size: field.size}
			if field.floating {
				move.reg = backend.VectorRegister(uint8(abi.fp))
				abi.fp++
			} else {
				move.reg = abi.registers[abi.gp]
				abi.gp++
			}
			moves = append(moves, move)
		}
		return moves
	}
	base := goAssemblyAlign(abi.stack, layout.align)
	abi.stack = base + layout.size
	for _, field := range layout.fields {
		goOffset, cOffset := base+field.goOffset, frame+field.cOffset
		if len(moves) > 0 {
			prev := &moves[len(moves)-1]
			if prev.stack >= 0 && prev.stack+prev.size == goOffset && prev.frame+prev.size == cOffset {
				prev.size += field.size
				continue
			}
		}
		moves = append(moves, goFrameGatewayMove{stack: goOffset, frame: cOffset, size: field.size})
	}
	return moves
}

func loadGoFrameValue(a goGatewayAssembler, dst, base backend.Register, offset, size int) error {
	if size == 8 {
		a.LoadOffset(dst, base, uint64(offset))
		return nil
	}
	return a.NarrowMemory(machine.Instruction{
		Op: machine.OpLoadOffset, A: dst, B: base, Bits: uint8(size * 8), Disp: uint64(offset),
	})
}

func storeGoFrameValue(a goGatewayAssembler, base, value backend.Register, offset, size int) error {
	if size == 8 {
		a.StoreOffset(base, value, uint64(offset))
		return nil
	}
	return a.NarrowMemory(machine.Instruction{
		Op: machine.OpStoreOffset, A: base, B: value, Bits: uint8(size * 8), Disp: uint64(offset),
	})
}
