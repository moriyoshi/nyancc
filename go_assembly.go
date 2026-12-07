package nyancc

import (
	"encoding/binary"
	"fmt"
	"go/token"
	"sort"
	"strings"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// EmitGoAssembly generates a Go declaration and Go assembler source for a
// single externally defined C function. Calls to static helpers can be
// inlined into the generated leaf body. The signature may use scalar
// integers, pointers, float, double, and a void result. Pointers are represented
// as uintptr and are not tracked by Go's garbage collector. Callers must keep
// their storage alive and stable across the call; Go heap objects must be pinned,
// and pointers to Go stack storage must not be passed. C code must not store Go
// pointers where a Go write barrier is required. Signatures support at most six
// parameters on amd64 and eight on arm64 for a direct Go assembly entry.
// Compile both files together in the named Go package. See
// EmitGoAssemblyPackageUnits for entries that need native calls.
func EmitGoAssembly(source TranslationUnit, spec compile.TargetSpec, packageName, functionName string) (declaration, assembly string, err error) {
	return emitGoAssemblyPackage([]TranslationUnit{source}, spec, packageName, map[string]string{"": functionName}, true)
}

// EmitGoAssemblyPackage generates a Go declaration file and one Go assembler
// file for the selected externally defined C functions. exports maps C names
// to distinct Go names. A nil map selects all extern "Go" definitions, using
// their C names as Go names. Entries share the translation unit's static data.
// See EmitGoAssemblyPackageUnits for native calls and argument limits.
func EmitGoAssemblyPackage(source TranslationUnit, spec compile.TargetSpec, packageName string, exports map[string]string) (declaration, assembly string, err error) {
	return emitGoAssemblyPackage([]TranslationUnit{source}, spec, packageName, exports, false)
}

// EmitGoAssemblyPackageUnits links C translation units and generates Go
// declarations and assembly for the selected external definitions and their
// reachable code and data. Static functions and data retain translation-unit
// scope. Leaf entries use the Go ABI. If an entry needs native calls or stack
// arguments, the package uses PureGo on Linux to enter the linked C ABI code
// on the native stack.
// The native path also supports static objects with extended alignment.
// Entries can be called from variable initializers in the generated package.
// The same native path supports compatible by-value structs and unions, complex
// floating values, and bit-precise integers in fixed and variadic signatures. See
// EmitSysoPackage for the long double representation and supported
// variadic argument types. Variadic arguments use C default promotions.
// Recursive calls use the available native thread stack.
// Defined C thread-local objects use glibc pthread storage on Linux. Repeated
// Go calls that must use the same C thread state should lock the OS thread.
// Hosted units can call the supported Linux C library functions. The package
// resolves required native libraries during initialization, including libatomic
// for wide atomic operations. Other external symbols require a system-linked
// object or .syso package.
// A nil exports map selects definitions marked extern "Go" in any unit.
func EmitGoAssemblyPackageUnits(sources []TranslationUnit, spec compile.TargetSpec, packageName string, exports map[string]string) (declaration, assembly string, err error) {
	return emitGoAssemblyPackage(sources, spec, packageName, exports, false)
}

func emitGoAssemblyPackage(sources []TranslationUnit, spec compile.TargetSpec, packageName string, exports map[string]string, single bool) (declaration, assembly string, err error) {
	if !token.IsIdentifier(packageName) || packageName == "_" {
		return "", "", fmt.Errorf("invalid Go package name")
	}
	target, err := newGoOutputTarget(spec)
	if err != nil {
		return "", "", err
	}
	arch := target.Architecture()
	if arch != "amd64" && arch != "arm64" {
		return "", "", fmt.Errorf("Go assembly generation supports amd64 and arm64 only")
	}
	units := make([]*frontend.IntTranslationUnit, 0, len(sources))
	hosted := false
	for i, source := range sources {
		unit, err := translateIntUnitForTarget(source, arch)
		if err != nil {
			if source.Options.Name == "" && len(sources) > 1 {
				return "", "", fmt.Errorf("translation unit %d: %w", i+1, err)
			}
			return "", "", err
		}
		units = append(units, unit)
		hosted = hosted || source.Options.Hosted
	}
	if err := rejectGoABIUnits(units, "go-asm"); err != nil {
		return "", "", err
	}
	exitRegistration := libraryDefinition{
		accepts: func(name string) bool { return name == "atexit" || name == "at_quick_exit" },
		source:  goAssemblyExitImplementation,
		name:    "<nyancc/goasm_exit.c>",
	}
	linked, libraryFunctions, err := linkObjectUnits(units, arch, hosted, exitRegistration, unwindGoLibrary)
	if err != nil {
		return "", "", err
	}
	functions := make(map[string]frontend.LinkedIntFunction)
	inlineFunctions := make(map[string]*frontend.IntFunction)
	for _, fn := range linked.Functions {
		inlineFunctions[fn.Symbol] = fn.Definition
		if linked.Exports[fn.Definition.Name] == fn.Symbol && !libraryFunctions[fn.Symbol] {
			functions[fn.Definition.Name] = fn
		}
	}
	if single {
		if len(functions) != 1 {
			return "", "", fmt.Errorf("Go assembly requires exactly one external function")
		}
		for cName := range functions {
			exports = map[string]string{cName: exports[""]}
		}
	} else if exports == nil {
		exports = make(map[string]string, len(linked.GoExports))
		for name, marked := range linked.GoExports {
			if marked {
				exports[name] = name
			}
		}
	}
	if len(exports) == 0 {
		return "", "", fmt.Errorf("Go assembly requires at least one entry function")
	}
	keys := make([]string, 0, len(exports))
	goNames := make(map[string]bool, len(exports))
	for cName, goName := range exports {
		if !token.IsIdentifier(goName) || goName == "_" || goName == "init" || !token.IsIdentifier(cName) || cName == "_" {
			return "", "", fmt.Errorf("invalid C or Go function name")
		}
		if goNames[goName] {
			return "", "", fmt.Errorf("duplicate Go function name %q", goName)
		}
		goNames[goName] = true
		keys = append(keys, cName)
	}
	sort.Strings(keys)
	for _, cName := range keys {
		fn, ok := functions[cName]
		if !ok {
			return "", "", fmt.Errorf("Go assembly entry %q is not an external definition", cName)
		}
		if packageName == "main" && exports[cName] == "main" {
			def := fn.Definition
			if !def.Result.IsVoid() || len(def.Params) != 0 || def.Variadic {
				return "", "", fmt.Errorf("Go assembly main function must have no parameters or results")
			}
		}
	}
	// Package-level function names shadow predeclared types throughout all
	// generated declarations, including signatures of other entries.
	for _, cName := range keys {
		def := functions[cName].Definition
		types := []frontend.CType{def.Result}
		for _, param := range def.Params {
			types = append(types, param.Typ)
		}
		for _, typ := range types {
			if scalar, ok := goAssemblyType(typ); ok && goNames[scalar.goType] {
				return "", "", fmt.Errorf("Go assembly function name %q shadows a type used in entry %s", scalar.goType, cName)
			}
		}
	}
	decl, asm, directErr := emitDirectGoAssembly(linked, target, packageName, keys, exports, functions, inlineFunctions)
	if directErr == nil {
		return decl, asm, nil
	}
	decl, asm, err = emitForeignGoAssembly(linked, target, packageName, keys, exports, functions)
	if err != nil {
		return "", "", fmt.Errorf("%w\nC ABI entry: %w", directErr, err)
	}
	return decl, asm, nil
}

func emitDirectGoAssembly(linked *frontend.LinkedIntProgram, target compile.Target, packageName string, keys []string, exports map[string]string, functions map[string]frontend.LinkedIntFunction, inlineFunctions map[string]*frontend.IntFunction) (string, string, error) {
	arch := target.Architecture()
	names := goAssemblyDataNames(linked.Objects)
	var roots []string
	var decl, out strings.Builder
	fmt.Fprintf(&decl, "package %s\n\n", packageName)
	out.WriteString("#include \"textflag.h\"\n#include \"funcdata.h\"\n\n")
	for _, cName := range keys {
		def, functionName := functions[cName].Definition, exports[cName]
		if def.Variadic {
			return "", "", fmt.Errorf("direct Go assembly entry %s requires a fixed parameter list", cName)
		}
		if len(def.Params) > abi.MaxArgumentsFor(arch) {
			return "", "", fmt.Errorf("direct Go assembly entry %s exceeds the parameter limit", cName)
		}
		signature, loads, store, argSize, err := goAssemblySignature(def, arch, packageName, functionName)
		if err != nil {
			return "", "", fmt.Errorf("%s: %w", cName, err)
		}
		decl.WriteString(strings.TrimPrefix(signature, "package "+packageName+"\n\n"))
		lowered, err := lowerIntFunctionBody(def, linked.Targets, linked.ObjectTargets, arch, false, nil, false, nil, &inlineAssembly{functions: inlineFunctions, active: map[*frontend.IntFunction]bool{def: true}})
		if err != nil {
			return "", "", fmt.Errorf("lower %s: %w", cName, err)
		}
		if lowered.calls {
			if def.HasCleanup {
				return "", "", fmt.Errorf("Go assembly requires a leaf function: %s (it has a cleanup or defer scope whose call is not inlined; a direct Go assembly function cannot contain a call)", cName)
			}
			return "", "", fmt.Errorf("Go assembly requires a leaf function: %s", cName)
		}
		compiled, err := compile.Lower(target, lowered.program, compile.Func{ABI: abi.Go, Context: compile.ContextExternal})
		if err != nil {
			return "", "", fmt.Errorf("compile %s: %w", cName, err)
		}
		report := compiled.Report()
		if report.StackBytes() != 0 || report.HasFunctionCalls() || report.HasSystemCalls() {
			return "", "", fmt.Errorf("Go assembly requires leaf machine code with a fixed stack pointer")
		}
		template, err := compiled.Template()
		if err != nil {
			return "", "", err
		}
		frame, setup, err := goAssemblyWorkspace(arch, report)
		if err != nil {
			return "", "", err
		}
		flags := "0"
		if report.WorkspaceBytes() == 0 {
			flags = "NOSPLIT"
		}
		fmt.Fprintf(&out, "TEXT ·%s(SB), %s, $%d-%d\n", functionName, flags, frame, argSize)
		if frame != 0 {
			out.WriteString("\tNO_LOCAL_POINTERS\n")
		}
		out.WriteString(setup)
		out.WriteString(loads)
		fmt.Fprintf(&out, "\tCALL %s_nyancc_leaf<>(SB)\n", functionName)
		out.WriteString(store)
		out.WriteString("\tRET\n\n")
		fmt.Fprintf(&out, "TEXT %s_nyancc_leaf<>(SB), NOSPLIT|NOFRAME, $0-0\n", functionName)
		if err := writeGoAssemblyBody(&out, arch, template, names); err != nil {
			return "", "", fmt.Errorf("%s: %w", cName, err)
		}
		for _, reloc := range template.Relocations() {
			roots = append(roots, reloc.Symbol)
		}
		out.WriteString("\tRET\n\n")
	}
	_, objects, err := goAssemblyReachable(linked, nil, roots)
	if err != nil {
		return "", "", err
	}
	data, err := goAssemblyData(objects, names, nil)
	if err != nil {
		return "", "", err
	}
	out.WriteString(data)
	return decl.String(), out.String(), nil
}

func writeGoAssemblyBody(out *strings.Builder, arch string, template *execution.Template, names map[string]string) error {
	relocs := template.Relocations()
	bindings := make(execution.Symbols, len(relocs))
	for _, r := range relocs {
		bindings[r.Symbol] = 1
	}
	code, err := template.Bytes(bindings)
	if err != nil {
		return err
	}
	if arch == "amd64" && (len(code) == 0 || code[len(code)-1] != 0xc3) || arch == "arm64" && (len(code) < 4 || len(code)%4 != 0 || binary.LittleEndian.Uint32(code[len(code)-4:]) != 0xd65f03c0) {
		return fmt.Errorf("Go assembly requires a plain return")
	}
	return writeGoAssemblyCode(out, arch, code, relocs, names, nil)
}

func writeGoAssemblyCode(out *strings.Builder, arch string, code []byte, relocs []machine.Relocation, names map[string]string, indirect map[string]bool) error {
	if len(code) == 0 || arch == "arm64" && len(code)%4 != 0 {
		return fmt.Errorf("invalid %s Go assembly machine code size", arch)
	}
	pos := 0
	for _, r := range relocs {
		if r.NeedsCodeBase() || names[r.Symbol] == "" {
			return fmt.Errorf("Go assembly cannot resolve symbol %q within the emitted package", r.Symbol)
		}
		if r.Offset < pos || r.Offset >= len(code) || arch == "arm64" && r.Offset%4 != 0 {
			return fmt.Errorf("invalid Go assembly relocation offset for %q", r.Symbol)
		}
		writeGoAssemblyBytes(out, arch, code[pos:r.Offset])
		var width int
		if arch == "amd64" {
			width = 10
			if r.Encoding != machine.RelocAMD64Immediate || len(code)-r.Offset < width || code[r.Offset]&^byte(1) != 0x48 || code[r.Offset+1]&0xf8 != 0xb8 {
				return fmt.Errorf("invalid amd64 Go assembly symbol load for %q", r.Symbol)
			}
			regs := [...]string{"AX", "CX", "DX", "BX", "SP", "BP", "SI", "DI", "R8", "R9", "R10", "R11", "R12", "R13", "R14", "R15"}
			reg := regs[(code[r.Offset]&1)<<3|code[r.Offset+1]&7]
			// Both RIP-relative instructions are seven bytes. Preserve following PCs.
			load := "LEAQ"
			if indirect[r.Symbol] {
				load = "MOVQ"
			}
			fmt.Fprintf(out, "\t%s %s<>(SB), %s\n", load, names[r.Symbol], reg)
			writeGoAssemblyBytes(out, arch, []byte{0x0f, 0x1f, 0x00})
		} else {
			width = 16
			if r.Encoding != machine.RelocARM64WideMoves || len(code)-r.Offset < width {
				return fmt.Errorf("invalid arm64 Go assembly symbol load for %q", r.Symbol)
			}
			reg := binary.LittleEndian.Uint32(code[r.Offset:]) & 31
			// MOVD of a local address expands to ADRP and ADD.
			fmt.Fprintf(out, "\tMOVD $%s<>(SB), R%d\n", names[r.Symbol], reg)
			if indirect[r.Symbol] {
				fmt.Fprintf(out, "\tMOVD (R%d), R%d\n", reg, reg)
			} else {
				out.WriteString("\tWORD $0xd503201f\n")
			}
			out.WriteString("\tWORD $0xd503201f\n")
		}
		pos = r.Offset + width
	}
	writeGoAssemblyBytes(out, arch, code[pos:])
	return nil
}

func writeGoAssemblyBytes(out *strings.Builder, arch string, code []byte) {
	if arch == "amd64" {
		for _, b := range code {
			fmt.Fprintf(out, "\tBYTE $0x%02x\n", b)
		}
		return
	}
	for i := 0; i < len(code); i += 4 {
		fmt.Fprintf(out, "\tWORD $0x%08x\n", binary.LittleEndian.Uint32(code[i:]))
	}
}

func goAssemblyWorkspace(arch string, report abi.Report) (frame int, setup string, err error) {
	if report.WorkspaceBytes() == 0 {
		if arch == "arm64" {
			frame = 16
		}
		return frame, "", nil
	}
	alignment := report.WorkspaceAlignment()
	if alignment <= 0 || alignment&(alignment-1) != 0 {
		return 0, "", fmt.Errorf("invalid NyanJIT workspace alignment %d", alignment)
	}
	frame = goAssemblyAlign(report.WorkspaceBytes()+alignment-1, 16)
	switch arch {
	case "amd64":
		setup = fmt.Sprintf("\tLEAQ work-%d(SP), R10\n\tADDQ $%d, R10\n\tANDQ $%d, R10\n", frame, alignment-1, -alignment)
	case "arm64":
		setup = fmt.Sprintf("\tMOVD $work-%d(SP), R8\n\tADD $%d, R8\n\tAND $%d, R8\n", frame, alignment-1, -alignment)
	}
	return frame, setup, nil
}
