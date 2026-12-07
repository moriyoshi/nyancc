package nyancc

import (
	"fmt"
	"slices"
	"sort"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/backend/goregister"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// long double on 386 is the x87 80-bit extended format in 12 bytes at
// alignment 4 (docs/IMPLEMENTATION_DEFINED.md). Like on amd64, a value is the
// address of its storage, and the arithmetic and the conversions are
// hand-written x87 functions called with cdecl (destination, operands). The
// helpers are internal to the object: the lowering reaches them through
// pointer slots like the outbound call adapter. The rounding of the x87 is
// the run-time control word's (nearest by default, extended precision as
// glibc starts every process); float and double use SSE2 and are unaffected.

// hand386 builds a hand-written 386 function with its call frame table: emit
// appends bytes, move records that the last instruction moved ESP by delta.
type hand386 struct {
	code  []byte
	trace frameTrace
	depth int
	saved []compile.FrameSave // registers pushed by the prologue, by increasing register
}

func newHand386() *hand386 {
	h := &hand386{}
	h.trace.at(0, i386FrameRow(4, 4))
	return h
}

func (h *hand386) emit(b ...byte) { h.code = append(h.code, b...) }

func (h *hand386) move(delta int) {
	h.depth += delta
	h.trace.at(len(h.code), i386FrameRow(4, 4+h.depth, h.saved...))
}

// save notes that the instruction just emitted pushed the DWARF register reg.
func (h *hand386) save(reg uint16) {
	h.depth += 4
	h.saved = append(h.saved, compile.FrameSave{Register: reg, Offset: -(4 + h.depth)})
	sort.Slice(h.saved, func(i, j int) bool { return h.saved[i].Register < h.saved[j].Register })
	h.trace.at(len(h.code), i386FrameRow(4, 4+h.depth, h.saved...))
}

// restore notes that the instruction just emitted popped register reg.
func (h *hand386) restore(reg uint16) {
	h.depth -= 4
	h.saved = slices.DeleteFunc(h.saved, func(s compile.FrameSave) bool { return s.Register == reg })
	h.trace.at(len(h.code), i386FrameRow(4, 4+h.depth, h.saved...))
}

func (h *hand386) frame() objectFrame { return handFrame("386", len(h.code), h.trace.rows...) }

// storeResult386 stores st(0) as a long double at the address in [esp+4+depth]
// and zeroes the two padding bytes.
func (h *hand386) storeLongDouble(depth int) {
	h.emit(0x8b, 0x44, 0x24, byte(4+depth)) // mov eax, [esp+4+depth]
	h.emit(0xdb, 0x38)                      // fstp tbyte [eax]
	h.emit(0x66, 0xc7, 0x40, 0x0a, 0, 0)    // mov word [eax+10], 0
}

func longDoubleSymbol386(op longDoubleOperation) string {
	return fmt.Sprintf("c:x87:386:%s:%s:%s", op.operator, op.from.Name, op.to.Name)
}

func (l *intLowerer) callLongDouble386(op longDoubleOperation, args []nyanjit.Value) nyanjit.Value {
	b := l.b
	dst := l.newStackArea(op.to.Size(), op.to.Align())
	callArgs := []nyanjit.Value{dst}
	for _, value := range args {
		if !op.from.IsLongDouble() {
			address := l.newStackArea(op.from.Size(), op.from.Align())
			b.StoreBits(address, value)
			value = address
		}
		callArgs = append(callArgs, value)
	}
	if l.longDoubleOps == nil {
		l.longDoubleOps = make(map[longDoubleOperation]struct{})
	}
	l.longDoubleOps[op] = struct{}{}
	l.calls = true
	target := l.callTarget(l.loadWord(l.symbol(longDoubleSymbol386(op))))
	l.callRoundedC(target, callFloats{}, false, callArgs...)
	if op.to.IsLongDouble() {
		return dst
	}
	return l.loadScalar(dst, op.to)
}

// longDoubleFunctions386 are the helpers of the operations a unit uses.
func longDoubleFunctions386(ops map[longDoubleOperation]struct{}) []objectFunction {
	var functions []objectFunction
	for op := range ops {
		code, frame := longDoubleHelper386(op)
		functions = append(functions, objectFunction{name: longDoubleSymbol386(op), internal: true, code: code, frame: frame})
	}
	sort.Slice(functions, func(i, j int) bool { return functions[i].name < functions[j].name })
	return functions
}

func sortedShapes(shapes map[outboundCallShape]struct{}) []outboundCallShape {
	list := make([]outboundCallShape, 0, len(shapes))
	for shape := range shapes {
		list = append(list, shape)
	}
	sort.Slice(list, func(i, j int) bool { return outboundCallSymbol(list[i]) < outboundCallSymbol(list[j]) })
	return list
}

// longDoubleHelper386 is a cdecl function taking (destination, left, right)
// for an arithmetic operation and (destination, source) for a conversion.
func longDoubleHelper386(op longDoubleOperation) ([]byte, objectFrame) {
	h := newHand386()
	if op.operator == "cast" {
		longDoubleCast386(h, op.from, op.to)
	} else {
		var arithmetic byte
		switch op.operator {
		case "+":
			arithmetic = 0xc1 // FADDP ST(1), ST(0)
		case "-":
			arithmetic = 0xe9 // FSUBP ST(1), ST(0): left - right
		case "*":
			arithmetic = 0xc9 // FMULP ST(1), ST(0)
		case "/":
			arithmetic = 0xf9 // FDIVP ST(1), ST(0): left / right
		default:
			panic("nyancc: long double operator " + op.operator)
		}
		h.emit(0x8b, 0x44, 0x24, 8, 0xdb, 0x28)  // mov eax, [esp+8]; fld tbyte [eax]
		h.emit(0x8b, 0x44, 0x24, 12, 0xdb, 0x28) // mov eax, [esp+12]; fld tbyte [eax]
		h.emit(0xde, arithmetic)
		h.storeLongDouble(0)
		h.emit(0xc3)
	}
	return h.code, h.frame()
}

func longDoubleCast386(h *hand386, from, to frontend.CType) {
	switch {
	case from.IsLongDouble() && to.IsFloating():
		h.emit(0x8b, 0x44, 0x24, 8, 0xdb, 0x28) // fld tbyte [src]
		h.emit(0x8b, 0x44, 0x24, 4)             // mov eax, [esp+4]
		if to.Size() == 4 {
			h.emit(0xd9, 0x18) // fstp dword [eax]
		} else {
			h.emit(0xdd, 0x18) // fstp qword [eax]
		}
		h.emit(0xc3)
	case to.IsLongDouble() && from.IsFloating():
		h.emit(0x8b, 0x44, 0x24, 8) // mov eax, [esp+8]
		if from.Size() == 4 {
			h.emit(0xd9, 0x00) // fld dword [eax]
		} else {
			h.emit(0xdd, 0x00) // fld qword [eax]
		}
		h.storeLongDouble(0)
		h.emit(0xc3)
	case to.IsLongDouble() && from.IsInteger():
		h.emit(0x8b, 0x44, 0x24, 8) // mov eax, [esp+8]
		switch {
		case from.Size() == 4 && !from.Unsigned:
			h.emit(0xdb, 0x00) // fild dword [eax]
		case from.Size() == 4:
			// An unsigned 32-bit value is a nonnegative 64-bit one.
			h.emit(0x8b, 0x00) // mov eax, [eax]
			h.emit(0x6a, 0x00) // push 0
			h.move(4)
			h.emit(0x50) // push eax
			h.move(4)
			h.emit(0xdf, 0x2c, 0x24) // fild qword [esp]
			h.emit(0x83, 0xc4, 0x08) // add esp, 8
			h.move(-8)
		case !from.Unsigned:
			h.emit(0xdf, 0x28) // fild qword [eax]
		default:
			// A signed load of n gives n - 2^64 when the top bit is set;
			// adding 2^64 (exact in the 64-bit significand) restores n.
			h.emit(0xdf, 0x28)                   // fild qword [eax]
			h.emit(0x83, 0x78, 0x04, 0x00)       // cmp dword [eax+4], 0
			h.emit(0x79, 11)                     // jns done
			h.emit(0x68, 0x00, 0x00, 0x80, 0x5f) // push 0x5f800000 (2^64)
			h.move(4)
			h.emit(0xd8, 0x04, 0x24) // fadd dword [esp]
			h.emit(0x83, 0xc4, 0x04) // add esp, 4
			h.move(-4)
		}
		h.storeLongDouble(0)
		h.emit(0xc3)
	case from.IsLongDouble() && to.IsInteger():
		// Round toward zero: set the rounding control to 11 around the store.
		h.emit(0x8b, 0x44, 0x24, 8, 0xdb, 0x28) // fld tbyte [src]
		h.emit(0x83, 0xec, 12)                  // sub esp, 12: [esp] cw, [esp+2] cw', [esp+4] temporary
		h.move(12)
		h.emit(0xd9, 0x3c, 0x24)                   // fnstcw [esp]
		h.emit(0x0f, 0xb7, 0x0c, 0x24)             // movzx ecx, word [esp]
		h.emit(0x81, 0xc9, 0x00, 0x0c, 0x00, 0x00) // or ecx, 0xc00
		h.emit(0x66, 0x89, 0x4c, 0x24, 0x02)       // mov [esp+2], cx
		h.emit(0xd9, 0x6c, 0x24, 0x02)             // fldcw [esp+2]
		h.emit(0x8b, 0x44, 0x24, 16)               // mov eax, [esp+16]: destination
		switch {
		case to.Size() == 4 && !to.Unsigned:
			h.emit(0xdb, 0x18) // fistp dword [eax]
		case to.Size() == 4:
			h.emit(0xdf, 0x7c, 0x24, 0x04) // fistp qword [esp+4]
			h.emit(0x8b, 0x4c, 0x24, 0x04) // mov ecx, [esp+4]
			h.emit(0x89, 0x08)             // mov [eax], ecx
		case !to.Unsigned:
			h.emit(0xdf, 0x38) // fistp qword [eax]
		default:
			// At or above 2^63 convert x - 2^63 and set the top bit.
			h.emit(0xc7, 0x44, 0x24, 0x04, 0x00, 0x00, 0x00, 0x5f) // mov dword [esp+4], 0x5f000000 (2^63)
			h.emit(0xd9, 0x44, 0x24, 0x04)                         // fld dword [esp+4]
			h.emit(0xdf, 0xe9)                                     // fucomip st, st(1)
			h.emit(0x76, 4)                                        // jbe above
			h.emit(0xdf, 0x38)                                     // fistp qword [eax]
			h.emit(0xeb, 13)                                       // jmp done
			h.emit(0xd8, 0x64, 0x24, 0x04)                         // above: fsub dword [esp+4]
			h.emit(0xdf, 0x38)                                     // fistp qword [eax]
			h.emit(0x81, 0x70, 0x04, 0x00, 0x00, 0x00, 0x80)       // xor dword [eax+4], 0x80000000
		}
		h.emit(0xd9, 0x2c, 0x24) // done: fldcw [esp]
		h.emit(0x83, 0xc4, 12)   // add esp, 12
		h.move(-12)
		h.emit(0xc3)
	default:
		panic(fmt.Sprintf("nyancc: long double cast from %s to %s", from.Name, to.Name))
	}
}

// ldWrapper386 is the entry of a function that returns a long double: cdecl
// returns it in st(0), while the body takes two words, a pointer to the
// result it fills and a pointer to the entry's own argument words (so the
// arguments are not copied, and a variadic function sees all of them). The
// wrapper reserves the result, calls the body and loads st(0). words, the
// number of argument words, is not needed.
func ldWrapper386(body string, words int) ([]byte, []machine.Relocation, objectFrame) {
	// Entry ESP is 12 modulo 16; 20 + 8 bytes below it make the call 16-aligned.
	const area = 20
	h := newHand386()
	h.emit(0x83, 0xec, area) // sub esp, 20: the result at [esp]
	h.move(area)
	h.emit(0x8d, 0x44, 0x24, area+4) // lea eax, [esp+24]: the argument words
	h.emit(0x50)                     // push eax
	h.move(4)
	h.emit(0x8d, 0x44, 0x24, 0x04) // lea eax, [esp+4]: the result
	h.emit(0x50)                   // push eax
	h.move(4)
	h.emit(0xb9, 0, 0, 0, 0) // mov ecx, &body slot (R_386_32)
	offset := len(h.code) - 4 - 1
	h.emit(0x8b, 0x09, 0xff, 0xd1) // mov ecx, [ecx]; call ecx
	h.emit(0x83, 0xc4, 0x08)       // add esp, 8
	h.move(-8)
	h.emit(0xdb, 0x2c, 0x24) // fld tbyte [esp]
	h.emit(0x83, 0xc4, area) // add esp, 20
	h.move(-area)
	h.emit(0xc3) // ret
	return h.code, []machine.Relocation{{Symbol: body, Offset: offset, Encoding: machine.Reloc386Immediate}}, h.frame()
}

// longDoubleTemplates386 are the x87 helpers of the JIT: the byte-literal
// cdecl functions of the object path as foreign templates of 32-bit words.
func longDoubleTemplates386(ops map[longDoubleOperation]struct{}) []intNativeTemplate {
	var templates []intNativeTemplate
	for op := range ops {
		code, frame := longDoubleHelper386(op)
		arity := 3
		if op.operator == "cast" {
			arity = 2
		}
		options := execution.CodeOptions{ABI: abi.C, Signature: wordSignature32(arity), Foreign: true}
		template := execution.NewTemplate(code, nil, nil, options, goregister.Frame{})
		templates = append(templates, intNativeTemplate{name: longDoubleSymbol386(op), template: template, frame: frame})
	}
	sort.Slice(templates, func(i, j int) bool { return templates[i].name < templates[j].name })
	return templates
}
