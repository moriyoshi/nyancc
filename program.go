package nyancc

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/backend/goregister"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// TranslationUnit supplies a C source file and its virtual header environment.
type TranslationUnit struct {
	Source  string
	Options SourceOptions
}

// TLSRuntimeSymbolPrefix selects a caller-provided Linux pthread runtime for
// JIT thread-local storage. Supply the entire set in NativeSymbols.Functions:
// pthread_key_create, pthread_key_delete, pthread_getspecific,
// pthread_setspecific, pthread_mutex_init, pthread_mutex_destroy,
// pthread_mutex_lock, pthread_mutex_unlock, posix_memalign, memcpy, calloc,
// free, and abort. Use the same provider for the whole set. Its pthread keys
// must be 32 bits and its mutexes must fit in the runtime's 64-byte slot.
const TLSRuntimeSymbolPrefix = "c:tls:runtime:"

// Program owns a linked set of functions. Call and Close coordinate the
// lifetime of the functions and their internal call targets.
// On Linux with thread pidfds, the runtime can hold one close-on-exec file
// descriptor per thread-local storage allocation until reclamation or Close.
type Program struct {
	mu                        sync.RWMutex
	native                    *boundIntTemplates
	exports                   map[string]string
	captures                  map[string]capturedExport
	goSignatures              map[string]*frontend.CFunctionType
	mainArity                 int
	mainEntry                 string
	freestandingArity         int
	freestandingReturnsStatus bool
	closeRuntime              func() error
	ranges                    *chainRanges // the unwind library's code ranges (unwind_ranges.go)
	closed                    bool
	goRT                      *goProgramRuntime // <nyancc/go.h> (go_runtime.go), nil when the program does not use it
}

// CompileProgram translates and links functions and static objects from separate C
// translation units. Externally visible functions use the selected entry
// convention, with an additional Go entry for each extern "Go" definition.
// Calls between C functions use the platform C convention.
// Wide, variadic, and record Go entries receive a packed argument area from
// Program.
// The caller owns the resulting program and must close it.
func CompileProgram(sources []TranslationUnit, spec compile.TargetSpec, convention abi.Flavor) (*Program, error) {
	return CompileProgramWithSymbols(sources, spec, convention, NativeSymbols{})
}

