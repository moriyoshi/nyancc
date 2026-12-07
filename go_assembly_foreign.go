package nyancc

import (
	"fmt"
	"go/format"
	"maps"
	"strings"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// The native call boundary switches off the movable goroutine stack before
// entering machine code with C frames. Only the address accessors are called
// using the Go assembler ABI.
func emitForeignGoAssembly(linked *frontend.LinkedIntProgram, target compile.Target, packageName string, keys []string, exports map[string]string, entries map[string]frontend.LinkedIntFunction) (string, string, error) {
	arch := target.Architecture()
	bindings := make([]goNativeBinding, 0, len(keys))
	for _, key := range keys {
		fn := entries[key]
		bindings = append(bindings, goNativeBinding{symbol: fn.Symbol, name: exports[key], definition: fn.Definition})
	}
	prefix := goNativePrefix(bindings)
	runtimeReady := prefix + "RuntimeReady"
	for i := range bindings {
		bindings[i].address = fmt.Sprintf("%sAddress%d", prefix, i)
	}
	decl, err := emitGoNativeBindings(linked, bindings, packageName, arch, prefix, runtimeReady, nil)
	if err != nil {
		return "", "", err
	}

	functions, err := compileObjectFunctions(linked, target, abi.C)
	if err != nil {
		return "", "", err
	}
	roots := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		roots = append(roots, binding.nativeSymbol())
	}
	functions, objects, err := goAssemblyReachable(linked, functions, roots)
	if err != nil {
		return "", "", err
	}
	imports, err := goAssemblyImports(linked, functions, objects, arch, prefix)
	if err != nil {
		return "", "", err
	}
	tlsFunctions, objects, err := goAssemblyThreadLocals(target, objects)
	if err != nil {
		return "", "", err
	}
	functions = append(functions, tlsFunctions...)
	names := goAssemblyDataNames(linked.Objects)
	if len(tlsFunctions) != 0 {
		names[tlsImageSymbol] = "nyancc_tls_image"
		names[goAssemblyTLSStateSymbol] = "nyancc_tls_state"
	}
	importSlots := make(map[string]string, len(imports))
	indirect := make(map[string]bool)
	for _, imp := range imports {
		alias := imp.slotSymbol()
		names[imp.symbol], names[alias] = imp.slot, imp.slot
		importSlots[imp.symbol] = alias
		if imp.object {
			indirect[imp.symbol] = true
		}
	}
	prepared, err := prepareGoAssemblyData(target, objects, functions, names, importSlots)
	if err != nil {
		return "", "", err
	}
	if prepared != nil {
		objects = prepared.objects
		functions = append(functions, prepared.functions...)
		maps.Copy(indirect, prepared.indirect)
	}
	text := make(map[string]string, len(functions))
	for i, fn := range functions {
		text[fn.name] = fmt.Sprintf("nyancc_native_%d", i)
	}
	if prepared != nil || len(tlsFunctions) != 0 || len(imports) != 0 {
		decl, err = appendGoAssemblyRuntimeInit(decl, prefix, runtimeReady, prepared != nil, len(tlsFunctions) != 0, imports)
		if err != nil {
			return "", "", err
		}
		publicNames := make(map[string]bool, len(bindings))
		for _, binding := range bindings {
			publicNames[binding.name] = true
		}
		if err := validateGoNativeBindingNames(decl, publicNames); err != nil {
			return "", "", err
		}
	} else {
		decl = fmt.Appendf(decl, "\nvar %s struct{}\n", runtimeReady)
	}
	data, err := goAssemblyData(objects, names, text)
	if err != nil {
		return "", "", err
	}
	var asm strings.Builder
	fmt.Fprintf(&asm, "//go:build linux && %s\n\n#include \"textflag.h\"\n\n", arch)
	for i, fn := range functions {
		slot := fmt.Sprintf("nyancc_slot_%d", i)
		fmt.Fprintf(&asm, "DATA %s<>+0(SB)/8, $%s<>(SB)\n", slot, text[fn.name])
		fmt.Fprintf(&asm, "GLOBL %s<>(SB), RODATA|NOPTR, $8\n", slot)
		names[fn.name] = slot
	}
	for _, imp := range imports {
		fmt.Fprintf(&asm, "GLOBL %s<>(SB), NOPTR, $8\n", imp.slot)
	}
	asm.WriteString("\n")
	for _, fn := range functions {
		code, relocs, err := fn.machineCode()
		if err != nil {
			return "", "", fmt.Errorf("encode %s: %w", fn.name, err)
		}
		fmt.Fprintf(&asm, "TEXT %s<>(SB), NOSPLIT|NOFRAME, $0-0\n", text[fn.name])
		if err := writeGoAssemblyCode(&asm, arch, code, relocs, names, indirect); err != nil {
			return "", "", fmt.Errorf("emit %s: %w", fn.name, err)
		}
		asm.WriteString("\n")
	}

	for _, binding := range bindings {
		writeGoAssemblyAddress(&asm, arch, binding.address, text[binding.nativeSymbol()])
	}
	if prepared != nil {
		writeGoAssemblyAddress(&asm, arch, prefix+"DataInitAddress", text[goAssemblyDataInitSymbol])
	}
	if len(tlsFunctions) != 0 {
		writeGoAssemblyTLSState(&asm, arch, prefix)
	}
	for _, imp := range imports {
		writeGoAssemblyAddress(&asm, arch, imp.accessor, imp.slot)
	}

	asm.WriteString(data)
	return string(decl), asm.String(), nil
}

func appendGoAssemblyRuntimeInit(decl []byte, prefix, runtimeReady string, dataInit, tls bool, imports []goAssemblyImport) ([]byte, error) {
	var out strings.Builder
	if dataInit {
		fmt.Fprintf(&out, "\nfunc %sDataInitAddress() (ret uintptr)\n", prefix)
	}
	if tls {
		fmt.Fprintf(&out, "\nfunc %sTLSState() (ret *[%d]uintptr)\n", prefix, tlsStateSlots)
	}
	for _, imp := range imports {
		fmt.Fprintf(&out, "\nfunc %s() (ret *uintptr)\n", imp.accessor)
	}
	fmt.Fprintf(&out, "\nvar %s = func() struct{} {\n", runtimeReady)
	if len(imports) != 0 {
		writeGoAssemblyImportInit(&out, prefix, imports)
	}
	if dataInit {
		fmt.Fprintf(&out, "\tvar initializeData func()\n\t%[1]sPureGo.RegisterFunc(&initializeData, %[1]sDataInitAddress())\n\tinitializeData()\n", prefix)
	}
	if tls {
		writeGoAssemblyTLSInit(&out, prefix)
	}
	out.WriteString("\treturn struct{}{}\n}()\n")
	return format.Source(append(decl, out.String()...))
}

func writeGoAssemblyAddress(out *strings.Builder, arch, name, symbol string) {
	fmt.Fprintf(out, "TEXT ·%s(SB), NOSPLIT|NOFRAME, $0-8\n", name)
	if arch == "amd64" {
		fmt.Fprintf(out, "\tLEAQ %s<>(SB), AX\n\tMOVQ AX, ret+0(FP)\n", symbol)
	} else {
		fmt.Fprintf(out, "\tMOVD $%s<>(SB), R0\n\tMOVD R0, ret+0(FP)\n", symbol)
	}
	out.WriteString("\tRET\n\n")
}
