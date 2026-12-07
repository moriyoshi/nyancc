package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"strings"
)

// Use the same packed registers and overflow slots as Program.callCaptured.
// Go passes a single pointer to the native body, which also serves the C entry.
func writeGoPackedVariadicBinding(out *strings.Builder, entry goNativeBinding, plan abiCallPlan, arch, prefix, binding, result string, params, args []string, nativeResult string) {
	fn := entry.definition
	unsafeName := prefix + "Unsafe"
	fmt.Fprintf(out, "func %s(%s)%s {\n", entry.name, strings.Join(params, ", "), result)
	fmt.Fprintf(out, "var pin %sRuntime.Pinner\ndefer pin.Unpin()\n", prefix)
	fmt.Fprintf(out, "capture := %sPinnedBytes(&pin, %d, 16)\n", prefix, vaCaptureSize)
	regs := plan.registers
	stackAlign := max(16, regs.stackAlign)
	fixedStack := regs.stack * 8
	fmt.Fprintf(out, "area := %sCallArea{pin: &pin, capture: capture, stack: make([]byte, %d), gp: %d, fp: %d, stackAlign: %d}\n", prefix, fixedStack, regs.gp, regs.fp, stackAlign)
	for i, arg := range args {
		typ := fn.Params[i].Typ
		writeGoValueCanonicalization(out, arg, typ, arch, 0)
		data := fmt.Sprintf("data%d", i)
		writeGoFrameSizeCheck(out, unsafeName, arg, typ.Size())
		fmt.Fprintf(out, "%s := %s.Slice((*byte)(%s.Pointer(&%s)), %d)\n", data, unsafeName, unsafeName, arg, typ.Size())
		placement := plan.args[i]
		if placement.indirect {
			fmt.Fprintf(out, "arg%d := %sPinnedBytes(&pin, %d, %d)\ncopy(arg%d, %s)\n", i, prefix, typ.Size(), typ.Align(), i, data)
			fmt.Fprintf(out, "%sStorePointer(%s, arg%d)\n", prefix, goPackedSlot(placement.parts[0].packed), i)
			continue
		}
		for _, part := range placement.parts {
			fmt.Fprintf(out, "copy(%s, %s[%d:%d])\n", goPackedSlot(part.packed), data, part.offset, part.offset+part.size)
		}
	}
	fmt.Fprintf(out, "area.packTail(%q, tail)\narea.pinStack()\n", entry.name)
	if fn.Result.IsMemoryValue() {
		bytes, align := abiResultSize, 16
		if plan.result.memory {
			bytes, align = fn.Result.Size(), max(16, fn.Result.Align())
		}
		fmt.Fprintf(out, "result := %sPinnedBytes(&pin, %d, %d)\n%sStorePointer(capture[%d:], result)\n", prefix, bytes, align, prefix, vaCaptureReturn)
	}
	if nativeResult != "" {
		out.WriteString("r := ")
	}
	fmt.Fprintf(out, "%s(%s.Pointer(&capture[0]))\n", binding, unsafeName)
	if fn.Result.IsMemoryValue() {
		fmt.Fprintf(out, "var r%s\n", result)
		writeGoFrameSizeCheck(out, unsafeName, "r", fn.Result.Size())
		fmt.Fprintf(out, "data := %s.Slice((*byte)(%s.Pointer(&r)), %d)\n", unsafeName, unsafeName, fn.Result.Size())
		if plan.result.memory {
			out.WriteString("copy(data, result)\n")
		} else {
			for _, part := range plan.resultParts {
				fmt.Fprintf(out, "copy(data[%d:%d], result[%d:%d])\n", part.offset, part.offset+part.size, part.packed, part.packed+part.size)
			}
		}
	}
	if fn.Result.IsBool() && nativeResult == "uint8" {
		out.WriteString("return r != 0\n")
	} else if result != "" {
		writeGoValueCanonicalization(out, "r", fn.Result, arch, 0)
		out.WriteString("return r\n")
	}
	out.WriteString("}\n")
}

func goPackedSlot(offset int) string {
	if offset < vaCaptureSize {
		return fmt.Sprintf("capture[%d:]", offset)
	}
	return fmt.Sprintf("area.stack[%d:]", offset-vaCaptureSize)
}