// CompileProgramWithSymbols links C translation units and resolves external
// declarations from the caller's native symbol bindings and supported
// runtime libraries. Explicit bindings take precedence over runtime lookup.
// When all sources are freestanding, references to required string functions
// can use the same bundled definitions as freestanding object files.
func CompileProgramWithSymbols(sources []TranslationUnit, spec compile.TargetSpec, convention abi.Flavor, symbols NativeSymbols) (program *Program, err error) {
	if len(sources) == 0 {
		return nil, fmt.Errorf("no C translation units")
	}
	if convention != abi.C && convention != abi.Go {
		return nil, fmt.Errorf("unsupported entry calling convention %v", convention)
	}
	target, err := newIntTarget(spec)
	if err != nil {
		return nil, err
	}
	if symbols, err = withGoRuntimeSymbols(symbols); err != nil {
		return nil, err
	}
	units := make([]*frontend.IntTranslationUnit, 0, len(sources))
	var hostedSource bool
	for i, source := range sources {
		unit, err := translateIntUnitForTarget(source, target.Architecture())
		if err != nil {
			if name := source.Options.Name; name != "" && !strings.HasPrefix(err.Error(), name+":") {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
			if source.Options.Name != "" {
				return nil, err
			}
			return nil, fmt.Errorf("translation unit %d: %w", i+1, err)
		}
		units = append(units, unit)
		hostedSource = hostedSource || source.Options.Hosted
	}
	bindUnwindSafeLibrary(units, symbols)
	units, err = appendGoStub(units, target.Architecture())
	if err != nil {
		return nil, err
	}
	units, err = checkAsyncSignalSafetyMode(units, target.Architecture(), true)
	if err != nil {
		return nil, err
	}
	if hostedSource {
		bindSignalLibrary(units, symbols)
	}
	if !hostedSource {
		units, err = appendFreestandingStringLibrary(units, symbols, target.Architecture())
		if err != nil {
			return nil, err
		}
	}
	units, err = appendStandardLibrary(units, symbols, target.Architecture(), !hostedSource)
	if err != nil {
		return nil, err
	}
	mathLibrary := &complexMathLibrary{}
	threadLibrary := &threadsLibrary{}
	hosted := &hostedLibrary{arch: target.Architecture()}
	runtimeLibraries := []func() error{mathLibrary.close, threadLibrary.close, hosted.close}
	defer func() {
		if program == nil {
			if closeErr := closeRuntimeLibraries(runtimeLibraries); closeErr != nil {
				err = errors.Join(err, closeErr)
			}
		}
	}()
	var threadsUsed bool
	resolve := func(decl *frontend.IntFunctionDecl) (uintptr, error) {
		address, err := mathLibrary.resolve(decl)
		if address != 0 || err != nil {
			return address, err
		}
		address, err = mathLibrary.resolveFenv(decl, target.Architecture())
		if address != 0 || err != nil {
			return address, err
		}
		address, err = mathLibrary.resolveReal(decl, target.Architecture())
		if address != 0 || err != nil {
			return address, err
		}
		address, err = threadLibrary.resolve(decl, target.Architecture())
		threadsUsed = threadsUsed || address != 0
		if address != 0 || err != nil {
			return address, err
		}
		return hosted.resolveFunction(decl)
	}
	// The unwind library's table of code ranges (unwind_ranges.go) is bound
	// as an object of the program, and filled once the code is mapped.
	ranges := newChainRanges()
	runtimeLibraries = append(runtimeLibraries, ranges.close)
	var goRT *goProgramRuntime
	if goUnitsUseRuntime(units) {
		// A program that includes <nyancc/go.h> has a runtime even if it only
		// uses handles that the host made (go_host.go).
		goRT = newGoProgramRuntime()
		runtimeLibraries = append(runtimeLibraries, goRT.release)
	}
	resolveObject := func(decl *frontend.IntObjectDecl) (uintptr, error) {
		if decl.Name == frontend.UnwindRangesSymbol {
			return ranges.address(), nil
		}
		if decl.Name == goProgramSymbol {
			if goRT == nil {
				goRT = newGoProgramRuntime()
				runtimeLibraries = append(runtimeLibraries, goRT.release)
			}
			return goRT.address(), nil
		}
		return hosted.resolveObject(decl)
	}
	linked, err := frontend.LinkIntTranslationUnitsWithResolver(units, symbols, resolve, resolveObject)
	if err != nil {
		return nil, err
	}
	chainBodies := make(map[string]bool)

	data, err := frontend.InitializeCObjects(linked.Objects, linked.ObjectTargets, linked.Targets)
	if err != nil {
		return nil, err
	}
	tls, err := layoutThreadLocalObjects(linked.Objects, data)
	if err != nil {
		return nil, err
	}
	threadBound := threadsUsed || hosted.lookup != nil || mathLibrary.lookup != nil ||
		tls.size != 0 || len(linked.ExternalThreadLocals) != 0
	for symbol, address := range linked.ExternalThreadLocals {
		linked.ExternalFunctions[symbol] = address
	}
	var templates []intNativeTemplate
	var signalFence bool
	var vlaUsed bool
	var memoryUsed bool
	var syscallUsed bool
	outboundCalls := make(map[outboundCallShape]struct{})
	longDoubleOps := make(map[longDoubleOperation]struct{})
	wideBuiltins := make(map[string]struct{})
	atomicBuiltins := make(map[string]struct{})
	fenvOps := make(map[fenvOperation]struct{})
	var fenvRoundUsed bool
	exports := make(map[string]string, len(linked.Exports))
	captures := make(map[string]capturedExport)
	var goSignatures map[string]*frontend.CFunctionType
	if convention == abi.Go || len(linked.GoExports) != 0 || hasGoABIFunction(linked) {
		goSignatures = make(map[string]*frontend.CFunctionType, len(linked.Exports))
	}
	mainArity := -1
	freestandingArity := -1
	freestandingReturnsStatus := false
	arch, archErr := scalarCallABI(target.Architecture())
	for _, fn := range linked.Functions {
		if fn.Definition.Variadic && archErr != nil {
			return nil, fmt.Errorf("variadic function %s: %w", fn.Definition.Name, archErr)
		}
		capture := fn.Definition.Variadic || recordSignature(fn.Definition.Result, fn.Definition.Params) ||
			archErr == nil && len(fn.Definition.Params) > arch.gpRegisters
		var lowered loweredIntFunction
		var err error
		if fn.Definition.GoABI {
			lowered, err = lowerGoABIFunction(fn.Definition, linked, target.Architecture(), tls.offsets)
		} else {
			lowered, err = lowerIntFunctionEntry(fn.Definition, linked.Targets, linked.ObjectTargets, target.Architecture(), capture, tls.offsets)
		}
		if err != nil {
			if fn.Definition.GoABI {
				return nil, goABILowerError(fn.Definition, err)
			}
			return nil, fmt.Errorf("lower %s: %w", fn.Definition.Name, err)
		}
		capture = lowered.capturePlan != nil
		for call := range lowered.outboundCalls {
			outboundCalls[call] = struct{}{}
		}
		for op := range lowered.longDoubleOps {
			longDoubleOps[op] = struct{}{}
		}
		for builtin := range lowered.wideBuiltins {
			wideBuiltins[builtin] = struct{}{}
		}
		for builtin := range lowered.atomicBuiltins {
			atomicBuiltins[builtin] = struct{}{}
		}
		for op := range lowered.fenvOps {
			fenvOps[op] = struct{}{}
		}
		fenvRoundUsed = fenvRoundUsed || lowered.fenvRoundUsed
		signalFence = signalFence || lowered.signalFence
		vlaUsed = vlaUsed || lowered.vlaUsed
		syscallUsed = syscallUsed || lowered.syscallUsed
		memoryUsed = memoryUsed || lowered.memoryUsed
		if fn.Definition.GoABI {
			goSymbol := "go:" + fn.Symbol
			bodySymbol := goSymbol
			if fn.Definition.GoABICtx {
				bodySymbol += goABICtxSuffix
			}
			gt, err := compileGoABITemplate(target, lowered, fn.Definition, bodySymbol)
			if err != nil {
				return nil, err
			}
			templates = append(templates, gt)
			exported := linked.Exports[fn.Definition.Name] == fn.Symbol
			if exported && fn.Definition.GoABICtx {
				// The Go-visible entry makes the context and checks the status.
				wrapper, err := lowerGoABIWrapper(fn.Definition, bodySymbol)
				if err != nil {
					return nil, goABILowerError(fn.Definition, err)
				}
				vlaUsed = true
				wt, err := compileGoABITemplate(target, wrapper, fn.Definition, goSymbol)
				if err != nil {
					return nil, err
				}
				templates = append(templates, wt)
			}
			if exported {
				exports[fn.Definition.Name] = goSymbol
				goSignatures[fn.Definition.Name] = frontend.FunctionType(fn.Definition.Result, fn.Definition.Params, false).Function
			}
			continue
		}
		config := compile.Func{
			ABI:     abi.C,
			Context: compile.ContextForeign,
			Stack:   compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 4096},
		}
		bodySymbol := fn.Symbol
		if capture {
			bodySymbol = "c:body:" + fn.Symbol
		}
		if lowered.incoming != nil && lowered.incoming.sret {
			// 386: the body takes the hidden result pointer and leaves the
			// words to its caller; the entry returns as the psABI does.
			if fn.Definition.Variadic && !fn.Definition.Result.IsLongDouble() {
				return nil, fmt.Errorf("%s: not yet supported on 386: variadic functions that return a structure", fn.Definition.Name)
			}
			bodySymbol = "$body$" + fn.Symbol
			wrapper := sretWrapper386
			if fn.Definition.Result.IsLongDouble() {
				wrapper = ldWrapper386
			}
			code, relocs, frame := wrapper(bodySymbol, lowered.incoming.words())
			options := execution.CodeOptions{ABI: abi.C, Signature: wordSignature32(1), Foreign: true}
			templates = append(templates, intNativeTemplate{name: fn.Symbol, template: execution.NewTemplate(code, nil, relocs, options, goregister.Frame{}), frame: frame})
		}
		storageBody := bodySymbol
		if lowered.frameBytes != 0 {
			storageBody = "c:frame-body:" + fn.Symbol
			address := nativeFrameCallAddress()
			if address == 0 || target.Architecture() != runtime.GOARCH {
				return nil, fmt.Errorf("large native frame for %s requires a Linux %s host", fn.Definition.Name, target.Architecture())
			}
			linked.ExternalFunctions[frameCallSymbol] = address
			entry, err := frameEntryTemplate(target, config, frameEntryParams(fn.Definition), lowered.results, bodySymbol, storageBody, lowered.frameBytes)
			if err != nil {
				return nil, fmt.Errorf("generate native frame entry for %s: %w", fn.Definition.Name, err)
			}
			templates = append(templates, entry)
		}
		ct, err := compileIntTemplate(target, lowered, config, storageBody)
		if err != nil {
			return nil, fmt.Errorf("generate C ABI for %s: %w", fn.Definition.Name, err)
		}
		templates = append(templates, ct)
		if linked.UsesUnwind && (!fn.Definition.Library || fn.Definition.ChainCode) {
			chainBodies[ct.name] = true
		}
		if capture {
			templates = append(templates, intNativeTemplate{
				name: fn.Symbol, captureBody: bodySymbol, captureArch: target.Architecture(), captureResult: lowered.capturePlan.result,
			})
		}

		name := fn.Definition.Name
		if linked.Exports[name] != fn.Symbol {
			continue
		}
		if name == "_start" {
			freestandingArity, freestandingReturnsStatus = freestandingEntrySignature(fn.Definition, target.Architecture())
		}
		if name == "main" {
			mainArity = hostedMainArity(fn.Definition, target.Architecture())
		}
		// The bundled runtime helpers (__nyancc_ names: the unwind chain, the setjmp
		// support) are called by nyancc code only, never from Go: giving each a Go
		// entry would spend nyanjit's permanent per-process registration budget.
		goEntry := (convention == abi.Go && !strings.HasPrefix(name, "__nyancc_")) || linked.GoExports[name]
		if goEntry && lowered.incoming != nil && needsIncomingImage386(fn.Definition) {
			// 386: a Go entry cannot supply the incoming words of a record,
			// long double or variadic function (a managed body has no frame
			// address). Such a function stays callable from C code only.
			if linked.GoExports[name] {
				return nil, fmt.Errorf("go_abi entry %s: %w", name, unsupported386("Go entries of functions that take or return records, long double or complex values, or are variadic"))
			}
			goEntry = false
		}
		exports[name] = fn.Symbol
		if goEntry {
			goSignatures[name] = frontend.FunctionType(fn.Definition.Result, fn.Definition.Params, fn.Definition.Variadic).Function
		}
		if capture {
			entry := bodySymbol
			if goEntry {
				entry = "go:" + fn.Symbol
				signature := &frontend.IntFunction{Result: fn.Definition.Result, Params: []frontend.IntParameter{{Typ: frontend.PointerTo(frontend.TargetVoid)}}}
				if signature.Result.IsMemoryValue() {
					signature.Result = frontend.TargetVoid // the private body writes to the result buffer
				}
				gateway, err := lowerGoGateway(signature, bodySymbol)
				if err != nil {
					return nil, fmt.Errorf("build Go entry adapter for %s: %w", name, err)
				}
				gt, err := compileIntTemplate(target, gateway, managedGoConfig(), entry)
				if err != nil {
					return nil, fmt.Errorf("generate Go entry adapter for %s: %w", name, err)
				}
				templates = append(templates, gt)
				exports[name] = entry
			}
			captures[name] = capturedExport{
				entry: entry, arch: arch, params: fn.Definition.Params, variadic: fn.Definition.Variadic,
				result: fn.Definition.Result, plan: *lowered.capturePlan,
			}
			continue
		}
		if !goEntry {
			continue
		}
		goSymbol := "go:" + fn.Symbol
		gt, err := compileGoIntTemplate(target, lowered, fn, goSymbol, threadBound)
		if err != nil {
			return nil, fmt.Errorf("generate Go ABI for %s: %w", name, err)
		}
		templates = append(templates, gt)
		exports[name] = goSymbol
	}
	mainEntry := ""
	if mainArity >= 0 && (hostedSource || linked.Exports["_start"] == "") && runtime.GOOS == "linux" && hostedLibcArch(target.Architecture()) {
		setEnv, err := mathLibrary.resolveSymbol("fesetenv")
		if err != nil {
			return nil, err
		}
		errnoLocation, err := hosted.resolve("__errno_location")
		if err != nil {
			return nil, err
		}
		linked.ExternalFunctions[mainSetEnvSymbol] = setEnv
		linked.ExternalFunctions[mainErrnoLocationSymbol] = errnoLocation
		exit := "exit"
		if linked.Exports[exit] == "" && linked.ExternalFunctions[exit] == 0 {
			address, err := hosted.resolve("exit")
			if err != nil {
				return nil, err
			}
			exit = "c:startup:exit"
			linked.ExternalFunctions[exit] = address
		}
		startup, entry, err := hostedMainTemplates(target, linked.Exports["main"], exit, mainArity, convention)
		if err != nil {
			return nil, fmt.Errorf("generate hosted startup: %w", err)
		}
		mainEntry = entry
		templates = append(templates, startup...)
	}
	adapters, err := outboundCallTemplates(target.Architecture(), outboundCalls, linked.ExternalFunctions)
	if err != nil {
		return nil, err
	}
	templates = append(templates, adapters...)
	if linked.GoXcall {
		// The gate calls the callee through an adapter, which the chain must
		// take for nyancc code: an exported callee is not a boundary then.
		for _, adapter := range adapters {
			chainBodies[adapter.name] = true
		}
	}
	if fenvRoundUsed {
		if err := bindFenvRound(mathLibrary, target.Architecture(), linked.ExternalFunctions); err != nil {
			return nil, err
		}
	}
	strictTemplates, err := fenvTemplates(target, fenvOps, compile.ContextForeign)
	if err != nil {
		return nil, err
	}
	templates = append(templates, strictTemplates...)
	if syscallUsed {
		stub, err := syscallStubTemplate(target, true)
		if err != nil {
			return nil, err
		}
		templates = append(templates, stub)
	}
	if signalFence {
		stub, err := atomicSignalFenceTemplate(target, compile.ContextForeign)
		if err != nil {
			return nil, fmt.Errorf("generate atomic signal fence: %w", err)
		}
		templates = append(templates, stub)
	}
	var wideTemplates []intNativeTemplate
	if target.Architecture() == "386" {
		wideTemplates = longDoubleTemplates386(longDoubleOps)
	} else if wideTemplates, err = longDoubleTemplates(longDoubleOps); err != nil {
		return nil, err
	}
	templates = append(templates, wideTemplates...)
	closeLibgcc, err := bindLibgccBuiltins(wideBuiltins, linked.ExternalFunctions, symbols.Functions)
	if err != nil {
		return nil, err
	}
	runtimeLibraries = append(runtimeLibraries, closeLibgcc)
	closeAtomic, err := bindAtomicBuiltins(atomicBuiltins, linked.ExternalFunctions, symbols.Functions)
	if err != nil {
		return nil, err
	}
	runtimeLibraries = append(runtimeLibraries, closeAtomic)
	if tls.size != 0 {
		tlsTemplates, closeTLS, err := prepareTLSRuntime(target, tls.size, tls.align, linked.ExternalFunctions, symbols.Functions)
		if err != nil {
			return nil, err
		}
		templates = append(templates, tlsTemplates...)
		runtimeLibraries = append(runtimeLibraries, closeTLS)
	}
	var storageStubs []intNativeTemplate
	var memoryHelpers []string
	freestandingStorage := !hostedSource && runtime.GOOS == "linux" && (target.Architecture() == "amd64" || target.Architecture() == "arm64")
	if vlaUsed {
		// Allocation and release must use the same storage representation.
		// A supplied allocator or release routine uses the hosted convention.
		if freestandingStorage && symbols.Functions[vlaAllocSymbol] == 0 && symbols.Functions[vlaFreeSymbol] == 0 {
			storageStubs, err = freestandingVLATemplates(target)
			if err != nil {
				return nil, err
			}
			memoryHelpers = append(memoryHelpers, vlaZeroSymbol)
		} else if err := bindVLARuntime(hosted, linked.ExternalFunctions, symbols.Functions); err != nil {
			return nil, fmt.Errorf("bind automatic storage runtime: %w", err)
		}
	}
	if memoryUsed {
		if freestandingStorage {
			memoryHelpers = append(memoryHelpers, objectMoveSymbol, objectZeroSymbol)
		} else if err := bindObjectStorage(hosted, linked.ExternalFunctions, symbols.Functions); err != nil {
			return nil, fmt.Errorf("bind automatic object storage runtime: %w", err)
		}
	}
	memoryStubs, err := objectMemoryTemplates(target, compile.ContextForeign, memoryHelpers...)
	if err != nil {
		return nil, err
	}
	for _, stub := range append(storageStubs, memoryStubs...) {
		if address := symbols.Functions[stub.name]; address != 0 {
			linked.ExternalFunctions[stub.name] = address
		} else {
			templates = append(templates, stub)
		}
	}
	native, err := bindIntTemplatesWithExternal(templates, data, linked.ExternalFunctions, linked.ExternalObjects)
	if err != nil {
		return nil, fmt.Errorf("bind linked functions: %w", err)
	}
	if linked.UsesUnwind {
		var body, gate []codeRange
		for _, item := range templates {
			if item.template == nil {
				continue
			}
			entry, err := native.codes[item.name].EntryAddress()
			if err != nil {
				return nil, errors.Join(fmt.Errorf("code range of %q: %w", item.name, err), native.close())
			}
			size := item.template.Report().CodeBytes()
			if size == 0 {
				// Raw-code templates (the outbound adapters) report no code.
				if code, err := item.template.Bytes(nil); err == nil {
					size = len(code)
				}
			}
			if size == 0 {
				continue
			}
			r := codeRange{uint64(entry), uint64(entry) + uint64(size)}
			if chainBodies[item.name] {
				body = append(body, r)
			} else {
				gate = append(gate, r)
			}
		}
		ranges.publish(body, gate)
	}
	result := &Program{
		native: native, exports: exports, captures: captures, goSignatures: goSignatures, goRT: goRT,
		mainArity: mainArity, mainEntry: mainEntry,
		freestandingArity: freestandingArity, freestandingReturnsStatus: freestandingReturnsStatus,
		closeRuntime: func() error { return closeRuntimeLibraries(runtimeLibraries) }, ranges: ranges,
	}
	if goRT != nil {
		goRT.program = result
	}
	return result, nil
}

