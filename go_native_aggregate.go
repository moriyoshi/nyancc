package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"math"
	"strings"
)

func availableGoEntrySymbol(linked *frontend.LinkedIntProgram, symbol string) string {
	used := make(map[string]bool, len(linked.Targets)+len(linked.ObjectTargets)+len(linked.Functions))
	for _, target := range linked.Targets {
		used[target] = true
	}
	for _, target := range linked.ObjectTargets {
		used[target] = true
	}
	for _, fn := range linked.Functions {
		used[fn.Symbol] = true
	}
	for _, packed := range linked.GoPackedEntries {
		used[packed] = true
	}
	for used[symbol] {
		symbol += "_"
	}
	return symbol
}

// addGoFrameAdapter creates a C ABI entry taking one pointer to a record
// shared with the Go wrapper. The normal C call lowering handles argument
// and return transport between the adapter and the real function.
func addGoFrameAdapter(linked *frontend.LinkedIntProgram, fn *frontend.IntFunction, calleeSymbol, baseName, arch string) (string, *frontend.CRecord, error) {
	symbol := availableGoEntrySymbol(linked, baseName)
	var members []frontend.CMember
	if !fn.Result.IsVoid() {
		members = append(members, frontend.CMember{Name: "r", Typ: fn.Result.Unqualified()})
	}
	argStart := len(members)
	for i, param := range fn.Params {
		members = append(members, frontend.CMember{Name: fmt.Sprintf("a%d", i), Typ: param.Typ.Unqualified()})
	}
	frame := &frontend.CRecord{}
	if err := frontend.LayoutRecordForTarget(frame, members, frontend.TargetFor(arch)); err != nil {
		return "", nil, fmt.Errorf("Go argument record for %s: %w", fn.Name, err)
	}
	if frame.Bytes > math.MaxInt-(frame.Alignment-1) {
		return "", nil, fmt.Errorf("Go argument record for %s exceeds the target size limit", fn.Name)
	}
	frameType := frontend.RecordType(frame)
	pointer := frontend.PointerTo(frameType)
	param := &frontend.IntExpression{Op: "parameter", Typ: pointer, Parameter: 0}
	dereference := &frontend.IntExpression{Op: "deref", Typ: frameType, Left: param}
	field := func(i int) *frontend.IntExpression {
		member := &frame.Fields[i]
		return &frontend.IntExpression{Op: "member", Typ: member.Typ, Left: dereference, Member: member}
	}
	callee := &frontend.IntFunctionDecl{Name: fn.Name, Result: fn.Result, Definition: fn}
	call := &frontend.IntExpression{Op: "call", Typ: fn.Result.Unqualified(), Callee: callee, DirectCall: true}
	for i, param := range fn.Params {
		callee.Params = append(callee.Params, param.Typ)
		call.Arguments = append(call.Arguments, field(argStart+i))
	}
	expression := call
	if !fn.Result.IsVoid() {
		out := field(0)
		expression = &frontend.IntExpression{Op: "=", Typ: out.Typ, Left: out, Right: call}
	}
	wrapper := &frontend.IntFunction{
		Name: symbol, Result: frontend.TargetVoid, Params: []frontend.IntParameter{{Typ: pointer}},
		Statements: []*frontend.IntStatement{{Op: "expr", Expr: expression}},
	}
	linked.Targets[callee] = calleeSymbol
	linked.Functions = append(linked.Functions, frontend.LinkedIntFunction{Symbol: symbol, Definition: wrapper})
	return symbol, frame, nil
}

func writeGoFrameBinding(out *strings.Builder, entry goNativeBinding, frame *frontend.CRecord, needsOffsets bool, arch, prefix, binding, result string, params, args, goTypes []string) {
	fmt.Fprintf(out, "func %s(%s)%s {\n", entry.name, strings.Join(params, ", "), result)
	if needsOffsets {
		writeAlignedGoFrame(out, entry, frame, arch, prefix, binding, result, args, goTypes)
		out.WriteString("}\n")
		return
	}
	out.WriteString("var frame struct {\n")
	if result != "" {
		fmt.Fprintf(out, "r%s\n", result)
	}
	for _, param := range params {
		fmt.Fprintln(out, param)
	}
	out.WriteString("}\n")
	for i, arg := range args {
		fmt.Fprintf(out, "frame.%s = %s\n", arg, arg)
		writeGoValueCanonicalization(out, "frame."+arg, entry.definition.Params[i].Typ, arch, 0)
	}
	fmt.Fprintf(out, "var pin %sRuntime.Pinner\npin.Pin(&frame)\ndefer pin.Unpin()\n", prefix)
	fmt.Fprintf(out, "%s(%sUnsafe.Pointer(&frame))\n", binding, prefix)
	if result != "" {
		writeGoValueCanonicalization(out, "frame.r", entry.definition.Result, arch, 0)
		out.WriteString("return frame.r\n")
	}
	out.WriteString("}\n")
}

