package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"math"
)

const (
	vaCaptureReturn = 8
	abiResultGP     = 0
	abiResultFP     = 16
	abiResultSize   = 80
)

type abiRecordPiece struct {
	offset, size int
	floating     bool
}

type abiRecordClass struct {
	pieces     []abiRecordPiece
	memory     bool
	x87        bool
	x87Complex bool
}

type abiRecordReturn struct {
	gp, fp     int
	memory     bool
	x87        bool
	x87Complex bool
}

// abiTransfer locates bytes of a C object in its native argument or result
// slots. The packed offsets address the register image followed by the stack
// arguments, or the separate result register image.
type abiTransfer struct{ offset, size, packed int }

type abiArgument struct {
	parts    []abiTransfer
	indirect bool
}

type abiCallPlan struct {
	args        []abiArgument
	registers   vaArguments
	result      abiRecordReturn
	resultParts []abiTransfer
}

func recordSignature(result frontend.CType, params []frontend.IntParameter) bool {
	if result.IsMemoryValue() {
		return true
	}
	for _, p := range params {
		if p.Typ.IsMemoryValue() {
			return true
		}
	}
	return false
}

func classifyRecord(arch string, typ frontend.CType) (abiRecordClass, error) {
	if typ.IsComplex() {
		component := typ.ComplexComponent()
		if arch == "amd64" {
			if component.IsLongDouble() {
				return abiRecordClass{x87: true, x87Complex: true, pieces: []abiRecordPiece{{size: 16}, {offset: 16, size: 16}}}, nil
			}
			if component.Size() == 4 {
				return abiRecordClass{pieces: []abiRecordPiece{{size: 8, floating: true}}}, nil
			}
		}
		return abiRecordClass{pieces: []abiRecordPiece{{size: component.Size(), floating: true}, {offset: component.Size(), size: component.Size(), floating: true}}}, nil
	}
	if typ.IsLongDouble() {
		if arch == "amd64" {
			return abiRecordClass{x87: true, pieces: []abiRecordPiece{{size: 16}}}, nil
		}
		return abiRecordClass{pieces: []abiRecordPiece{{size: 16, floating: true}}}, nil
	}
	if typ.Size() <= 0 {
		return abiRecordClass{}, fmt.Errorf("incomplete ABI record type %s", typ.Name)
	}
	if arch == "amd64" {
		return classifyRecordAMD64(typ)
	}
	return classifyRecordARM64(typ)
}

func planCall(architecture string, result frontend.CType, arguments []frontend.CType) (abiCallPlan, error) {
	arch, err := scalarCallABI(architecture)
	if err != nil {
		return abiCallPlan{}, err
	}
	var plan abiCallPlan
	// The ABI transports values of the unqualified type. The callee's
	// parameter object may have stricter alignment if declared atomic.
	if result.IsAtomic() {
		result = result.Unqualified()
	}
	if result.IsMemoryValue() {
		class, err := classifyRecord(architecture, result)
		if err != nil {
			return abiCallPlan{}, err
		}
		plan.result.memory = class.memory
		plan.result.x87 = class.x87
		plan.result.x87Complex = class.x87Complex
		if class.memory && architecture == "amd64" {
			plan.registers.gp++ // SysV hidden result pointer in the first GP slot.
		}
		for i, p := range class.pieces {
			var where int
			if class.x87 {
				where = abiResultFP + i*16
			} else if p.floating {
				where = abiResultFP + 16*plan.result.fp
				plan.result.fp++
			} else {
				where = abiResultGP + 8*plan.result.gp
				plan.result.gp++
			}
			plan.resultParts = append(plan.resultParts, abiTransfer{p.offset, p.size, where})
		}
	}
	for _, typ := range arguments {
		if typ.IsAtomic() {
			typ = typ.Unqualified()
		}
		var arg abiArgument
		if typ.IsMemoryValue() {
			arg, err = plan.recordArgument(architecture, arch, typ)
			if err != nil {
				return abiCallPlan{}, err
			}
		} else {
			arg.parts = []abiTransfer{{size: typ.Size(), packed: plan.registers.next(arch, typ.IsFloating())}}
		}
		plan.args = append(plan.args, arg)
	}
	return plan, nil
}

func (p *abiCallPlan) recordArgument(architecture string, arch vaABI, typ frontend.CType) (abiArgument, error) {
	class, err := classifyRecord(architecture, typ)
	if err != nil {
		return abiArgument{}, err
	}
	if class.memory && architecture == "arm64" {
		// AAPCS64 passes a pointer to a caller-owned copy in this case.
		return abiArgument{indirect: true, parts: []abiTransfer{{size: 8, packed: p.registers.next(arch, false)}}}, nil
	}
	gp, fp := 0, 0
	for _, piece := range class.pieces {
		if piece.floating {
			fp++
		} else {
			gp++
		}
	}
	regs := &p.registers
	if architecture == "arm64" && gp != 0 && typ.Align() == 16 {
		regs.gp = (regs.gp + 1) &^ 1
	}
	if !class.memory && !class.x87 && regs.gp+gp <= arch.gpRegisters && regs.fp+fp <= 8 {
		var arg abiArgument
		for _, piece := range class.pieces {
			arg.parts = append(arg.parts, abiTransfer{piece.offset, piece.size, regs.next(arch, piece.floating)})
		}
		return arg, nil
	}
	if architecture == "arm64" {
		if fp != 0 {
			regs.fp = 8
		} else {
			regs.gp = arch.gpRegisters
		}
	}
	if architecture == "amd64" {
		regs.stackAlign = max(regs.stackAlign, typ.Align())
	}
	stackAlign := max(8, typ.Align())
	if architecture == "arm64" {
		stackAlign = min(stackAlign, 16)
	}
	start, ok := frontend.AlignRecordSize(regs.stack*8, stackAlign)
	if !ok {
		return abiArgument{}, fmt.Errorf("argument stack offset overflow for %s", typ.Name)
	}
	bytes, ok := frontend.AlignRecordSize(typ.Size(), 8)
	if !ok || start > math.MaxInt-bytes-vaCaptureSize {
		return abiArgument{}, fmt.Errorf("argument stack size overflow for %s", typ.Name)
	}
	regs.stack = (start + bytes) / 8
	return abiArgument{parts: []abiTransfer{{size: typ.Size(), packed: vaCaptureSize + start}}}, nil
}