func closeRuntimeLibraries(libraries []func() error) error {
	var err error
	for i := len(libraries) - 1; i >= 0; i-- {
		if libraries[i] != nil {
			err = errors.Join(err, libraries[i]())
		}
	}
	return err
}

func managedGoConfig() compile.Func {
	return compile.Func{
		ABI: abi.Go, Context: compile.ContextGoManaged, AssumePointerFree: true,
		Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 640},
	}
}

func compileGoIntTemplate(target compile.Target, lowered loweredIntFunction, fn frontend.LinkedIntFunction, symbol string, threadBound bool) (intNativeTemplate, error) {
	var directErr error
	if lowered.frameBytes != 0 {
		// The body of a large frame takes the trampoline's arguments; the
		// C entry in front of it is what a Go entry calls.
		directErr = errors.New("large automatic frame")
	}
	if !lowered.calls && directErr == nil {
		template, err := compileIntTemplate(target, lowered, compile.Func{ABI: abi.Go}, symbol)
		if err == nil || target.Architecture() != "386" || !errors.Is(err, compile.ErrUnsupported) {
			return template, err
		}
		// The incoming words of a record, long double or variadic function
		// need FrameAddress, which a managed body cannot use: enter the C body.
		directErr = err
	}
	config := managedGoConfig()
	// C thread-local storage and libc state such as errno follow the OS
	// thread. Enter the C body once to keep all native calls on that thread.
	if directErr == nil && !lowered.stackAreas && !lowered.jumps && !threadBound {
		template, err := compileIntTemplate(target, lowered, config, symbol)
		// FrameAddress (the incoming words of a 386 function that returns a
		// record or is variadic) is refused in a managed body.
		if !errors.Is(err, compile.ErrBackendLimit) && !errors.Is(err, compile.ErrStackRequired) &&
			!(target.Architecture() == "386" && errors.Is(err, compile.ErrUnsupported)) {
			return template, err
		}
		directErr = err
	}
	// The C body keeps automatic storage on the foreign stack and lets
	// its outgoing calls use the full C ABI argument registers. Only the
	// exported function's own arguments cross the managed boundary here.
	gateway, err := lowerGoGateway(fn.Definition, fn.Symbol)
	if err != nil {
		return intNativeTemplate{}, errors.Join(directErr, err)
	}
	template, err := compileIntTemplate(target, gateway, config, symbol)
	if err != nil {
		return intNativeTemplate{}, errors.Join(directErr, err)
	}
	return template, nil
}

