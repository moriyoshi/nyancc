package nyancc

import (
	"encoding/binary"
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// The System V i386 calling convention, as the Linux toolchains use it:
// every argument is pushed on the stack as 32-bit words (a 64-bit integer or
// double takes two, a structure its size rounded up to four bytes, all with
// four-byte alignment), the caller removes them, and a function that returns
// a structure takes a hidden pointer to the result as the first word, returns
// that pointer in EAX and removes the word itself (ret $4). NyanJIT's C calls
// and entries cover the scalar part (including st(0) results). A function
// whose arguments are not all scalars or that returns a structure, and every
// variadic function, reads its incoming words from the canonical frame
// address (the address of the first argument), and such a call is made
// through the adapter below, which pushes an image of the words and does not
// care whether the callee removes the hidden pointer (docs/PLAN-386.md, S3).

// argLayout386 is where a call's words are, as offsets from the first one.
type argLayout386 struct {
	sret    bool  // a hidden result pointer occupies word 0
	x87     bool  // a long double result: st(0) at the call, a hidden pointer in the body (layout386Body)
	offsets []int // offset of each parameter
	end     int   // offset after the last parameter, which is where `...` begins
}

func (a argLayout386) words() int { return a.end / 4 }

// argBytes386 is the stack space of one argument or parameter.
func argBytes386(typ frontend.CType) (int, error) {
	switch {
	case typ.IsComplex():
		return 0, unsupported386("complex arguments and results")
	case typ.IsMemoryValue():
		return (typ.Size() + 3) &^ 3, nil
	}
	return max(4, typ.Size()), nil
}

func layout386(result frontend.CType, params []frontend.CType) (argLayout386, error) {
	var layout argLayout386
	if result.IsComplex() {
		if _, err := argBytes386(result); err != nil {
			return layout, err
		}
	}
	if result.IsLongDouble() {
		// cdecl returns it in st(0): nothing is passed for it.
		layout.x87 = true
	} else if result.IsMemoryValue() {
		layout.sret = true
		layout.end = 4
	}
	layout.offsets = make([]int, len(params))
	for i, typ := range params {
		bytes, err := argBytes386(typ)
		if err != nil {
			return layout, err
		}
		layout.offsets[i] = layout.end
		layout.end += bytes
	}
	return layout, nil
}

// layout386Body is the layout the body of a function sees. A function that
// returns a long double has an entry (ldWrapper386) that gives the body two
// words, a hidden result pointer like a structure's and a pointer to the
// argument words (incomingAddress follows it), and loads st(0) from the
// result.
func layout386Body(result frontend.CType, params []frontend.CType) (argLayout386, error) {
	layout, err := layout386(result, params)
	if err != nil || !layout.x87 {
		return layout, err
	}
	layout.sret = true
	return layout, nil
}

// incomingBase is the address of the first incoming word: the canonical frame
// address, or in the body of a large-frame function the pointer its entry gave.
func (l *intLowerer) incomingBase() nyanjit.Value {
	if l.frame != nil {
		return l.framePacked
	}
	return l.addressWord(l.b.FrameAddress())
}

// incomingAddress is the address of byte offset of the incoming argument
// words: the canonical frame address of this function, which on 386 is the
// stack pointer its caller had at the call.
func (l *intLowerer) incomingAddress(offset int) nyanjit.Value {
	if l.incoming != nil && l.incoming.x87 {
		return l.offsetAddress(l.loadWord(l.offsetAddress(l.incomingBase(), 4)), offset)
	}
	return l.offsetAddress(l.incomingBase(), offset)
}

// resultPointer is the hidden result pointer of a function that returns a
// structure or a long double: the first word of its arguments.
func (l *intLowerer) resultPointer() nyanjit.Value {
	return l.loadWord(l.incomingBase())
}

// needsAdapter386 reports whether a call must go through the adapter: it has
// an argument or a result that is not a scalar, or more arguments than
// NyanJIT's C calls take.
func (l *intLowerer) needsAdapter386(signature *frontend.CFunctionType, arguments []*frontend.IntExpression) bool {
	if signature.Result.IsMemoryValue() || len(arguments) > min(abi.MaxArgumentsFor("386"), abi.MaxArguments()) {
		return true
	}
	for _, arg := range arguments {
		if arg.Typ.IsMemoryValue() {
			return true
		}
	}
	for _, param := range signature.Params {
		if param.Typ.IsMemoryValue() {
			return true
		}
	}
	return false
}

// call386 makes a call whose arguments are not all scalars, whose result is
// a structure, or which has more arguments than NyanJIT passes directly.
// Its words are built as an image in a frame area and pushed by the adapter.
func (l *intLowerer) call386(target func() nyanjit.Value, signature *frontend.CFunctionType, arguments []*frontend.IntExpression, rounded bool) (nyanjit.Value, error) {
	b := l.b
	types := make([]frontend.CType, len(arguments))
	for i, arg := range arguments {
		types[i] = callArgumentType(signature, i, arg)
	}
	layout, err := layout386(signature.Result, types)
	if err != nil {
		return nyanjit.Value{}, err
	}
	l.calls = true
	area := l.outboundArgumentArea(max(layout.end, 4))
	l.outboundDepth++
	defer func() { l.outboundDepth-- }()
	for _, i := range l.evaluationOrder(arguments) {
		value, err := l.expression(arguments[i])
		if err != nil {
			return nyanjit.Value{}, err
		}
		typ := types[i]
		at := l.offsetAddress(area, layout.offsets[i])
		if typ.IsMemoryValue() {
			l.copyRecord(at, value, typ)
			continue
		}
		if i < len(signature.Params) {
			if value, err = l.convertValue(value, arguments[i].Typ, typ); err != nil {
				return nyanjit.Value{}, err
			}
		}
		if typ.MachineBits() < 32 {
			// A narrow argument is extended to a word, as the callee expects.
			value = convertValue(b, value, typ, frontend.TargetIntType)
		}
		b.StoreBits(at, value)
	}
	var record nyanjit.Value
	if layout.sret {
		record = l.newStackArea(signature.Result.Size(), signature.Result.Align())
		b.StoreBits(area, record)
	}
	shape := outboundCallShape{}
	if layout.x87 {
		shape.result.x87 = true
		record = l.newStackArea(signature.Result.Size(), signature.Result.Align())
	}
	if l.outboundCalls == nil {
		l.outboundCalls = make(map[outboundCallShape]struct{})
	}
	l.outboundCalls[shape] = struct{}{}
	if rounded {
		return nyanjit.Value{}, unsupported386("rounding-mode annotated calls")
	}
	adapter := l.callTarget(l.loadWord(l.symbol(outboundCallSymbol(shape))))
	result := signature.Result
	if layout.x87 {
		// The adapter stores st(0) at the address it is given.
		l.callRoundedC(adapter, callFloats{}, rounded, target(), area, b.ConstBits(32, uint64(layout.words())), record)
		return record, nil
	}
	if layout.sret {
		result = frontend.TargetUInt // the hidden pointer comes back in EAX
	}
	value := l.callRoundedC(adapter, floatingResult(result), rounded, target(), area, b.ConstBits(32, uint64(layout.words())))
	if layout.sret {
		return record, nil
	}
	return value, nil
}

// adapter386Code is the machine code of the outbound call adapter
//
//	long adapter(long (*target)(), unsigned *image, unsigned words)
//
// It pushes a copy of the image on a 16-byte aligned stack, calls the target
// and returns what the target returned, leaving EAX, EDX and st(0) as they
// are. The stack pointer is restored from the frame pointer, so it does not
// matter whether the callee removes the hidden result pointer. With x87 set
// the adapter takes a fourth argument, the address of a 12-byte long double,
// and stores st(0) there (zeroing the two padding bytes) instead of leaving it.
func adapter386Code(x87 bool) []byte {
	code := adapter386Prefix()
	if x87 {
		code = append(code,
			0x8b, 0x4d, 0x14, // mov ecx, [ebp+20]   destination
			0xdb, 0x39, // fstp tbyte [ecx]
			0x66, 0xc7, 0x41, 0x0a, 0, 0) // mov word [ecx+10], 0
	}
	return append(code, adapter386Suffix()...)
}

func adapter386Suffix() []byte {
	return []byte{
		0x8d, 0x65, 0xf8, // lea esp, [ebp-8]
		0x5f, // pop edi
		0x5e, // pop esi
		0x5d, // pop ebp
		0xc3, // ret
	}
}

func adapter386Prefix() []byte {
	return []byte{
		0x55,       // push ebp
		0x89, 0xe5, // mov ebp, esp
		0x56,             // push esi
		0x57,             // push edi
		0x8b, 0x4d, 0x10, // mov ecx, [ebp+16]   words
		0x8d, 0x04, 0x8d, 0, 0, 0, 0, // lea eax, [ecx*4]
		0x29, 0xc4, // sub esp, eax
		0x83, 0xe4, 0xf0, // and esp, -16
		0x89, 0xe7, // mov edi, esp
		0x8b, 0x75, 0x0c, // mov esi, [ebp+12]   image
		0xfc,       // cld
		0xf3, 0xa5, // rep movsd
		0xff, 0x55, 0x08, // call [ebp+8]        target
	}
}

// sretWrapper386 is the entry of a function that returns a structure: it
// pushes a copy of the function's words (hidden pointer included), calls the
// body, which like every NyanJIT function leaves them for its caller to
// remove, and returns with ret $4 as the psABI has the callee do. words is the
// number of words including the hidden pointer.
func sretWrapper386(body string, words int) ([]byte, []machine.Relocation, objectFrame) {
	// The caller aligned the stack to 16 bytes before its call, so ESP is 12
	// modulo 16 on entry. Keep that alignment at the call to the body.
	pad := (16 - (4*words+4)%16) % 16
	var code []byte
	var trace frameTrace
	trace.at(0, i386FrameRow(4, 4))
	if pad != 0 {
		code = append(code, 0x83, 0xec, byte(pad)) // sub esp, pad
		trace.at(len(code), i386FrameRow(4, 4+pad))
	}
	disp := pad + 4*words
	for i := 0; i < words; i++ {
		if disp < 128 {
			code = append(code, 0xff, 0x74, 0x24, byte(disp)) // push dword [esp+disp8]
		} else {
			code = append(code, 0xff, 0xb4, 0x24)
			code = binary.LittleEndian.AppendUint32(code, uint32(disp))
		}
		trace.at(len(code), i386FrameRow(4, 4+pad+4*(i+1)))
	}
	code = append(code, 0xb9, 0, 0, 0, 0) // mov ecx, &body slot (R_386_32)
	offset := len(code) - 4 - 1
	code = append(code, 0x8b, 0x09, 0xff, 0xd1) // mov ecx, [ecx]; call ecx
	if total := pad + 4*words; total < 128 {
		code = append(code, 0x83, 0xc4, byte(total)) // add esp, total
	} else {
		code = append(code, 0x81, 0xc4)
		code = binary.LittleEndian.AppendUint32(code, uint32(total))
	}
	trace.at(len(code), i386FrameRow(4, 4))
	code = append(code, 0xc2, 4, 0) // ret 4
	return code, []machine.Relocation{{Symbol: body, Offset: offset, Encoding: machine.Reloc386Immediate}}, handFrame("386", len(code), trace.rows...)
}

// entryResults386 are the result words of a function that returns a
// structure: the hidden pointer, as the psABI returns it.
func entryResults386(layout argLayout386, result frontend.CType) []abi.Word {
	if layout.sret {
		return []abi.Word{{Bits: 32}}
	}
	return entryResults(result)
}

// resultPlaceholder is the word a function returns when its result is void
// or a structure: the hidden pointer of a structure on 386, otherwise zero.
func (l *intLowerer) resultPlaceholder() nyanjit.Value {
	if l.incoming != nil && l.incoming.sret {
		return l.resultPointer()
	}
	return l.wordConst(0)
}

// check386Function rejects the constructs of a function that the 386 code
// generator does not cover yet, before any of them reaches the Builder.
func (l *intLowerer) check386Function(fn *frontend.IntFunction) error {
	if !l.ilp32() {
		return nil
	}
	if fn.GoABICtx {
		// The context block of library/unwind.c (struct go_ctx) has 8-byte words
		// that the 386 lowering and library do not share yet.
		return unsupported386("raise, try and catch in go_abi functions")
	}
	for _, local := range fn.Locals {
		if local.Typ.AtomicUsesRuntime() {
			return unsupported386("atomic aggregates (the runtime library)")
		}
	}
	return nil
}

// variadic386 lowers the va_ built-ins of a pointer va_list: list is the
// address of the va_list object, which holds the address of the next word.
func (l *intLowerer) variadic386(expr *frontend.IntExpression, list nyanjit.Value) (nyanjit.Value, error) {
	b := l.b
	switch expr.Op {
	case "va_start":
		if l.incoming == nil {
			return nyanjit.Value{}, unsupported386("va_start outside a variadic function")
		}
		l.storeWord(list, l.incomingAddress(l.incoming.end))
	case "va_copy":
		source, err := l.expression(expr.Right)
		if err != nil {
			return nyanjit.Value{}, err
		}
		l.storeWord(list, l.loadWord(source))
	case "va_end":
	case "va_arg":
		typ := expr.Typ
		bytes, err := argBytes386(typ)
		if err != nil {
			return nyanjit.Value{}, err
		}
		next := l.loadWord(list)
		l.storeWord(list, b.Add(next, l.wordConst(uint64(bytes))))
		if typ.IsMemoryValue() {
			copy := l.newStackArea(typ.Size(), typ.Align())
			l.copyRecord(copy, next, typ)
			return copy, nil
		}
		return canonicalBitInt(b, b.LoadBits(next, uint8(typ.MachineBits())), typ), nil
	default:
		return nyanjit.Value{}, fmt.Errorf("unknown variadic operation %q", expr.Op)
	}
	return l.wordConst(0), nil
}

// reject386Types refuses an expression that computes with complex values,
// whose 386 lowering is not written yet (long double is: lower_long_double386.go).
func reject386Types(expr *frontend.IntExpression) error {
	for _, e := range [...]*frontend.IntExpression{expr, expr.Left, expr.Right} {
		if e != nil && e.Typ.IsComplex() {
			return unsupported386("complex arithmetic")
		}
	}
	return nil
}

// reject386 records a construct that has no 386 lowering yet; lowering fails
// with it when the function is finished. It is for code that cannot return an
// error where it finds the construct.
func (l *intLowerer) reject386(what string) {
	if l.ilp32() && l.rejected == nil {
		l.rejected = unsupported386(what)
	}
}