func writeGoPackedVariadicHelpers(out *strings.Builder, prefix, arch string, cpu vaABI, aggregates *sysoAggregateTypes) error {
	var alignGP, exhaustRegisters string
	if arch == "arm64" {
		// AAPCS64 rounds the GP index for 16-byte aligned records and
		// exhausts a register bank when a record cannot fit in it.
		alignGP = "if layout.gp != 0 && layout.align == 16 { a.gp = (a.gp+1) &^ 1 }"
		exhaustRegisters = fmt.Sprintf("if layout.fp != 0 { a.fp = 8 } else { a.gp = %d }", cpu.gpRegisters)
	}
	fmt.Fprintf(out, `
func %[1]sPinnedBytes(pin *%[1]sRuntime.Pinner, size, align int) []byte {
	backing := make([]byte, size+align-1)
	pin.Pin(&backing[0])
	start := int(-uintptr(%[1]sUnsafe.Pointer(&backing[0])) & uintptr(align-1))
	return backing[start : start+size]
}

func %[1]sStorePointer(slot, data []byte) {
	%[1]sBinary.LittleEndian.PutUint64(slot, uint64(uintptr(%[1]sUnsafe.Pointer(&data[0]))))
}

type %[1]sCallArea struct {
	pin *%[1]sRuntime.Pinner
	capture, stack []byte
	gp, fp, stackAlign int
}

func (a *%[1]sCallArea) pinStack() {
	// Stack argument offsets are relative to the final aligned base.
	// Build the overflow area before pinning it for the foreign call.
	stack := %[1]sPinnedBytes(a.pin, max(1, len(a.stack)), a.stackAlign)
	copy(stack, a.stack)
	%[1]sStorePointer(a.capture[%[5]d:], stack)
}

func (a *%[1]sCallArea) packWord(word uint64, floating bool) {
	switch {
	case floating && a.fp < 8:
		%[1]sBinary.LittleEndian.PutUint64(a.capture[%[2]d+16*a.fp:], word)
		a.fp++
	case !floating && a.gp < %[3]d:
		%[1]sBinary.LittleEndian.PutUint64(a.capture[%[4]d+8*a.gp:], word)
		a.gp++
	default:
		a.stack = %[1]sBinary.LittleEndian.AppendUint64(a.stack, word)
	}
}

type %[1]sArgPiece struct {
	offset, size int
	floating bool
}

type %[1]sRecordArgument struct {
	gp, fp, align int
	memory, indirect bool
	pieces []%[1]sArgPiece
}

func (a *%[1]sCallArea) packRecord(data []byte, layout %[1]sRecordArgument) {
	if layout.indirect {
		object := %[1]sPinnedBytes(a.pin, len(data), layout.align)
		copy(object, data)
		a.packWord(uint64(uintptr(%[1]sUnsafe.Pointer(&object[0]))), false)
		return
	}
	%[6]s
	if !layout.memory && a.gp+layout.gp <= %[3]d && a.fp+layout.fp <= 8 {
		for _, piece := range layout.pieces {
			var offset int
			if piece.floating {
				offset = %[2]d + 16*a.fp
				a.fp++
			} else {
				offset = %[4]d + 8*a.gp
				a.gp++
			}
			copy(a.capture[offset:], data[piece.offset:piece.offset+piece.size])
		}
		return
	}
	%[7]s
	a.stackAlign = max(a.stackAlign, layout.align)
	a.stack = append(a.stack, make([]byte, -len(a.stack)&(layout.align-1))...)
	a.stack = append(a.stack, data...)
	a.stack = append(a.stack, make([]byte, -len(a.stack)&7)...)
}

func (a *%[1]sCallArea) packTail(name string, values []any) {
	for i, value := range values {
		var word uint64
		var floating bool
		switch v := value.(type) {
		case bool:
			if v { word = 1 }
		case int8: word = uint64(v)
		case uint8: word = uint64(v)
		case int16: word = uint64(v)
		case uint16: word = uint64(v)
		case int32: word = uint64(v)
		case uint32: word = uint64(v)
		case int64: word = uint64(v)
		case uint64: word = v
		case uintptr: word = uint64(v)
		case float32: word, floating = %[1]sMath.Float64bits(float64(v)), true
		case float64: word, floating = %[1]sMath.Float64bits(v), true
`, prefix, cpu.fpOffset, cpu.gpRegisters, vaCaptureGP, vaCaptureStack, alignGP, exhaustRegisters)

	// Use the same target classifications for every by-value record, including
	// scalar floating types passed through the aggregate ABI machinery.
	longDouble := frontend.LongDoubleType(frontend.TargetFor(arch))
	for _, typ := range []frontend.CType{frontend.ComplexType(frontend.TargetFloat), frontend.ComplexType(frontend.TargetDouble), longDouble, frontend.ComplexType(longDouble)} {
		if err := writeGoVariadicRecordCase(out, prefix, arch, goMemoryScalarType(typ), typ); err != nil {
			return err
		}
	}
	for _, record := range aggregates.records {
		if err := writeGoVariadicRecordCase(out, prefix, arch, aggregates.names[record], frontend.RecordType(record)); err != nil {
			return err
		}
	}

	fmt.Fprintf(out, `
		default:
			panic(%[1]sFmt.Sprintf("nyancc: %%s variadic argument %%d has unsupported type %%T", name, i+1, value))
		}
		a.packWord(word, floating)
	}
}
`, prefix)
	return nil
}

func writeGoVariadicRecordCase(out *strings.Builder, prefix, arch, carrier string, typ frontend.CType) error {
	class, err := classifyRecord(arch, typ)
	if err != nil {
		return err
	}
	indirect := arch == "arm64" && class.memory
	alignment := max(8, typ.Align())
	if arch == "arm64" && !indirect {
		alignment = min(alignment, 16)
	}
	gp, fp := 0, 0
	for _, piece := range class.pieces {
		if piece.floating {
			fp++
		} else {
			gp++
		}
	}
	fmt.Fprintf(out, "case %s:\n", carrier)
	writeGoValueCanonicalization(out, "v", typ, arch, 0)
	unsafeName := prefix + "Unsafe"
	writeGoFrameSizeCheck(out, unsafeName, "v", typ.Size())
	fmt.Fprintf(out, "data := %s.Slice((*byte)(%s.Pointer(&v)), %d)\n", unsafeName, unsafeName, typ.Size())
	fmt.Fprintf(out, "a.packRecord(data, %sRecordArgument{gp: %d, fp: %d, align: %d, memory: %t, indirect: %t",
		prefix, gp, fp, alignment, class.memory || class.x87, indirect)
	if !class.memory && !class.x87 {
		fmt.Fprintf(out, ", pieces: []%sArgPiece{", prefix)
		for _, piece := range class.pieces {
			fmt.Fprintf(out, "{offset: %d, size: %d, floating: %t},", piece.offset, piece.size, piece.floating)
		}
		fmt.Fprint(out, "}")
	}
	fmt.Fprintln(out, "})\ncontinue")
	return nil
}