func translateIntUnit(source TranslationUnit) (*frontend.IntTranslationUnit, error) {
	return translateIntUnitForTarget(source, runtime.GOARCH)
}

func translateIntUnitForTarget(source TranslationUnit, arch string) (*frontend.IntTranslationUnit, error) {
	tokens, err := frontend.PreprocessSourceForTarget(source.Source, source.Options, unitTarget(arch, source.Options))
	if err != nil {
		return nil, err
	}
	unit, err := frontend.ParseIntTranslationUnitWarn(tokens, unitTarget(arch, source.Options), source.Options.Hosted, source.Options.GNU, source.Options.Warning)
	if err != nil {
		return nil, err
	}
	frontend.MaterializeStringObjects(unit)
	unit.UcontextNoSigmask = source.Options.UContextNoSigmask
	unit.UnwindLongjmp = source.Options.UnwindLongjmp
	unit.Warn = source.Options.Warning
	if source.Options.BluntReturnsTwiceMemory {
		for _, decl := range unit.Declarations {
			if decl.Definition != nil {
				decl.Definition.BluntMemory = true
			}
		}
	}
	if strings.HasPrefix(source.Options.Name, "<nyancc/") && source.Options.Name != unwindSafeUnitName && source.Options.Name != unwindGoStubUnitName {
		for _, decl := range unit.Declarations {
			if decl.Definition != nil {
				decl.Definition.Library = true
				decl.Definition.ChainCode = decl.Name == contextEntryName
			}
		}
	}
	return unit, nil
}

