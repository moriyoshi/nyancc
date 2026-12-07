package nyancc

import (
	"fmt"
	"sort"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/backend/goregister"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

type outboundCallShape struct {
	registers vaArguments
	result    abiRecordReturn
}

const (
	outboundAMD64GPFPReturn = 1
	outboundAMD64X87Return  = 2
	outboundAMD64X87Complex = 4

	outboundARM64RegisterReturn = 1
	outboundARM64MemoryReturn   = 2
)

func (shape outboundCallShape) usesLargeAMD64Stack(arch string) bool {
	if arch != "amd64" {
		return false
	}
	stack := shape.registers.stack
	if stack > amd64MaxOutboundStackWords {
		return true
	}
	frame, padding := outboundAMD64Frame(stack, shape.registers.stackAlign, shape.result)
	return frame+padding > amd64AdapterStackLimit
}

func (shape outboundCallShape) amd64ResultFlags() uintptr {
	var flags uintptr
	if shape.result.gp != 0 || shape.result.fp != 0 {
		flags |= outboundAMD64GPFPReturn
	}
	if shape.result.x87 {
		flags |= outboundAMD64X87Return
		if shape.result.x87Complex {
			flags |= outboundAMD64X87Complex
		}
	}
	return flags
}

func (shape outboundCallShape) usesLargeARM64Stack(arch string) bool {
	stack := shape.registers.stack
	// The execution backend accepts at most one page for a foreign template.
	return arch == "arm64" && (stack > arm64MaxOutboundStackWords || outboundARM64Frame(stack) > 4096)
}

func (shape outboundCallShape) arm64ResultFlags() uintptr {
	if shape.result.memory {
		return outboundARM64MemoryReturn
	}
	if shape.result.gp != 0 || shape.result.fp != 0 {
		return outboundARM64RegisterReturn
	}
	return 0
}

func (l *intLowerer) outboundCallLayout(signature *frontend.CFunctionType, arguments []*frontend.IntExpression) (*abiCallPlan, error) {
	arch, err := scalarCallABI(l.architecture)
	record := recordSignature(signature.Result, signature.Params)
	for _, arg := range arguments[len(signature.Params):] {
		record = record || arg.Typ.IsMemoryValue()
	}
	if record && err != nil {
		return nil, err
	}
	// NyanJIT's direct scalar calls cap total arity at the GP register
	// count, even when some arguments would occupy FP registers. Its builder
	// limit also depends on the host, which may differ from the object target.
	if err != nil || len(arguments) <= min(arch.gpRegisters, abi.MaxArguments()) && !record {
		return nil, nil
	}
	types := make([]frontend.CType, len(arguments))
	for i, arg := range arguments {
		types[i] = callArgumentType(signature, i, arg)
	}
	plan, err := planCall(l.architecture, signature.Result, types)
	return &plan, err
}

func callArgumentType(signature *frontend.CFunctionType, i int, arg *frontend.IntExpression) frontend.CType {
	if i < len(signature.Params) {
		return signature.Params[i].Typ
	}
	return arg.Typ
}

func outboundCallSymbol(shape outboundCallShape) string {
	r := shape.registers
	return fmt.Sprintf("c:out:%d:%d:%d:%d:%d:%d:%t:%t:%t", r.gp, r.fp, r.stack, r.stackAlign, shape.result.gp, shape.result.fp, shape.result.memory, shape.result.x87, shape.result.x87Complex)
}

func (l *intLowerer) outboundArgumentArea(bytes int) nyanjit.Value {
	depth := l.outboundDepth
	if depth == len(l.outboundStack) {
		l.outboundStack = append(l.outboundStack, len(l.stack))
		l.stack = append(l.stack, ir.StackArea{Align: 16})
	}
	index := l.outboundStack[depth]
	l.stack[index].Bytes = max(l.stack[index].Bytes, bytes)
	return l.stackAddress(stackArea{index: index, align: 16})
}

// The target is built after the arguments so that a function address is not
// kept live across every call nested in an argument.
func (l *intLowerer) callWithOutboundArea(target func() nyanjit.Value, signature *frontend.CFunctionType, args []*frontend.IntExpression, call *abiCallPlan, rounded bool) (nyanjit.Value, error) {
	types := make([]frontend.CType, len(args))
	for i, arg := range args {
		types[i] = callArgumentType(signature, i, arg)
	}
	return l.callWithOutboundPlan(target, signature.Result, types, call, rounded, func(i int) (nyanjit.Value, error) {
		value, err := l.expression(args[i])
		if err != nil || types[i].IsMemoryValue() {
			return value, err
		}
		return l.convertValue(value, args[i].Typ, types[i])
	})
}

func (l *intLowerer) callWithOutboundPlan(target func() nyanjit.Value, result frontend.CType, types []frontend.CType, call *abiCallPlan, rounded bool, argument func(int) (nyanjit.Value, error)) (nyanjit.Value, error) {
	b := l.b
	bytes := vaCaptureSize + call.registers.stack*8
	registerResult := result.IsMemoryValue() && !call.result.memory
	if registerResult {
		bytes += abiResultSize
	}
	area := l.outboundArgumentArea(bytes)
	// A nested call can use its own area while the outer call is still
	// evaluating arguments. Calls at the same depth reuse the same storage.
	l.outboundDepth++
	defer func() { l.outboundDepth-- }()
	for i, typ := range types {
		value, err := argument(i)
		if err != nil {
			return nyanjit.Value{}, err
		}
		placement := call.args[i]
		if !typ.IsMemoryValue() {
			value = cCallArgument(b, value, typ)
			b.Store64(l.offsetAddress(area, placement.parts[0].packed), b.CastUnsigned(value, 64))
		} else if placement.indirect {
			copy := l.newStackArea(typ.Size(), typ.Align())
			l.copyRecord(copy, value, typ)
			b.Store64(l.offsetAddress(area, placement.parts[0].packed), copy)
		} else {
			l.packRecord(area, value, placement.parts)
		}
	}
	var record, resultSlots nyanjit.Value
	if result.IsMemoryValue() {
		record = l.newStackArea(result.Size(), result.Align())
		resultSlots = record
		if registerResult {
			resultSlots = l.offsetAddress(area, bytes-abiResultSize)
		} else if l.architecture == "amd64" {
			b.Store64(l.offsetAddress(area, vaCaptureGP), record)
		}
		b.Store64(l.offsetAddress(area, vaCaptureReturn), resultSlots)
	}
	shape := outboundCallShape{registers: call.registers, result: call.result}
	if l.outboundCalls == nil {
		l.outboundCalls = make(map[outboundCallShape]struct{})
	}
	l.outboundCalls[shape] = struct{}{}
	arguments := []nyanjit.Value{target(), area}
	registers := shape.registers
	switch {
	case shape.usesLargeAMD64Stack(l.architecture):
		arguments = append(arguments, b.ConstNative(uint64(registers.stack)), b.ConstNative(uint64(max(16, registers.stackAlign))),
			b.ConstNative(uint64(registers.fp)), b.ConstNative(uint64(shape.amd64ResultFlags())))
	case shape.usesLargeARM64Stack(l.architecture):
		arguments = append(arguments, b.ConstNative(uint64(registers.stack)), b.ConstNative(uint64(shape.arm64ResultFlags())))
	}
	adapter := callSlot(b, outboundCallSymbol(shape))
	var value nyanjit.Value
	if l.xcall {
		var err error
		if value, err = l.xcallFinish(adapter, arguments, result, rounded); err != nil {
			return nyanjit.Value{}, err
		}
	} else {
		value = l.callRoundedC(adapter, floatingResult(result), rounded, arguments...)
	}
	if result.IsMemoryValue() {
		if registerResult {
			l.unpackRecord(record, resultSlots, call.resultParts)
		}
		return record, nil
	}
	return value, nil
}

func (l *intLowerer) packRecord(slots, record nyanjit.Value, parts []abiTransfer) {
	for _, part := range parts {
		l.copyObjectBytes(l.offsetAddress(slots, part.packed), l.offsetAddress(record, part.offset), part.size)
	}
}

func (l *intLowerer) unpackRecord(record, slots nyanjit.Value, parts []abiTransfer) {
	for _, part := range parts {
		l.copyObjectBytes(l.offsetAddress(record, part.offset), l.offsetAddress(slots, part.packed), part.size)
	}
}

func outboundCallTemplates(arch string, calls map[outboundCallShape]struct{}, externals map[string]uintptr) ([]intNativeTemplate, error) {
	if len(calls) == 0 {
		return nil, nil
	}
	if arch == "386" {
		// The adapter of the object path: it pushes the image of the words
		// itself and has no frame of its own to size.
		items := make([]intNativeTemplate, 0, len(calls))
		for _, shape := range sortedShapes(calls) {
			code := adapter386Code(shape.result.x87)
			arity := 3
			if shape.result.x87 {
				arity = 4
			}
			options := execution.CodeOptions{ABI: abi.C, Signature: wordSignature32(arity), Foreign: true}
			template := execution.NewTemplate(code, nil, nil, options, goregister.Frame{})
			items = append(items, intNativeTemplate{name: outboundCallSymbol(shape), template: template, frame: adapter386Frame(code)})
		}
		return items, nil
	}
	var encode func(int, int, int, int, abiRecordReturn) ([]byte, int, objectFrame, error)
	switch arch {
	case "amd64":
		encode = outboundCallAMD64Frame
	case "arm64":
		encode = func(gp, fp, stack, _ int, result abiRecordReturn) ([]byte, int, objectFrame, error) {
			return outboundCallARM64Frame(gp, fp, stack, result)
		}
	default:
		return nil, fmt.Errorf("outbound C call adapters are unsupported on %s", arch)
	}
	items := make([]intNativeTemplate, 0, len(calls))
	for shape := range calls {
		registers := shape.registers
		if shape.usesLargeAMD64Stack(arch) && externals != nil {
			if registers.stack > amd64MaxOutboundStackWords {
				return nil, fmt.Errorf("AMD64 outbound call exceeds %d stack words", amd64MaxOutboundStackWords)
			}
			address := largeOutboundAMD64Address()
			if address == 0 {
				return nil, fmt.Errorf("large AMD64 outbound calls require a Linux AMD64 host")
			}
			externals[outboundCallSymbol(shape)] = address
			continue
		}
		if shape.usesLargeARM64Stack(arch) && externals != nil {
			if registers.stack > arm64MaxOutboundStackWords {
				return nil, fmt.Errorf("ARM64 outbound call exceeds %d stack words", arm64MaxOutboundStackWords)
			}
			address := largeOutboundARM64Address()
			if address == 0 {
				return nil, fmt.Errorf("large ARM64 outbound calls require a Linux ARM64 host")
			}
			externals[outboundCallSymbol(shape)] = address
			continue
		}
		code, frame, frameTable, err := encode(registers.gp, registers.fp, registers.stack, registers.stackAlign, shape.result)
		if err != nil {
			return nil, fmt.Errorf("generate outbound C call with %d stack words: %w", registers.stack, err)
		}
		options := execution.CodeOptions{ABI: abi.C, Signature: wordSignature(2), Foreign: true, StackBytes: frame}
		template := execution.NewTemplate(code, nil, nil, options, goregister.Frame{})
		items = append(items, intNativeTemplate{name: outboundCallSymbol(shape), template: template, frame: frameTable})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].name < items[j].name })
	return items, nil
}