// C can require stricter alignment than any field in Go. Keep the original
// byte allocation pinned and copy values at verified C member offsets.
func writeAlignedGoFrame(out *strings.Builder, entry goNativeBinding, frame *frontend.CRecord, arch, prefix, binding, result string, args, goTypes []string) {
	unsafeName := prefix + "Unsafe"
	fmt.Fprintf(out, "var storage [%d]byte\n", frame.Bytes+frame.Alignment-1)
	fmt.Fprintf(out, "start := %s.Pointer(&storage[0])\n", unsafeName)
	fmt.Fprintf(out, "var pin %sRuntime.Pinner\npin.Pin(start)\ndefer pin.Unpin()\n", prefix)
	fmt.Fprintf(out, "base := %s.Add(start, -uintptr(start)&%d)\n", unsafeName, frame.Alignment-1)
	offset := 0
	if result != "" {
		offset = 1
	}
	for i, arg := range args {
		member := frame.Fields[i+offset]
		writeGoValueCanonicalization(out, arg, entry.definition.Params[i].Typ, arch, 0)
		writeGoFrameSizeCheck(out, unsafeName, arg, member.Typ.Size())
		fmt.Fprintf(out, "*(*%s)(%s.Add(base, %d)) = %s\n", goTypes[i], unsafeName, member.Offset, arg)
	}
	fmt.Fprintf(out, "%s(base)\n", binding)
	if result != "" {
		member := frame.Fields[0]
		fmt.Fprintf(out, "r := *(*%s)(%s.Add(base, %d))\n", strings.TrimSpace(result), unsafeName, member.Offset)
		writeGoFrameSizeCheck(out, unsafeName, "r", member.Typ.Size())
		writeGoValueCanonicalization(out, "r", entry.definition.Result, arch, 0)
		out.WriteString("return r\n")
	}
}

func writeGoFrameSizeCheck(out *strings.Builder, unsafeName, value string, size int) {
	fmt.Fprintf(out, "var _ [%d-int(%s.Sizeof(%s))]byte\nvar _ [int(%s.Sizeof(%s))-%d]byte\n", size, unsafeName, value, unsafeName, value, size)
}

// Canonicalize fields that C may copy without reading, including unused
// storage bits in bit-precise integers and padding in x87 long doubles.
func writeGoValueCanonicalization(out *strings.Builder, expr string, typ frontend.CType, arch string, depth int) {
	switch {
	case typ.BitPrecise:
		if shift := typ.MachineBits() - typ.Width; shift > 0 {
			fmt.Fprintf(out, "%s = %s << %d >> %d\n", expr, expr, shift, shift)
		}
	case arch == "amd64" && typ.IsLongDouble():
		fmt.Fprintf(out, "clear(%s[10:])\n", expr)
	case arch == "amd64" && typ.IsComplex() && typ.ComplexComponent().IsLongDouble():
		fmt.Fprintf(out, "clear(%s[10:16])\nclear(%s[26:])\n", expr, expr)
	case typ.IsRecord():
		if goOpaqueRecord(typ.Record) {
			return
		}
		names := goAggregateFieldNames(typ.Record)
		for i, field := range typ.Record.Fields {
			writeGoValueCanonicalization(out, expr+"."+names[i], field.Typ, arch, depth)
		}
	case typ.IsArray():
		index := fmt.Sprintf("i%d", depth)
		var body strings.Builder
		writeGoValueCanonicalization(&body, expr+"["+index+"]", *typ.Elem, arch, depth+1)
		if body.Len() != 0 {
			fmt.Fprintf(out, "for %s := range %s {\n%s}\n", index, expr, body.String())
		}
	}
}
