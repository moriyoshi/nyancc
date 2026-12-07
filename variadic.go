package nyancc

import (
	"encoding/binary"
	"fmt"
	"runtime"
	"unsafe"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// The native entry adapters save scalar argument registers and the address
// of the caller's first stack argument before calling the private body.
const (
	vaCaptureStack   = 0
	vaCaptureGP      = 16
	vaCaptureFPAMD64 = 64
	vaCaptureFP      = 80
	vaCaptureSize    = 208
)

type vaABI struct {
	gpRegisters int
	fpOffset    int
}

func scalarCallABI(arch string) (vaABI, error) {
	switch arch {
	case "amd64":
		return vaABI{gpRegisters: 6, fpOffset: vaCaptureFPAMD64}, nil
	case "arm64":
		return vaABI{gpRegisters: 8, fpOffset: vaCaptureFP}, nil
	case "386":
		// Every argument is a stack word: only the arity limit applies, and
		// the register-save layouts below are never used.
		return vaABI{gpRegisters: 8}, nil
	default:
		return vaABI{}, fmt.Errorf("scalar argument layout is unsupported on %s", arch)
	}
}

type vaArguments struct {
	gp, fp, stack int
	stackAlign    int
}

type capturedExport struct {
	entry    string
	arch     vaABI
	params   []frontend.IntParameter
	variadic bool
	result   frontend.CType
	plan     abiCallPlan
}

// VariadicArgument is an unnamed scalar argument after C default argument
// promotions. Set Float64 for a double and pass its IEEE bits in Word.
// Integers and pointers use the same word representation as Program.Call.
type VariadicArgument struct {
	Word    uintptr
	Float64 bool
}

// CallVariadic invokes an exported variadic definition. Named arguments are
// interpreted using the declaration; unnamed arguments carry their register
// class. The result uses the same word representation as Program.Call.
// Keep pointer arguments alive and pinned while the compiled function uses them.
func (p *Program) CallVariadic(name string, fixed []uintptr, extra ...VariadicArgument) (uintptr, error) {
	if p == nil {
		return 0, execution.ErrClosed
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.native == nil || p.closed {
		return 0, execution.ErrClosed
	}
	entry, ok := p.captures[name]
	if !ok && runtime.GOARCH == "386" {
		return 0, unsupported386("CallVariadic (packed entries of the host's calling convention)")
	}
	if !ok || !entry.variadic {
		return 0, fmt.Errorf("no external variadic function %q", name)
	}
	return p.callCaptured(entry, fixed, nil, nil, extra)
}

// RecordCallArgument supplies either a scalar Word or an object in Record.
// Records, complex values, and long double use the target's native byte
// layout. The function declaration selects the field.
type RecordCallArgument struct {
	Word   uintptr
	Record []byte
}

// CallWithRecords invokes an exported function that takes or returns a record,
// complex value, or long double. Provide a destination of the native size.
// Other scalar results use the same word representation as Program.Call. Keep
// any pointers in arguments alive and pinned while the compiled code uses them.
func (p *Program) CallWithRecords(name string, result []byte, fixed []RecordCallArgument, extra ...VariadicArgument) (uintptr, error) {
	if p == nil {
		return 0, execution.ErrClosed
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.native == nil || p.closed {
		return 0, execution.ErrClosed
	}
	entry, ok := p.captures[name]
	if !ok && runtime.GOARCH == "386" {
		return 0, unsupported386("CallWithRecords (packed entries of the host's calling convention)")
	}
	if !ok {
		return 0, fmt.Errorf("no external function %q with a packed entry", name)
	}
	if len(extra) != 0 && !entry.variadic {
		return 0, execution.ErrArity
	}
	words := make([]uintptr, len(fixed))
	records := make([][]byte, len(fixed))
	for i, arg := range fixed {
		words[i], records[i] = arg.Word, arg.Record
	}
	return p.callCaptured(entry, words, records, result, extra)
}

func (p *Program) callCaptured(entry capturedExport, fixed []uintptr, records [][]byte, result []byte, extra []VariadicArgument) (uintptr, error) {
	if len(fixed) != len(entry.params) {
		return 0, execution.ErrArity
	}
	if records == nil && recordSignature(entry.result, entry.params) {
		return 0, fmt.Errorf("record, complex, or long double arguments or results require CallWithRecords")
	}
	if entry.result.IsMemoryValue() && len(result) < entry.result.Size() {
		return 0, fmt.Errorf("%s result requires %d bytes", entry.result.Name, entry.result.Size())
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	slots := pinnedArgumentBytes(&pin, vaCaptureSize, 16)
	stack := pinnedArgumentBytes(&pin, max(1, (entry.plan.registers.stack+len(extra))*8), max(16, entry.plan.registers.stackAlign))
	binary.LittleEndian.PutUint64(slots[vaCaptureStack:], uint64(uintptr(unsafe.Pointer(&stack[0]))))
	location := func(offset int) []byte {
		if offset < vaCaptureSize {
			return slots[offset:]
		}
		return stack[offset-vaCaptureSize:]
	}
	for i, word := range fixed {
		typ, placement := entry.params[i].Typ, entry.plan.args[i]
		if !typ.IsMemoryValue() {
			binary.LittleEndian.PutUint64(location(placement.parts[0].packed), uint64(word))
			continue
		}
		if len(records[i]) != typ.Size() {
			return 0, fmt.Errorf("%s argument %d requires %d bytes", typ.Name, i+1, typ.Size())
		}
		if placement.indirect {
			object := pinnedArgumentBytes(&pin, typ.Size(), typ.Align())
			copy(object, records[i])
			binary.LittleEndian.PutUint64(location(placement.parts[0].packed), uint64(uintptr(unsafe.Pointer(&object[0]))))
			continue
		}
		for _, part := range placement.parts {
			copy(location(part.packed), records[i][part.offset:part.offset+part.size])
		}
	}
	args := entry.plan.registers
	for _, arg := range extra {
		offset := args.next(entry.arch, arg.Float64)
		binary.LittleEndian.PutUint64(location(offset), uint64(arg.Word))
	}
	var recordResult []byte
	if entry.result.IsMemoryValue() {
		bytes := abiResultSize
		alignment := 16
		if entry.plan.result.memory {
			bytes = entry.result.Size()
			alignment = max(alignment, entry.result.Align())
		}
		recordResult = pinnedArgumentBytes(&pin, bytes, alignment)
		binary.LittleEndian.PutUint64(slots[vaCaptureReturn:], uint64(uintptr(unsafe.Pointer(&recordResult[0]))))
	}
	word, err := p.native.codes[entry.entry].Call(uintptr(unsafe.Pointer(&slots[0])))
	runtime.KeepAlive(p.native)
	if err != nil || !entry.result.IsMemoryValue() {
		return word, err
	}
	if entry.plan.result.memory {
		copy(result, recordResult)
	} else {
		for _, part := range entry.plan.resultParts {
			copy(result[part.offset:part.offset+part.size], recordResult[part.packed:part.packed+part.size])
		}
	}
	return 0, nil
}

func pinnedArgumentBytes(pin *runtime.Pinner, size, align int) []byte {
	backing := make([]byte, size+align-1)
	pin.Pin(&backing[0])
	start := int(-uintptr(unsafe.Pointer(&backing[0])) & uintptr(align-1))
	return backing[start : start+size]
}

// next returns a byte offset in the numbered register save slots, followed
// by the caller's overflow slots in source argument order.
func (a *vaArguments) next(arch vaABI, floating bool) int {
	if floating {
		if a.fp < 8 {
			offset := arch.fpOffset + 16*a.fp
			a.fp++
			return offset
		}
	} else if a.gp < arch.gpRegisters {
		offset := vaCaptureGP + 8*a.gp
		a.gp++
		return offset
	}
	offset := vaCaptureSize + 8*a.stack
	a.stack++
	return offset
}

func bindCEntry(arch string, bodySlot uintptr, result abiRecordReturn) (*execution.Code, error) {
	if bodySlot == 0 {
		return nil, fmt.Errorf("missing C body binding")
	}
	if arch != runtime.GOARCH || runtime.GOOS != "linux" {
		return nil, fmt.Errorf("scalar entry adapter requires a Linux %s host", arch)
	}
	var code []byte
	var frame int
	var err error
	switch arch {
	case "amd64":
		code, frame, err = variadicEntryAMD64(bodySlot, result)
	case "arm64":
		code, frame, err = variadicEntryARM64(bodySlot, result)
	default:
		return nil, fmt.Errorf("scalar entry adapter is unsupported on %s", arch)
	}
	if err != nil {
		return nil, err
	}
	return execution.NewCode(code, execution.CodeOptions{ABI: abi.C, Foreign: true, StackBytes: frame}, nil)
}