func compileIntTemplate(target compile.Target, lowered loweredIntFunction, config compile.Func, symbol string) (intNativeTemplate, error) {
	unit, err := compile.Lower(target, lowered.program, config)
	if err != nil {
		return intNativeTemplate{}, err
	}
	template, err := unit.Template()
	if err != nil {
		return intNativeTemplate{}, err
	}
	return intNativeTemplate{name: symbol, template: template, frame: unitFrame(unit)}, nil
}

// Call invokes an external definition by name. Arguments and results use
// NyanJIT's native-word representation of the compiled signature.
// Use CallVariadic to supply unnamed arguments to a variadic definition.
// Use CallWithRecords for a definition that takes or returns records, complex values, or long double.
// Pass Go-backed pointer arguments through execution.Words. If C retains
// such a pointer after the call, keep its referent alive and pinned for
// the full time the program uses it.
func (p *Program) Call(name string, args ...uintptr) (uintptr, error) {
	if p == nil {
		return 0, execution.ErrClosed
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.native == nil || p.closed {
		return 0, execution.ErrClosed
	}
	return p.callWordsLocked(name, args)
}

// callWordsLocked requires the caller to hold p.mu for reading.
func (p *Program) callWordsLocked(name string, args []uintptr) (uintptr, error) {
	symbol, ok := p.exports[name]
	if !ok {
		return 0, fmt.Errorf("no external function %q", name)
	}
	if entry, ok := p.captures[name]; ok {
		return p.callCaptured(entry, args, nil, nil, nil)
	}
	result, err := p.native.codes[symbol].Call(args...)
	runtime.KeepAlive(p.native)
	return result, err
}

// Close waits for calls made through Program to return, then releases its
// bindings. All native uses of generated code or static data must finish
// before Close, including uses by native threads or retained callbacks.
// It is safe to call more than once.
func (p *Program) Close() error {
	if p == nil {
		return nil
	}
	if p.goRT != nil {
		// Blocked goroutines return from their operations, so that the lock
		// below can be taken (docs/GOROUTINES.md, "Closing").
		p.goRT.shutdown()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.native == nil {
		return nil
	}
	p.closed = true
	if err := p.native.close(); err != nil {
		return err
	}
	p.native = nil
	if p.closeRuntime != nil {
		return p.closeRuntime()
	}
	return nil
}
