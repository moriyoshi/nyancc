package nyancc

import (
	"debug/elf"
	"fmt"
	"slices"
	"strings"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// EmitObject translates one C source file to a Linux ELF64 relocatable object
// for amd64 or arm64. C entries use the platform ABI. Go entries use the Go
// register convention and must be stackless leaves after internal helper
// inlining. The object preserves external references for a system linker.
func EmitObject(source TranslationUnit, spec compile.TargetSpec, convention abi.Flavor) ([]byte, error) {
	return EmitObjectUnits([]TranslationUnit{source}, spec, convention)
}

// EmitObjectUnits links C translation units into one relocatable Linux ELF
// object, keeping internal definitions private to their units. External
// references may be resolved later by a system linker.
func EmitObjectUnits(sources []TranslationUnit, spec compile.TargetSpec, convention abi.Flavor) ([]byte, error) {
	return emitObjectUnits(sources, spec, convention, objectPlatformEntry)
}

// EmitGoSystemStackObject is the single-translation-unit form of
// EmitGoSystemStackObjectUnits.
func EmitGoSystemStackObject(source TranslationUnit, spec compile.TargetSpec) ([]byte, error) {
	return EmitGoSystemStackObjectUnits([]TranslationUnit{source}, spec)
}

// EmitGoSystemStackObjectUnits emits Linux ELF64 Go register ABI entries on
// amd64 and arm64. It selects extern "Go" definitions, or all externally
// linked definitions if none are marked. Callers must already be on a
// native/system stack aligned for platform C calls. A Go application can
// enter through a C ABI bridge reached via cgo or PureGo. Use EmitGoAssembly
// or EmitSysoPackage for generated wrappers callable from ordinary Go code.
//
// Entry signatures are nonvariadic. Go values use the corresponding
// fixed-width scalar types and complex64 or complex128. A C struct maps to a
// Go struct with corresponding fields in declaration order. Fixed-size array
// fields map to Go arrays. Unions, structs with bit-fields or anonymous
// members, and extended floating-point types map to [sizeof(C type)]byte.
// ABIInternal assigns arguments and results to Go registers and stack slots.
// The entries can use stack storage and call native code. Within this object,
// C code and C function pointers use platform C ABI bodies. Link translation
// units together to share the private C bodies behind Go entry symbols. Other
// external definitions and references use the platform C ABI.
func EmitGoSystemStackObjectUnits(sources []TranslationUnit, spec compile.TargetSpec) ([]byte, error) {
	return emitObjectUnits(sources, spec, abi.Go, objectGoSystemStackEntry)
}

type objectEntryMode uint8

const (
	objectPlatformEntry objectEntryMode = iota
	objectGoSystemStackEntry
	objectFreestandingEntry
)

func emitObjectUnits(sources []TranslationUnit, spec compile.TargetSpec, convention abi.Flavor, entry objectEntryMode) ([]byte, error) {
	if convention != abi.C && convention != abi.Go {
		return nil, fmt.Errorf("unsupported entry calling convention %v", convention)
	}
	if len(sources) == 0 {
		return nil, fmt.Errorf("no C translation units")
	}
	target, err := newObjectTarget(spec)
	if err != nil {
		return nil, err
	}
	arch := target.Architecture()
	object, err := newELFObject(arch)
	if err != nil {
		return nil, err
	}
	object.ehFrame = !slices.ContainsFunc(sources, func(source TranslationUnit) bool { return source.Options.NoUnwindTables })
	if entry == objectFreestandingEntry {
		sources = append(slices.Clone(sources), freestandingTLSUnit(arch))
	}
	var additional []libraryDefinition
	if entry == objectGoSystemStackEntry {
		// Go entries have no section of chain code: the conservative build.
		additional = append(additional, unwindGoLibrary)
	}
	linked, libraryFunctions, err := linkObjectSources(sources, arch, "object", convention == abi.C || entry == objectGoSystemStackEntry, additional...)
	if err != nil {
		return nil, err
	}
	// When the unwind library is linked (the program uses unwinding, or uses
	// setjmp, whose library calls into it) the function bodies of the program
	// go to the section whose bounds the library tests return addresses
	// against.
	for decl := range linked.ObjectTargets {
		if decl.Name == "__start_nyancc_text" || decl.Name == chainLowSymbol {
			linked.ChainSection = convention == abi.C && entry != objectGoSystemStackEntry
		}
	}
	object.libraryFunctions = libraryFunctions
	align := max(16, spec.LoopAlignment)
	switch entry {
	case objectGoSystemStackEntry:
		return emitGoSystemStackObject(object, linked, target, align)
	case objectFreestandingEntry:
		return emitFreestandingExecutableObject(object, linked, target, align)
	default:
		return emitLinkedObject(object, linked, target, convention, align)
	}
}

type objectDefinitions struct {
	types        map[string]elf.SymType
	defined      map[string]bool
	slots        map[string]string
	tlsAccessors map[string]string
}

func (d *objectDefinitions) reference(e *elfObject, name string) error {
	if d.defined[name] {
		return nil
	}
	typ, ok := d.types[name]
	if !ok {
		return fmt.Errorf("runtime symbol %q is unavailable in ELF object output", name)
	}
	e.addSymbol(name, typ, false, elfNull, 0, 0)
	d.defined[name] = true
	return nil
}

func (d *objectDefinitions) slot(e *elfObject, name string) string {
	if slot, ok := d.slots[name]; ok {
		return slot
	}
	slot := "$slot$" + name
	d.slots[name] = slot
	offset := e.addData(elfSlots, slot, true, frontend.NativeDataObject{Size: e.pointerBytes(), Align: e.pointerBytes()})
	e.addPointer(elfRelaSlots, offset, name, 0)
	return slot
}

func (d *objectDefinitions) codeReference(e *elfObject, name string, align int) (string, error) {
	if runtimeName := objectRuntimeSymbol(name); strings.HasPrefix(name, weakImportPrefix) && runtimeName != "" {
		if e.weakImports == nil {
			e.weakImports = make(map[string]bool)
		}
		e.weakImports[runtimeName] = true
	} else {
		if e.strongImports == nil {
			e.strongImports = make(map[string]bool)
		}
		e.strongImports[name] = true
	}
	if runtimeName := objectRuntimeSymbol(name); runtimeName != "" && !d.defined[name] {
		name = runtimeName
		if err := d.addRuntimeFunction(e, name); err != nil {
			return "", err
		}
	}
	if err := d.reference(e, name); err != nil {
		return "", err
	}
	switch d.types[name] {
	case elf.STT_FUNC:
		return d.slot(e, name), nil
	case elf.STT_TLS:
		accessor, ok := d.tlsAccessors[name]
		if !ok {
			if e.machine == elf.EM_X86_64 {
				if err := d.addRuntimeFunction(e, "__tls_get_addr"); err != nil {
					return "", err
				}
			}
			accessor = "$tls$" + name
			if err := e.addTLSAccessor(accessor, name, align); err != nil {
				return "", err
			}
			d.tlsAccessors[name] = accessor
		}
		return d.slot(e, accessor), nil
	default:
		return name, nil
	}
}

func (d *objectDefinitions) addRuntimeFunction(e *elfObject, name string) error {
	if typ, declared := d.types[name]; declared && typ != elf.STT_FUNC {
		return fmt.Errorf("runtime function %q conflicts with an object declaration", name)
	}
	d.types[name] = elf.STT_FUNC
	return d.reference(e, name)
}

// weakImportPrefix marks a libc function that the bundled library uses only if
// it is linked: the object refers to it with a weak undefined symbol, so an
// object with no libc to link against (a bare cross compiler) still links.
const weakImportPrefix = "__nyancc_weak_"

// Lowering uses private names for library helpers so the JIT can bind them
// independently. ELF passes their native names to the system linker.
func objectRuntimeSymbol(name string) string {
	switch name {
	case vlaAllocSymbol:
		return "posix_memalign"
	case vlaFreeSymbol:
		return "free"
	case vlaZeroSymbol:
		return "memset"
	case vlaAbortSymbol:
		return "abort"
	case frontend.FenvGetRoundSymbol:
		return "fegetround"
	case frontend.FenvSetRoundSymbol:
		return "fesetround"
	}
	if weak, ok := strings.CutPrefix(name, weakImportPrefix); ok {
		return weak
	}
	if legacy, ok := strings.CutPrefix(name, "__nyancc_legacy_"); ok {
		if isC23NarrowScanner(legacy) || isC23WideScanner(legacy) {
			return "__isoc99_" + legacy
		}
		if isC23IntegerConversion(legacy) || isC23Printer(legacy) {
			return legacy
		}
	}
	if native, ok := strings.CutPrefix(name, libgccBuiltinSymbol("")); ok {
		return native
	}
	if native, ok := strings.CutPrefix(name, atomicRuntimeSymbol("")); ok {
		return native
	}
	return ""
}

// The bounds of nyancc_text in a freestanding object (library/unwind.c).
const (
	chainLowSymbol  = "__nyancc_chain_lo"
	chainHighSymbol = "__nyancc_chain_hi"
)

type objectFunction struct {
	name     string
	internal bool
	template *execution.Template
	code     []byte
	relocs   []machine.Relocation
	// encoded caches the bytes of template once the frame check has made them.
	encoded []byte
	// chain: the body of a function of the program, which belongs to the
	// section of code that takes part in the unwind chain.
	chain bool
	// frame is the call frame table of the function, or why it has none.
	frame objectFrame
}

func emitLinkedObject(e *elfObject, linked *frontend.LinkedIntProgram, target compile.Target, convention abi.Flavor, align int) ([]byte, error) {
	functions, err := compileObjectFunctions(linked, target, convention)
	if err != nil {
		return nil, err
	}
	return writeLinkedObject(e, linked, functions, align)
}

func writeLinkedObject(e *elfObject, linked *frontend.LinkedIntProgram, functions []objectFunction, align int) ([]byte, error) {
	types := make(map[string]elf.SymType)
	defined := make(map[string]bool)
	for _, name := range linked.Targets {
		types[name] = elf.STT_FUNC
	}
	for decl, name := range linked.ObjectTargets {
		if decl.ThreadLocal {
			types[name] = elf.STT_TLS
		} else {
			types[name] = elf.STT_OBJECT
		}
	}
	for _, obj := range linked.Objects {
		defined[obj.Symbol] = true
	}
	for _, fn := range functions {
		types[fn.name], defined[fn.name] = elf.STT_FUNC, true
	}
	defs := objectDefinitions{types: types, defined: defined, slots: make(map[string]string), tlsAccessors: make(map[string]string)}
	if linked.ChainSection {
		// The section is never empty, so the linker always defines its bounds.
		// A freestanding object defines the bounds itself, below.
		if !linked.Hosted {
			for _, name := range []string{chainLowSymbol, chainHighSymbol} {
				types[name], defined[name] = elf.STT_OBJECT, true
			}
		}
		pad := []byte{0xcc} // int3
		if e.machine == elf.EM_AARCH64 {
			pad = []byte{0x00, 0x00, 0x20, 0xd4} // brk #0
		}
		if err := e.addTextIn(elfChain, "$nyancc$chain$pad", true, pad, 4, nil, objectFrame{reason: "padding that is never executed"}); err != nil {
			return nil, err
		}
	}
	for _, fn := range functions {
		code, relocs, err := fn.machineCode()
		if err != nil {
			return nil, fmt.Errorf("encode %s: %w", fn.name, err)
		}
		for i, r := range relocs {
			if r.NeedsCodeBase() {
				continue // the function's own code or literal pool
			}
			resolved, err := defs.codeReference(e, r.Symbol, align)
			if err != nil {
				return nil, fmt.Errorf("emit %s: %w", fn.name, err)
			}
			relocs[i].Symbol = resolved
		}
		section := elfText
		if fn.chain {
			section = elfChain
		}
		if err := e.addTextIn(section, fn.name, fn.internal, code, align, relocs, fn.frame); err != nil {
			return nil, err
		}
	}
	if linked.ChainSection && !linked.Hosted {
		e.addSymbol(chainLowSymbol, elf.STT_OBJECT, true, elfChain, 0, 0)
		e.addSymbol(chainHighSymbol, elf.STT_OBJECT, true, elfChain, uint64(len(e.sections[elfChain].bytes)), 0)
	}
	data, err := frontend.InitializeCObjects(linked.Objects, linked.ObjectTargets, linked.Targets)
	if err != nil {
		return nil, err
	}
	for _, obj := range linked.Objects {
		image := data[obj.Symbol]
		zero := len(image.Contents) == 0 && len(image.Addresses) == 0
		section, relocSection := uint16(elfData), elfRelaData
		if obj.Declaration.ReadOnly() {
			// Read-only data. An address in it needs a dynamic relocation in a
			// PIE; .data.rel.ro is made read-only by the linker after
			// relocation (RELRO), .rodata is read-only from the start.
			section, relocSection = elfRodata, elfRelaRodata
			if len(image.Addresses) != 0 && !e.absoluteRodata {
				section, relocSection = elfSlots, elfRelaSlots
			}
		} else if obj.Declaration.ThreadLocal {
			section, relocSection = elfTData, elfRelaTData
			if zero {
				section = elfTBSS
			}
		} else if zero {
			section = elfBSS
		}
		offset := e.addData(section, obj.Symbol, obj.Declaration.Internal, image)
		for _, reloc := range image.Addresses {
			name := reloc.Symbol
			if runtimeName := objectRuntimeSymbol(name); reloc.Function && runtimeName != "" {
				name = runtimeName
				if err := defs.addRuntimeFunction(e, name); err != nil {
					return nil, err
				}
			}
			if e.strongImports == nil {
				e.strongImports = make(map[string]bool)
			}
			e.strongImports[name] = true
			if err := defs.reference(e, name); err != nil {
				return nil, fmt.Errorf("initializer for %s: %w", obj.Declaration.Name, err)
			}
			e.addPointer(relocSection, offset+uint64(reloc.Offset), name, reloc.Addend)
		}
	}
	return e.file()
}

// compileObjectFunctions emits platform machine bodies and their native call
// adapters. The consumer supplies the linker symbols and data storage.
func compileObjectFunctions(linked *frontend.LinkedIntProgram, target compile.Target, convention abi.Flavor) ([]objectFunction, error) {
	arch := target.Architecture()
	archABI, err := scalarCallABI(arch)
	if err != nil {
		return nil, err
	}
	var functions []objectFunction
	// Only internal definitions can be substituted without changing ELF symbol
	// interposition. Keep emitting them separately for address-taken uses.
	inlineFunctions := make(map[string]*frontend.IntFunction)
	if convention == abi.Go {
		for _, fn := range linked.Functions {
			if linked.Exports[fn.Definition.Name] != fn.Symbol {
				inlineFunctions[fn.Symbol] = fn.Definition
			}
		}
	}
	adapters := make(map[outboundCallShape]struct{})
	fenvOps := make(map[fenvOperation]struct{})
	longDoubleOps := make(map[longDoubleOperation]struct{})
	var signalFence, frameCallUsed, memoryUsed, vlaUsed, syscallUsed bool
	for _, fn := range linked.Functions {
		name := fn.Symbol
		def := fn.Definition
		internal := linked.Exports[def.Name] != name
		capture := def.Variadic || recordSignature(def.Result, def.Params) || convention == abi.C && len(def.Params) > min(archABI.gpRegisters, abi.MaxArguments())
		if convention == abi.Go && capture {
			return nil, fmt.Errorf("emit %s: Go object entries require scalar, nonvariadic signatures", def.Name)
		}
		var inline *inlineAssembly
		if convention == abi.Go {
			inline = &inlineAssembly{functions: inlineFunctions, active: map[*frontend.IntFunction]bool{def: true}}
		}
		lowered, err := lowerIntFunctionBody(def, linked.Targets, linked.ObjectTargets, arch, capture, nil, convention == abi.C, nil, inline)
		if err != nil {
			return nil, fmt.Errorf("lower %s: %w", def.Name, err)
		}
		capture = lowered.capturePlan != nil
		if lowered.incoming != nil && lowered.incoming.sret {
			// The callee removes the hidden result pointer: the body is the
			// ordinary cdecl function and the entry pops it (lower_cdecl32.go).
			if def.Variadic && !def.Result.IsLongDouble() {
				return nil, fmt.Errorf("emit %s: not yet supported on 386: variadic functions that return a structure", def.Name)
			}
			body := "$body$" + name
			wrapper := sretWrapper386
			if def.Result.IsLongDouble() {
				wrapper = ldWrapper386
			}
			code, relocs, frame := wrapper(body, lowered.incoming.words())
			functions = append(functions, objectFunction{name: name, internal: internal, code: code, relocs: relocs, frame: frame})
			name, internal = body, true
		}
		for shape := range lowered.outboundCalls {
			adapters[shape] = struct{}{}
		}
		for op := range lowered.fenvOps {
			fenvOps[op] = struct{}{}
		}
		for op := range lowered.longDoubleOps {
			longDoubleOps[op] = struct{}{}
		}
		signalFence = signalFence || lowered.signalFence
		memoryUsed = memoryUsed || lowered.memoryUsed
		vlaUsed = vlaUsed || lowered.vlaUsed
		syscallUsed = syscallUsed || lowered.syscallUsed
		if convention == abi.Go && lowered.jumps {
			return nil, fmt.Errorf("emit %s: setjmp, longjmp, the context functions and system calls are unavailable in Go object entries", def.Name)
		}
		config := compile.Func{ABI: convention, Context: compile.ContextExternal}
		if convention == abi.C {
			config.Stack = compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 1 << 20}
		} else if lowered.calls {
			return nil, fmt.Errorf("emit %s: Go object entries require leaf functions", def.Name)
		}
		compiled, err := compile.Lower(target, lowered.program, config)
		if err != nil {
			return nil, fmt.Errorf("compile %s: %w", def.Name, err)
		}
		report := compiled.Report()
		if convention == abi.Go && (report.StackBytes() != 0 || report.WorkspaceBytes() != 0 || report.HasFunctionCalls()) {
			return nil, fmt.Errorf("emit %s: Go object entries require no stack frame, workspace, or calls", def.Name)
		}
		template, err := compiled.Template()
		if err != nil {
			return nil, fmt.Errorf("encode %s: %w", def.Name, err)
		}
		if capture {
			body := "$body$" + name
			bodyInternal := true
			// A generated Go wrapper can provide the packed arguments directly.
			if packed := linked.GoPackedEntries[name]; packed != "" {
				body, bodyInternal = packed, false
			}
			entry, relocs, frame, err := encodeELFCEntryFrame(arch, body, lowered.capturePlan.result)
			if err != nil {
				return nil, fmt.Errorf("encode entry for %s: %w", def.Name, err)
			}
			functions = append(functions, objectFunction{name: name, internal: internal, code: entry, relocs: relocs, frame: frame})
			name, internal = body, bodyInternal
		}
		if lowered.frameBytes != 0 {
			storageBody := "$frame$" + name
			entry, err := frameEntryTemplate(target, config, frameEntryParams(def), lowered.results, name, storageBody, lowered.frameBytes)
			if err != nil {
				return nil, fmt.Errorf("generate frame entry for %s: %w", def.Name, err)
			}
			functions = append(functions, objectFunction{name: name, internal: internal, template: entry.template, frame: entry.frame})
			name, internal = storageBody, true
			frameCallUsed = true
		}
		functions = append(functions, objectFunction{name: name, internal: internal, template: template, chain: linked.ChainSection && (!def.Library || def.ChainCode), frame: unitFrame(compiled)})
	}
	if frameCallUsed {
		code, err := objectFrameCall(arch)
		if err != nil {
			return nil, err
		}
		functions = append(functions, objectFunction{name: frameCallSymbol, internal: true, code: code, frame: objectFrameCallFrame(arch, code)})
	}
	if arch == "386" && len(adapters) != 0 {
		for _, shape := range sortedShapes(adapters) {
			adapter := adapter386Code(shape.result.x87)
			functions = append(functions, objectFunction{name: outboundCallSymbol(shape), internal: true, code: adapter, frame: adapter386Frame(adapter)})
		}
		adapters = nil
	}
	if arch == "386" {
		functions = append(functions, longDoubleFunctions386(longDoubleOps)...)
		longDoubleOps = nil
	}
	stubs, err := outboundCallTemplates(arch, adapters, nil)
	if err != nil {
		return nil, err
	}
	strictStubs, err := fenvTemplates(target, fenvOps, compile.ContextExternal)
	if err != nil {
		return nil, err
	}
	stubs = append(stubs, strictStubs...)
	wideStubs, err := longDoubleTemplates(longDoubleOps)
	if err != nil {
		return nil, err
	}
	stubs = append(stubs, wideStubs...)
	var memoryHelpers []string
	if memoryUsed {
		memoryHelpers = append(memoryHelpers, objectMoveSymbol, objectZeroSymbol)
	}
	if vlaUsed && !linked.Hosted {
		vlaFunctions, err := objectVLAFunctions(target)
		if err != nil {
			return nil, err
		}
		functions = append(functions, vlaFunctions...)
		memoryHelpers = append(memoryHelpers, vlaZeroSymbol)
	}
	memoryStubs, err := objectMemoryTemplates(target, compile.ContextExternal, memoryHelpers...)
	if err != nil {
		return nil, err
	}
	stubs = append(stubs, memoryStubs...)
	if syscallUsed {
		stub, err := syscallStubTemplate(target, false)
		if err != nil {
			return nil, err
		}
		stubs = append(stubs, stub)
	}
	if signalFence {
		stub, err := atomicSignalFenceTemplate(target, compile.ContextExternal)
		if err != nil {
			return nil, fmt.Errorf("generate atomic signal fence: %w", err)
		}
		stubs = append(stubs, stub)
	}
	for _, stub := range stubs {
		functions = append(functions, objectFunction{name: stub.name, internal: true, template: stub.template, frame: stub.frame})
	}
	return functions, nil
}

func (fn objectFunction) machineCode() ([]byte, []machine.Relocation, error) {
	if fn.template == nil {
		return fn.code, fn.relocs, nil
	}
	if fn.encoded != nil {
		return fn.encoded, fn.relocations(), nil
	}
	relocs := fn.relocations()
	// Placeholder bindings preserve the instruction widths for the writer,
	// which will replace the symbol loads with linker relocations.
	bindings := make(execution.Symbols, len(relocs))
	codeBase := false
	for _, r := range relocs {
		if r.NeedsCodeBase() {
			codeBase = true
			continue
		}
		bindings[r.Symbol] = 1
	}
	if codeBase {
		// 386 literal pools and tables are addressed absolutely: link at
		// base 0 and let the writer relocate the field against the function.
		code, err := fn.template.LinkAt(bindings, 0)
		return code, relocs, err
	}
	code, err := fn.template.Bytes(bindings)
	return code, relocs, err
}

func (fn objectFunction) relocations() []machine.Relocation {
	if fn.template != nil {
		return fn.template.Relocations()
	}
	return fn.relocs
}
