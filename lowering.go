package nyancc

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

const atomicSignalFenceSymbol = "c:atomic:signal_fence"

// bluntReturnsTwiceEnv (NYANCC_BLUNT_SETJMP=1) keeps every object of a
// function that calls setjmp, getcontext or try in memory, for every unit
// (see frontend.ReturnsTwiceMemory for the precise rule it replaces).
var bluntReturnsTwiceEnv = os.Getenv("NYANCC_BLUNT_SETJMP") != ""

// LowerFunction preprocesses and lowers one C function for the selected ABI.
func LowerFunction(source string, spec compile.TargetSpec, convention abi.Flavor) (*compile.Unit, error) {
	return LowerSource(source, SourceOptions{}, spec, convention)
}

// LowerSource lowers a function with headers from the caller's source options.
func LowerSource(source string, options SourceOptions, spec compile.TargetSpec, convention abi.Flavor) (*compile.Unit, error) {
	target, err := newIntTarget(spec)
	if err != nil {
		return nil, err
	}
	lowered, err := lowerIntProgram(source, options, target.Architecture())
	if err != nil {
		return nil, err
	}
	return compile.Lower(target, lowered.program, compile.Func{ABI: convention})
}

// EmitSource returns position-independent machine code for one leaf function.
// The byte slice starts at the C or Go ABI entry, according to convention.
// Raw entries have no stack or workspace requirements and no external symbols.
func EmitSource(source string, options SourceOptions, spec compile.TargetSpec, convention abi.Flavor) ([]byte, error) {
	if convention != abi.C && convention != abi.Go {
		return nil, fmt.Errorf("unsupported entry calling convention %v", convention)
	}
	target, err := newIntTarget(spec)
	if err != nil {
		return nil, err
	}
	lowered, err := lowerIntProgram(source, options, target.Architecture())
	if err != nil {
		return nil, err
	}
	if lowered.calls {
		return nil, fmt.Errorf("raw code requires a leaf function")
	}
	unit, err := compile.Lower(target, lowered.program, compile.Func{
		ABI: convention, Context: compile.ContextExternal,
	})
	if err != nil {
		return nil, err
	}
	report := unit.Report()
	if report.StackBytes() != 0 || report.WorkspaceBytes() != 0 {
		return nil, fmt.Errorf("raw code requires a function with no stack frame or workspace")
	}
	template, err := unit.Template()
	if err != nil {
		return nil, err
	}
	return template.Bytes(nil)
}

// newObjectTarget is the target of the ELF object emitters (-c and the
// freestanding executable). Any process emits for any target: the Builders'
// native values take the target's pointer width when the program is lowered.
func newObjectTarget(spec compile.TargetSpec) (compile.Target, error) {
	return compile.NewTarget(spec)
}

// newHostableTarget is compile.NewTarget plus the refusal of a target whose
// pointers are wider than the process's: a GOARCH=386 process cannot bind code
// for a 64-bit target, and the programs of the JIT paths and of the Go
// outputs embed host layouts and addresses (NyanJIT's HostPointerBits).
func newHostableTarget(spec compile.TargetSpec) (compile.Target, error) {
	target, err := compile.NewTarget(spec)
	if err != nil {
		return nil, err
	}
	if wordBits(target.Architecture()) > hostNativeBits {
		return nil, unsupported386("code for a 64-bit target from a 32-bit (GOARCH=386) process on this path: the program embeds the process's layouts")
	}
	return target, nil
}

// newIntTarget is the target of the JIT paths (LowerSource, CompileProgram).
func newIntTarget(spec compile.TargetSpec) (compile.Target, error) {
	return newHostableTarget(spec)
}

// newGoOutputTarget is newIntTarget for the outputs that are not generated for
// 386 yet: Go assembly, .syso files and the Go layout check.
func newGoOutputTarget(spec compile.TargetSpec) (compile.Target, error) {
	if spec.Architecture == "386" || (spec.Architecture == "" && runtime.GOARCH == "386") {
		return nil, unsupported386("this output (Go assembly and the Go layout check are not generated for 386 yet)")
	}
	return newHostableTarget(spec)
}

// CompileFunction lowers one C function and binds it to executable memory.
// The caller owns the returned code and must close it.
func CompileFunction(source string, spec compile.TargetSpec, convention abi.Flavor) (*execution.Code, error) {
	return CompileSource(source, SourceOptions{}, spec, convention)
}

// CompileSource binds a function with headers from the caller's source options.
// The caller owns the returned code and must close it.
func CompileSource(source string, options SourceOptions, spec compile.TargetSpec, convention abi.Flavor) (*execution.Code, error) {
	unit, err := LowerSource(source, options, spec, convention)
	if err != nil {
		return nil, err
	}
	template, err := unit.Template()
	if err != nil {
		return nil, err
	}
	return template.Bind(nil)
}

func lowerIntProgram(source string, options SourceOptions, architecture string) (loweredIntFunction, error) {
	tokens, err := frontend.PreprocessSourceForTarget(source, options, unitTarget(architecture, options))
	if err != nil {
		return loweredIntFunction{}, err
	}
	fn, err := frontend.SingleIntFunction(frontend.ParseIntTranslationUnitWarn(tokens, unitTarget(architecture, options), options.Hosted, options.GNU, nil))
	if err != nil {
		return loweredIntFunction{}, err
	}
	if fn.Variadic {
		return loweredIntFunction{}, fmt.Errorf("variadic definitions require CompileProgram")
	}
	if fn.GoABI {
		return loweredIntFunction{}, fn.GoABIPos.Errorf("go_abi function %q requires CompileProgram: a Go-ABI body is a managed Go function registered with the running process, which a single-function compile (CompileSource, EmitSource) does not create", fn.Name)
	}
	if recordSignature(fn.Result, fn.Params) {
		return loweredIntFunction{}, fmt.Errorf("record, complex, or long double arguments or results require CompileProgram")
	}
	lowered, err := lowerIntFunction(fn, nil, nil, architecture)
	if err == nil && len(lowered.outboundCalls) != 0 {
		return loweredIntFunction{}, fmt.Errorf("calls requiring an outbound ABI adapter require CompileProgram")
	}
	if err == nil && len(lowered.longDoubleOps) != 0 {
		return loweredIntFunction{}, fmt.Errorf("long double runtime operations require CompileProgram")
	}
	if err == nil && len(lowered.atomicBuiltins) != 0 {
		return loweredIntFunction{}, fmt.Errorf("atomic runtime operations require CompileProgram")
	}
	if err == nil && (len(lowered.fenvOps) != 0 || lowered.fenvRoundUsed) {
		return loweredIntFunction{}, fmt.Errorf("floating environment operations require CompileProgram")
	}
	if err == nil && lowered.signalFence {
		return loweredIntFunction{}, fmt.Errorf("atomic_signal_fence requires CompileProgram")
	}
	if err == nil && lowered.jumps {
		return loweredIntFunction{}, fmt.Errorf("setjmp, longjmp and system calls require CompileProgram")
	}
	if err == nil && lowered.vlaUsed {
		return loweredIntFunction{}, fmt.Errorf("automatic variable length array storage requires CompileProgram")
	}
	return lowered, err
}

type loweredIntFunction struct {
	program        *ir.SealedProgram
	calls          bool
	stackAreas     bool
	signalFence    bool
	jumps          bool // contains a checkpoint, a resume or a raw system call
	syscallUsed    bool
	results        []abi.Word // declared entry result words; nil when derived
	outboundCalls  map[outboundCallShape]struct{}
	longDoubleOps  map[longDoubleOperation]struct{}
	wideBuiltins   map[string]struct{}
	atomicBuiltins map[string]struct{}
	fenvOps        map[fenvOperation]struct{}
	fenvRoundUsed  bool
	vlaUsed        bool
	memoryUsed     bool
	frameBytes     int
	capturePlan    *abiCallPlan
	incoming       *argLayout386 // 386: the function reads its words from the frame address
	goCalls        bool          // calls other go_abi functions directly
}

func lowerIntFunction(fn *frontend.IntFunction, targets map[*frontend.IntFunctionDecl]string, objects map[*frontend.IntObjectDecl]string, architecture string) (loweredIntFunction, error) {
	return lowerIntFunctionFrame(fn, targets, objects, architecture, fn.Variadic || recordSignature(fn.Result, fn.Params), nil, false, nil)
}

func lowerIntFunctionEntry(fn *frontend.IntFunction, targets map[*frontend.IntFunctionDecl]string, objects map[*frontend.IntObjectDecl]string, architecture string, capture bool, threadOffsets map[string]int) (loweredIntFunction, error) {
	programRuntime := runtime.GOOS == "linux" && (architecture == "arm64" || architecture == "amd64" || architecture == "386" && runtime.GOARCH == "386")
	return lowerIntFunctionFrame(fn, targets, objects, architecture, capture, threadOffsets, programRuntime, nil)
}

func lowerIntFunctionFrame(fn *frontend.IntFunction, targets map[*frontend.IntFunctionDecl]string, objects map[*frontend.IntObjectDecl]string, architecture string, capture bool, threadOffsets map[string]int, programRuntime bool, frame *frameStorage) (loweredIntFunction, error) {
	return lowerIntFunctionBody(fn, targets, objects, architecture, capture, threadOffsets, programRuntime, frame, nil)
}

func lowerIntFunctionBody(fn *frontend.IntFunction, targets map[*frontend.IntFunctionDecl]string, objects map[*frontend.IntObjectDecl]string, architecture string, capture bool, threadOffsets map[string]int, programRuntime bool, frame *frameStorage, inline *inlineAssembly) (loweredIntFunction, error) {
	b := nyanjit.NewBuilder()
	lowerer := intLowerer{
		b: b, result: fn.Result,
		params:         make([]objectSlot, len(fn.Params)),
		locals:         make([]objectSlot, len(fn.Locals)),
		choices:        make(map[*frontend.IntExpression]nyanjit.Var),
		bounds:         make(map[*frontend.CArrayBound]stackArea),
		labels:         make(map[string]nyanjit.Label),
		caseLabels:     make(map[*frontend.IntStatement]nyanjit.Label),
		labelEntries:   make(map[*frontend.IntStatement]bool),
		targets:        targets,
		objects:        objects,
		threadOffsets:  threadOffsets,
		architecture:   architecture,
		fenvAccess:     fn.FenvAccess,
		fenvRound:      fn.FenvRound,
		frame:          frame,
		programRuntime: programRuntime,
		inline:         inline,
		goABI:          fn.GoABI,
		function:       fn,
		hasCtx:         fn.GoABI && fn.GoABICtx,
		ladders:        make(map[int]nyanjit.Label),
		tries:          make(map[int]*goTry),
	}
	parameters := make([]nyanjit.Value, len(fn.Params))
	var results []abi.Word
	hostArity := abi.MaxArguments()
	extraParameters := !capture && len(fn.Params) > hostArity && len(fn.Params) <= abi.MaxArgumentsFor(architecture)
	if err := lowerer.check386Function(fn); err != nil {
		return loweredIntFunction{}, err
	}
	if capture && lowerer.ilp32() {
		types := make([]frontend.CType, len(fn.Params))
		for i, param := range fn.Params {
			types[i] = param.Typ
		}
		layout, err := layout386Body(fn.Result, types)
		if err != nil {
			return loweredIntFunction{}, err
		}
		lowerer.incoming = &layout
		results = entryResults386(layout, fn.Result)
	} else if capture {
		types := make([]frontend.CType, len(fn.Params))
		for i, param := range fn.Params {
			types[i] = param.Typ
		}
		plan, err := planCall(architecture, fn.Result, types)
		if err != nil {
			return loweredIntFunction{}, err
		}
		lowerer.capturePlan = &plan
		lowerer.vaFixed = plan.registers
		lowerer.vaCapture = b.ParamBits(wordBits(architecture))
		if floating := floatingResult(fn.Result); floating.result != 0 {
			results = entryResults(fn.Result)
		}
	} else {
		results = entryResults(fn.Result)
		for i, param := range fn.Params {
			bits := uint8(param.Typ.MachineBits())
			if extraParameters && i >= hostArity {
				parameters[i] = b.CastUnsigned(b.Symbol(entryParameterPrefix+strconv.Itoa(i)), bits)
			} else {
				parameters[i] = b.ParamWord(entryWord(param.Typ))
			}
		}
	}
	if lowerer.hasCtx {
		lowerer.ctx = b.ParamWord(abi.Word{Bits: 64})
	}
	if len(results) != 0 {
		b.Results(results...)
	}
	if frame != nil {
		if lowerer.ilp32() {
			// The entry (frameEntry386) passes the address of the function's own
			// incoming words, which the body reads in place of its frame address.
			lowerer.framePacked = b.ParamBits(32)
		}
		b.StoreBits(b.Symbol(frameBaseSymbol), b.ParamBits(wordBits(architecture)))
	}
	if capture && lowerer.ilp32() {
		for i, param := range fn.Params {
			if param.Typ.IsMemoryValue() {
				lowerer.params[i].memory = true
			} else {
				parameters[i] = b.LoadBits(lowerer.incomingAddress(lowerer.incoming.offsets[i]), uint8(param.Typ.MachineBits()))
			}
		}
	} else if capture {
		if fn.HasSetjmp {
			area := lowerer.reserveStackArea(8, 8)
			b.Store64(lowerer.stackAddress(area), lowerer.vaCapture)
			lowerer.vaCaptureArea = &area
		}
		for i, param := range fn.Params {
			if param.Typ.IsMemoryValue() {
				lowerer.params[i].memory = true
			} else {
				source := lowerer.captureAddress(lowerer.capturePlan.args[i].parts[0].packed)
				parameters[i] = b.LoadBits(source, uint8(param.Typ.MachineBits()))
			}
		}
	}
	lowerer.prepareFunctionObjects(fn, parameters)
	if fn.GoABI {
		if err := lowerer.checkStackEscapes(fn); err != nil {
			return loweredIntFunction{}, err
		}
	}
	if inline != nil && inline.err != nil {
		return loweredIntFunction{}, inline.err
	}
	for _, param := range fn.Params {
		if err := lowerer.evaluateBounds(param.Bounds); err != nil {
			return loweredIntFunction{}, err
		}
	}
	if fn.HasCleanup && inline != nil {
		// Inlined helpers are lowered once per call expression, while scope
		// actions are emitted at every exit edge; and a call cannot be part of
		// a direct Go entry anyway.
		return loweredIntFunction{}, fmt.Errorf("%s has a cleanup or defer scope, which direct Go entries cannot contain (they need calls and repeated exits)", fn.Name)
	}
	planNeeded := fn.HasCleanup || fn.Unwind || lowerer.hasCtx
	for _, local := range fn.Locals {
		if local.Typ.IsVLA() || local.AllocaList {
			planNeeded = true
			break
		}
	}
	if planNeeded {
		lowerer.vlaCleanup = frontend.PlanVLACleanups(fn.Statements)
	}
	if fn.Unwind || fn.Boundary {
		if err := lowerer.beginUnwind(fn); err != nil {
			return loweredIntFunction{}, err
		}
	}
	if fn.GoABI {
		if err := lowerer.pinThread(fn); err != nil {
			return loweredIntFunction{}, err
		}
	}
	fallsThrough, err := lowerer.statements(fn.Statements)
	if err != nil {
		return loweredIntFunction{}, err
	}
	if fallsThrough {
		if err := lowerer.exitScopes(lowerer.vlaCleanup.AtEnd); err != nil {
			return loweredIntFunction{}, err
		}
		lowerer.unpinThread()
		// main returns 0 when control reaches its closing brace. For other
		// integer functions, using the value from this path is undefined.
		valueBits := fn.Result.MachineBits()
		if fn.Result.IsVoid() || fn.Result.IsMemoryValue() {
			valueBits = 64
		}
		if lowerer.incoming != nil && lowerer.incoming.sret {
			b.Return(lowerer.resultPlaceholder())
		} else {
			b.Return(b.ConstBits(uint8(valueBits), 0))
		}
	} else if !statementsContainReturn(fn.Statements) {
		// No path leaves the function (for example "for (;;);").
		b.Bind(b.NewLabel())
		lowerer.unpinThread()
		valueBits := fn.Result.MachineBits()
		if fn.Result.IsVoid() || fn.Result.IsMemoryValue() {
			valueBits = 64
		}
		if lowerer.incoming != nil && lowerer.incoming.sret {
			b.Return(lowerer.resultPlaceholder())
		} else {
			b.Return(b.ConstBits(uint8(valueBits), 0))
		}
	}
	if lowerer.hasCtx {
		if err := lowerer.emitLadders(); err != nil {
			return loweredIntFunction{}, err
		}
	}
	if lowerer.unwind != nil {
		if err := lowerer.emitUnwindPad(); err != nil {
			return loweredIntFunction{}, err
		}
	}
	if frame == nil && programRuntime && (!lowerer.ilp32() || threadOffsets != nil) {
		storage, err := largeFrameStorage(lowerer.stack)
		if err != nil {
			return loweredIntFunction{}, err
		}
		if storage != nil {
			if !capture {
				// The native storage adapter enters through the packed-argument
				// ABI. Recompute the layout including any capture homes.
				return lowerIntFunctionFrame(fn, targets, objects, architecture, true, threadOffsets, programRuntime, nil)
			}
			return lowerIntFunctionFrame(fn, targets, objects, architecture, capture, threadOffsets, programRuntime, storage)
		}
	}
	if lowerer.rejected != nil {
		return loweredIntFunction{}, lowerer.rejected
	}
	program, err := b.Finish()
	if err != nil {
		return loweredIntFunction{}, err
	}
	if extraParameters {
		program, err = installEntryParameters(program, fn.Params, hostArity)
		if err != nil {
			return loweredIntFunction{}, err
		}
	}
	if program, err = foldNativeCasts(program, wordBits(architecture)); err != nil {
		return loweredIntFunction{}, err
	}
	var frameBytes int
	if frame != nil {
		frameBytes = frame.bytes
		program, err = installStackAreas(program, []ir.StackArea{{Bytes: 8, Align: 8}})
	} else if len(lowerer.stack) != 0 {
		program, err = installStackAreas(program, lowerer.stack)
	}
	return loweredIntFunction{
		program: program, calls: lowerer.calls, stackAreas: len(lowerer.stack) != 0, results: results,
		outboundCalls: lowerer.outboundCalls, capturePlan: lowerer.capturePlan, incoming: lowerer.incoming,
		longDoubleOps: lowerer.longDoubleOps, wideBuiltins: lowerer.wideBuiltins,
		atomicBuiltins: lowerer.atomicBuiltins, signalFence: lowerer.signalFence,
		jumps: lowerer.jumps, syscallUsed: lowerer.syscallUsed,
		fenvOps: lowerer.fenvOps, fenvRoundUsed: lowerer.fenvRoundUsed,
		vlaUsed: lowerer.vlaUsed, memoryUsed: lowerer.memoryUsed, frameBytes: frameBytes,
		goCalls: lowerer.goCalls,
	}, err
}

func (lowerer *intLowerer) prepareFunctionObjects(fn *frontend.IntFunction, parameters []nyanjit.Value) {
	b := lowerer.b
	twiceLocals, twiceParams, blunt := frontend.ReturnsTwiceMemory(fn)
	if bluntReturnsTwiceEnv && (fn.HasSetjmp || fn.HasTry) {
		twiceLocals, twiceParams, blunt = nil, nil, true
	}
	blunt = blunt && (fn.HasSetjmp || fn.HasTry)
	for i, local := range fn.Locals {
		lowerer.locals[i].memory = (blunt || (twiceLocals != nil && twiceLocals[i]) || fn.Persist || local.Typ.IsArray() || local.Typ.IsMemoryValue() || local.Typ.IsAtomic() || local.Typ.Qualifiers()&frontend.CVolatile != 0 || local.Alignment > 0) && !local.Addressable
	}
	for _, stmt := range fn.Statements {
		markAddressable(stmt, lowerer.params, lowerer.locals)
	}
	for _, param := range fn.Params {
		for _, bound := range param.Bounds {
			markAddressableExpr(bound.Expr, lowerer.params, lowerer.locals)
		}
	}
	for i, value := range parameters {
		typ := fn.Params[i].Typ
		slot := &lowerer.params[i]
		// An automatic object can be read along either return from setjmp.
		// Give it a persistent home outside NyanJIT's temporary spill slots.
		if blunt || (twiceParams != nil && twiceParams[i]) || fn.Persist || typ.IsAtomic() || typ.Qualifiers()&frontend.CVolatile != 0 || fn.Params[i].Alignment > 0 {
			slot.memory = true
		}
		slot.directArgument = slot.directArgument && !slot.memory
		// Read-only inline parameters can use the already evaluated call
		// arguments directly, without allocating mutable variable homes.
		if slot.directArgument {
			continue
		}
		lowerer.allocateObject(slot, typ, fn.Params[i].Alignment, canonicalBitInt(b, value, typ))
		if typ.IsMemoryValue() && lowerer.incoming != nil {
			lowerer.copyObjectBytes(lowerer.stackAddress(slot.area), lowerer.incomingAddress(lowerer.incoming.offsets[i]), typ.Size())
		} else if typ.IsMemoryValue() {
			lowerer.readRecordParameter(lowerer.stackAddress(slot.area), lowerer.capturePlan.args[i], typ)
		}
	}
	// A scalar whose block has closed shares its variable with a later
	// scalar of the same machine type: NyanJIT gives every variable its own
	// home, so a function with thousands of short-lived locals would
	// otherwise exhaust the frame.
	type varClass struct {
		bits  int
		float bool
	}
	free := make(map[varClass][]int)
	closing := make(map[int][]int)
	owner := make([]int, len(fn.Locals))
	for i, local := range fn.Locals {
		for _, dead := range closing[i] {
			class := varClass{fn.Locals[dead].Typ.MachineBits(), fn.Locals[dead].Typ.IsFloating()}
			free[class] = append(free[class], owner[dead])
		}
		delete(closing, i)
		owner[i] = i
		if local.Addressable && !lowerer.locals[i].memory {
			continue // the compound literal appears only in an unevaluated operand
		}
		if local.AllocaList {
			slot := &lowerer.locals[i]
			slot.allocaList = true
			word := int(wordBits(lowerer.architecture) / 8)
			slot.area = lowerer.reserveStackArea(word, word)
			lowerer.storeWord(lowerer.stackAddress(slot.area), lowerer.wordConst(0))
			if !lowerer.goABI {
				arena, cursor := lowerer.reserveStackArea(allocaArenaBytes, 16), lowerer.reserveStackArea(word, word)
				slot.inline, slot.cursor = &arena, &cursor
				lowerer.storeWord(lowerer.stackAddress(cursor), lowerer.wordConst(0))
			}
			continue
		}
		if local.Typ.IsVLA() {
			slot := &lowerer.locals[i]
			slot.vlaAlign = max(local.Typ.Align(), local.Alignment, 8)
			word := int(wordBits(lowerer.architecture) / 8)
			slot.area = lowerer.reserveStackArea(word, word)
			lowerer.storeWord(lowerer.stackAddress(slot.area), lowerer.wordConst(0))
			if !lowerer.goABI && slot.vlaAlign <= 16 {
				buffer := lowerer.reserveStackArea(vlaInlineBytes, 16)
				slot.inline = &buffer
			}
			continue
		}
		var value nyanjit.Value
		scalar := !local.Typ.IsArray() && !local.Typ.IsMemoryValue()
		if scalar && !lowerer.locals[i].memory && !local.Addressable {
			class := varClass{local.Typ.MachineBits(), local.Typ.IsFloating()}
			if donors := free[class]; len(donors) != 0 && !fn.HasSetjmp && !fn.HasTry && !fn.Persist {
				owner[i] = donors[len(donors)-1]
				free[class] = donors[:len(donors)-1]
				lowerer.locals[i].value = lowerer.locals[owner[i]].value
				if local.ScopeEnd != 0 {
					closing[local.ScopeEnd] = append(closing[local.ScopeEnd], i)
				}
				continue
			}
			if local.ScopeEnd != 0 {
				closing[local.ScopeEnd] = append(closing[local.ScopeEnd], i)
			}
		}
		if scalar {
			value = b.ConstBits(uint8(local.Typ.MachineBits()), 0)
		}
		if lowerer.locals[i].memory && scalar && (local.Typ.IsAtomic() || local.Typ.Qualifiers()&frontend.CVolatile != 0) {
			lowerer.locals[i].area = lowerer.reserveStackArea(local.Typ.Size(), max(local.Typ.Align(), local.Alignment))
		} else {
			lowerer.allocateObject(&lowerer.locals[i], local.Typ, local.Alignment, value)
		}
	}
	for _, param := range fn.Params {
		lowerer.reserveBounds(param.Bounds)
	}
	for _, stmt := range fn.Statements {
		lowerer.reserveStatementChoices(stmt)
		lowerer.reserveJumpTargets(stmt)
	}
}

const entryParameterPrefix = "c:entry-param:"

// NyanJIT's Builder checks parameter count against the compiler host. Turn
// the remaining symbolic inputs into ordinary IR parameters before the target
// backend checks and assigns the complete entry signature.
func installEntryParameters(program *ir.SealedProgram, params []frontend.IntParameter, hostArity int) (*ir.SealedProgram, error) {
	signature := program.Signature()
	raw := program.Clone()
	arity := program.Arity()
	for i, instr := range raw.Instructions {
		suffix, ok := strings.CutPrefix(instr.Symbol, entryParameterPrefix)
		if !ok {
			continue
		}
		index, err := strconv.Atoi(suffix)
		if err != nil || index != arity || index >= len(params) || instr.Op != ir.OpConst {
			return nil, fmt.Errorf("invalid entry parameter %q", instr.Symbol)
		}
		bits := uint8(params[index].Typ.MachineBits())
		raw.Instructions[i] = ir.Instruction{Op: ir.OpParam, Type: ir.Scalar(bits), Bits: bits}
		arity++
	}
	if arity != len(params) {
		return nil, fmt.Errorf("expected %d entry parameters, got %d", len(params), arity)
	}
	// The builder declared the host-register parameters (and any frame base);
	// the installed ones go between them, in parameter order.
	raw.Signature = abi.Signature{
		Params:  append(entryParams(params), signature.Params[hostArity:]...),
		Results: signature.Results,
	}
	return ir.SealOwned(raw)
}

type intLowerer struct {
	b               *nyanjit.Builder
	result          frontend.TargetInt
	architecture    string
	params          []objectSlot
	locals          []objectSlot
	stack           []ir.StackArea
	frame           *frameStorage
	memoryUsed      bool
	programRuntime  bool
	function        *frontend.IntFunction
	ctx             nyanjit.Value // the hidden context parameter of a go_abi function that can raise (go_abi_unwind.go)
	hasCtx          bool
	xcall           bool // the call being lowered goes through the gate
	curNode         int  // the innermost active scope action, for the exit ladder
	ladders         map[int]nyanjit.Label
	tries           map[int]*goTry
	goABI           bool    // [[nyancc::go_abi]]: the body is a managed Go function (go_abi.go).
	goCalls         bool    // a direct call to another go_abi function was lowered.
	pinned          uintptr // entry of runtime.UnlockOSThread when the body holds the thread pin (go_abi_pin.go).
	choices         map[*frontend.IntExpression]nyanjit.Var
	bounds          map[*frontend.CArrayBound]stackArea
	loops           []loopLabels
	labels          map[string]nyanjit.Label
	caseLabels      map[*frontend.IntStatement]nyanjit.Label
	labelEntries    map[*frontend.IntStatement]bool
	targets         map[*frontend.IntFunctionDecl]string
	objects         map[*frontend.IntObjectDecl]string
	threadOffsets   map[string]int
	framePacked     nyanjit.Value // 386 large-frame body: the incoming words, in place of FrameAddress
	calls           bool
	signalFence     bool
	jumps           bool
	syscallUsed     bool
	vaCapture       nyanjit.Value
	vaCaptureArea   *stackArea
	vaFixed         vaArguments
	outboundCalls   map[outboundCallShape]struct{}
	longDoubleOps   map[longDoubleOperation]struct{}
	wideBuiltins    map[string]struct{}
	atomicBuiltins  map[string]struct{}
	fenvOps         map[fenvOperation]struct{}
	fenvAccess      bool
	fenvRound       frontend.FenvRounding
	fenvRoundUsed   bool
	vlaUsed         bool
	allocaOut       *stackArea // scratch word that receives a block's base address
	vlaCleanup      frontend.VlaCleanupPlan
	unwind          *unwindFrame
	capturePlan     *abiCallPlan
	incoming        *argLayout386 // the stack words of a 386 function that reads them from the frame
	rejected        error         // the first 386 construct that was recorded as unsupported
	outboundStack   []int
	outboundDepth   int
	inline          *inlineAssembly
	inlineArguments []nyanjit.Value
	inlined         map[*frontend.IntExpression]*inlineFunction
	inlineExit      *inlineReturn
}

type loopLabels struct {
	next, done  nyanjit.Label
	switchBlock bool
	transparent bool // nyancc::scope: break and continue look past it.
}

// NyanJIT Builder variables have to be created before the entry block's
// first branch. Each expression with a control-flow join needs one slot.
func (l *intLowerer) reserveStatementChoices(stmt *frontend.IntStatement) {
	if stmt == nil {
		return
	}
	l.reserveBounds(stmt.Bounds)
	l.reserveBounds(stmt.Typ.RuntimeBounds())
	if l.canTailReturnChoice(stmt) {
		l.reserveTailChoice(stmt.Expr)
	} else {
		l.reserveExpressionChoices(stmt.Expr)
	}
	l.reserveExpressionChoices(stmt.Update)
	for _, elem := range stmt.ArrayInit {
		l.reserveExpressionChoices(elem.Expr)
	}
	for _, child := range stmt.Statements {
		l.reserveStatementChoices(child)
	}
	l.reserveStatementChoices(stmt.ThenBranch)
	l.reserveStatementChoices(stmt.ElseBranch)
}

func (l *intLowerer) reserveExpressionChoices(expr *frontend.IntExpression) {
	if expr == nil {
		return
	}
	l.reserveExpressionBounds(expr)
	switch expr.Op {
	case "compound", "postupdate":
		if expr.Left.Typ.IsAtomic() && !expr.Left.Typ.AtomicUsesRuntime() {
			l.choices[expr] = l.b.Var(l.b.ConstBits(uint8(expr.Typ.MachineBits()), 0))
		}
	case "call":
		if l.goABI && expr.Callee != nil && expr.Callee.Name == frontend.TryEnterSymbol {
			l.choices[expr] = l.b.Var(l.b.ConstBits(uint8(expr.Typ.MachineBits()), 0))
		}
	case "&&", "||", "?:":
		if !expr.Typ.IsMemoryValue() && !expr.Typ.IsVoid() && !l.canSelectChoice(expr) {
			l.choices[expr] = l.b.Var(l.b.ConstBits(uint8(expr.Typ.MachineBits()), 0))
		}
	case "stmt_expr":
		if !expr.Typ.IsMemoryValue() && !expr.Typ.IsVoid() {
			l.choices[expr] = l.b.Var(l.b.ConstBits(uint8(expr.Typ.MachineBits()), 0))
		}
		l.reserveStatementChoices(expr.Body)
	}
	l.reserveExpressionChoices(expr.Left)
	l.reserveExpressionChoices(expr.Right)
	l.reserveExpressionChoices(expr.Otherwise)
	for _, arg := range expr.Arguments {
		l.reserveExpressionChoices(arg)
	}
	for _, elem := range expr.CompoundInit {
		l.reserveExpressionChoices(elem.Expr)
	}
	if l.inline != nil && expr.Op == "call" {
		l.reserveInlineCall(expr)
	}
}

func (l *intLowerer) reserveExpressionBounds(expr *frontend.IntExpression) {
	l.reserveBounds(expr.Bounds)
	l.reserveBounds(expr.Typ.RuntimeBounds())
	l.reserveBounds(expr.CalcType.RuntimeBounds())
}

// Reserve labels before emitting returns, and identify statements that can
// be entered through a label even when their lexical entry is unreachable.
func (l *intLowerer) reserveJumpTargets(stmt *frontend.IntStatement) bool {
	if stmt == nil {
		return false
	}
	canEnter := false
	switch stmt.Op {
	case "label":
		l.labels[stmt.Label] = l.b.NewLabel()
		canEnter = true
	case "case", "default":
		// The label is made when the switch is lowered (switchStatement), so
		// that it belongs to the scope the switch is in: a switch in a loop of
		// an async-safe scope must not reach a label of the function's own.
		canEnter = true
	}
	for _, child := range stmt.Statements {
		canEnter = l.reserveJumpTargets(child) || canEnter
	}
	// A label in a statement expression cannot be entered from outside it.
	for _, body := range frontend.StatementExpressionBodies(stmt) {
		l.reserveJumpTargets(body)
	}
	thenEntry := l.reserveJumpTargets(stmt.ThenBranch)
	elseEntry := l.reserveJumpTargets(stmt.ElseBranch)
	if canEnter || thenEntry || elseEntry {
		l.labelEntries[stmt] = true
		return true
	}
	return false
}

func (l *intLowerer) statements(stmts []*frontend.IntStatement) (bool, error) {
	var err error
	fallsThrough := true
	for _, stmt := range stmts {
		if !fallsThrough {
			if !l.labelEntries[stmt] {
				continue
			}
			// Only a label can bring control into this statement. Its
			// normal entry has no incoming edge and can be discarded.
			l.b.Bind(l.b.NewLabel())
		}
		fallsThrough, err = l.statement(stmt)
		if err != nil {
			return false, err
		}
	}
	return fallsThrough, nil
}

// statement lowers one statement. In a function with a context the innermost
// active scope action is tracked lexically: a block, loop or branch restores
// it when it ends.
func (l *intLowerer) statement(stmt *frontend.IntStatement) (bool, error) {
	if l.hasCtx && stmt != nil {
		switch stmt.Op {
		case "block", "for", "while", "do", "switch", "if":
			saved := l.curNode
			fallsThrough, err := l.statementBody(stmt)
			l.curNode = saved
			return fallsThrough, err
		}
	}
	return l.statementBody(stmt)
}

func (l *intLowerer) statementBody(stmt *frontend.IntStatement) (bool, error) {
	previousAccess, previousRound := l.fenvAccess, l.fenvRound
	l.fenvAccess, l.fenvRound = stmt.FenvAccess, stmt.FenvRound
	defer func() { l.fenvAccess, l.fenvRound = previousAccess, previousRound }()
	if err := l.evaluateBounds(stmt.Bounds); err != nil {
		return false, err
	}
	switch stmt.Op {
	case "goto":
		if err := l.runScopeActions(l.vlaCleanup.Before[stmt]); err != nil {
			return false, err
		}
		l.b.Jump(l.labels[stmt.Label])
		return false, nil
	case "label", "case", "default":
		label := l.caseLabels[stmt]
		if stmt.Op == "label" {
			label = l.labels[stmt.Label]
		}
		l.b.Jump(label)
		l.b.Bind(label)
		if stmt.ThenBranch != nil {
			return l.statement(stmt.ThenBranch)
		}
		return true, nil
	case "block":
		falls, err := l.statements(stmt.Statements)
		if falls && err == nil {
			err = l.runScopeActions(l.vlaCleanup.After[stmt])
		}
		return falls, err
	case "empty", "vm_bounds", "fallthrough", "unwindref":
		return true, nil
	case "cleanup", "defer":
		l.declareAction(l.vlaCleanup.Ids[stmt])
		return true, nil
	case "expr":
		_, err := l.expression(frontend.DecayCValue(stmt.Expr))
		return err == nil, err
	case "return":
		release := l.vlaCleanup.Before[stmt]
		if stmt.Expr == nil {
			if err := l.exitScopes(release); err != nil {
				return false, err
			}
			l.returnScalar(l.resultPlaceholder())
			return false, nil
		}
		if l.canTailReturnChoice(stmt) {
			return false, l.tailChoiceValue(stmt.Expr, func(value nyanjit.Value) error {
				value, err := l.convertValue(value, stmt.Expr.Typ, l.result)
				if err != nil {
					return err
				}
				if err := l.exitScopes(release); err != nil {
					return err
				}
				l.returnScalar(value)
				return nil
			})
		}
		value, err := l.expression(stmt.Expr)
		if err != nil {
			return false, err
		}
		if l.result.IsMemoryValue() {
			l.writeReturnRecord(value)
			if err := l.exitScopes(release); err != nil {
				return false, err
			}
			l.b.Return(l.resultPlaceholder())
			return false, nil
		}
		value, err = l.convertValue(value, stmt.Expr.Typ, l.result)
		if err != nil {
			return false, err
		}
		if err := l.exitScopes(release); err != nil {
			return false, err
		}
		l.returnScalar(value)
		return false, nil
	case "if":
		return l.ifStatement(stmt)
	case "decl":
		if stmt.AllocaList {
			l.declareAction(stmt.Local)
			return true, nil
		}
		if stmt.Typ.IsVLA() {
			err := l.allocateVLA(stmt)
			if err == nil {
				l.declareAction(stmt.Local)
			}
			return err == nil, err
		}
		if stmt.ArrayInit != nil {
			err := l.initializeAutomaticAggregate(stmt)
			return err == nil, err
		}
		if stmt.Expr == nil {
			return true, nil
		}
		value, err := l.expression(stmt.Expr)
		if err != nil {
			return false, err
		}
		slot := l.locals[stmt.Local]
		if stmt.Typ.IsMemoryValue() {
			l.copyRecord(l.stackAddress(slot.area), value, stmt.Typ)
		} else {
			value, err = l.convertValue(value, stmt.Expr.Typ, stmt.Typ)
			if err != nil {
				return false, err
			}
			l.writeSlot(slot, value)
		}
		return true, nil
	case "while", "for", "do":
		falls, err := l.loopStatement(stmt)
		if falls && err == nil {
			err = l.runScopeActions(l.vlaCleanup.After[stmt])
		}
		return falls, err
	case "switch":
		return l.switchStatement(stmt)
	case "break", "continue":
		for i := len(l.loops) - 1; i >= 0; i-- {
			control := &l.loops[i]
			if control.transparent {
				continue
			}
			if stmt.Op == "break" {
				if err := l.runScopeActions(l.vlaCleanup.Before[stmt]); err != nil {
					return false, err
				}
				l.b.Jump(l.ensureLabel(&control.done))
				return false, nil
			}
			if !control.switchBlock {
				if err := l.runScopeActions(l.vlaCleanup.Before[stmt]); err != nil {
					return false, err
				}
				l.b.Jump(l.ensureLabel(&control.next))
				return false, nil
			}
		}
		return false, stmt.Pos.Errorf("%s outside a loop or switch", stmt.Op)
	default:
		return false, stmt.Pos.Errorf("unsupported statement %q", stmt.Op)
	}
}

func (l *intLowerer) ifStatement(stmt *frontend.IntStatement) (bool, error) {
	b := l.b
	condition, err := l.expression(stmt.Expr)
	if err != nil {
		return false, err
	}
	other := b.NewLabel()
	b.Branch(l.zeroPredicate(condition, stmt.Expr.Typ), other)
	thenFalls, err := l.statement(stmt.ThenBranch)
	if err != nil {
		return false, err
	}
	if stmt.ElseBranch == nil {
		if thenFalls {
			b.Jump(other)
		}
		b.Bind(other)
		return true, nil
	}
	var done nyanjit.Label
	if thenFalls {
		done = b.NewLabel()
		b.Jump(done)
	}
	b.Bind(other)
	elseFalls, err := l.statement(stmt.ElseBranch)
	if err != nil {
		return false, err
	}
	if thenFalls {
		if elseFalls {
			b.Jump(done)
		}
		b.Bind(done)
	}
	return thenFalls || elseFalls, nil
}

func (l *intLowerer) expression(expr *frontend.IntExpression) (nyanjit.Value, error) {
	b := l.b
	if l.ilp32() {
		if err := reject386Types(expr); err != nil {
			return nyanjit.Value{}, err
		}
	}
	if expr.Op != "object" && expr.Op != "compound_literal" {
		if err := l.evaluateBounds(expr.Bounds); err != nil {
			return nyanjit.Value{}, err
		}
	}
	switch expr.Op {
	case frontend.FltRoundsOperation:
		return l.callFenv(frontend.FltRoundsOperation, frontend.TargetVoid, frontend.TargetIntType), nil
	case "alloca":
		return l.allocaBlock(expr)
	case "vla_size":
		if expr.Left != nil {
			if _, err := l.expression(frontend.DecayCValue(expr.Left)); err != nil {
				return nyanjit.Value{}, err
			}
		}
		return l.runtimeSize(expr.CalcType)
	case "literal", "float":
		return scalarConstant(b, expr.Typ, expr.Literal), nil
	case "long_double":
		return l.longDoubleConstant(expr.LongDouble), nil
	case "complex":
		return l.complexConstructor(expr)
	case "complex_cimag", "complex_conj", "complex_cproj":
		return l.complexLibraryExpression(expr)
	case "function":
		return l.functionAddress(expr.Callee)
	case "deref":
		if expr.Typ.IsFunction() {
			return l.expression(expr.Left)
		}
		return l.readLvalue(expr)
	case "parameter", "local", "object", "member", "compound_literal":
		return l.readLvalue(expr)
	case "atomic_read":
		return l.expression(expr.Left)
	case "volatile_record":
		src, err := l.addressOf(expr.Left)
		if err != nil {
			return nyanjit.Value{}, err
		}
		dst := l.newStackArea(expr.Typ.Size(), expr.Typ.Align())
		l.copyRecord(dst, src, expr.Typ)
		return dst, nil
	case "funcaddr":
		return l.expression(expr.Left)
	case "addr":
		return l.addressOf(expr.Left)
	case "decay":
		return l.arrayDecayAddress(expr.Left)
	case "cast":
		if (expr.Typ.IsLongDouble() || expr.Left.Typ.IsLongDouble()) && !expr.Typ.IsComplex() && !expr.Left.Typ.IsComplex() {
			return l.castLongDouble(expr)
		}
		value, err := l.expression(expr.Left)
		if err != nil {
			return nyanjit.Value{}, err
		}
		if expr.Typ.IsVoid() {
			return value, nil
		}
		return l.convertValue(value, expr.Left.Typ, expr.Typ)
	case "compound", "postupdate":
		return l.updateExpression(expr)
	case ",":
		if _, err := l.expression(expr.Left); err != nil {
			return nyanjit.Value{}, err
		}
		return l.expression(expr.Right)
	case "stmt_expr":
		return l.statementExpression(expr)
	case "call":
		return l.callExpression(expr)
	case "checked_integer":
		return l.checkedIntegerExpression(expr)
	case "atomic_builtin":
		return l.atomicBuiltinExpression(expr)
	case "gnu_builtin":
		return l.gnuBuiltinExpression(expr)
	case "va_start", "va_arg", "va_copy", "va_end":
		return l.variadicExpression(expr)
	case "=":
		value, err := l.expression(expr.Right)
		if err != nil {
			return nyanjit.Value{}, err
		}
		if expr.Left.Typ.AtomicUsesRuntime() {
			return value, l.writeLvalue(expr.Left, value)
		}
		if expr.Typ.IsMemoryValue() {
			address, err := l.addressOf(expr.Left)
			if err != nil {
				return nyanjit.Value{}, err
			}
			l.copyRecord(address, value, expr.Typ)
			return address, nil
		}
		value, err = l.convertValue(value, expr.Right.Typ, expr.Typ)
		if err != nil {
			return nyanjit.Value{}, err
		}
		if expr.Left.Op == "member" && expr.Left.Member.BitField {
			address, err := l.addressOf(expr.Left)
			if err != nil {
				return nyanjit.Value{}, err
			}
			return l.storeBitField(address, value, expr.Left.Member), nil
		}
		return value, l.writeLvalue(expr.Left, value)
	case "&&", "||", "?:":
		return l.choiceExpression(expr)
	}
	if !l.usesFloatingEnvironment() && expr.Typ.IsLongDouble() && expr.Right != nil {
		if bits, err := frontend.FoldLongDoubleConstant(expr, expr.Typ); err == nil {
			return l.longDoubleConstant(bits), nil
		}
	}
	if expr.Right == nil {
		left, err := l.expression(expr.Left)
		if err != nil {
			return nyanjit.Value{}, err
		}
		return l.unary(expr, left)
	}
	left, right, err := l.operands(expr.Left, expr.Right)
	if err != nil {
		return nyanjit.Value{}, err
	}
	return l.binaryValue(expr.Op, expr.Typ, expr.Left.Typ, expr.Right.Typ, left, right)
}

func (l *intLowerer) binaryValue(op string, resultType, leftType, rightType frontend.CType, left, right nyanjit.Value) (nyanjit.Value, error) {
	b := l.b
	if leftType.IsComplex() || rightType.IsComplex() {
		return l.complexBinary(op, resultType, leftType, rightType, left, right)
	}
	if leftType.IsFloating() || rightType.IsFloating() {
		return l.floatBinary(op, resultType, leftType, rightType, left, right)
	}
	switch op {
	case "ptradd", "ptrsub", "ptrdiff":
		size, err := l.runtimeSize(*leftType.Elem)
		if err != nil {
			return nyanjit.Value{}, err
		}
		if op == "ptrdiff" {
			return b.DivSigned(b.Sub(left, right), size), nil
		}
		offset := b.Mul(convertValue(b, right, rightType, l.ptrdiffType()), size)
		if op == "ptrsub" {
			return b.Sub(left, offset), nil
		}
		return b.Add(left, offset), nil
	case "<<", ">>":
		left = convertValue(b, left, leftType, resultType)
		right = convertValue(b, right, rightType, frontend.TargetPromote(rightType))
		if op == "<<" {
			return canonicalBitInt(b, b.ShiftLeftBy(left, right), resultType), nil
		}
		if resultType.Unsigned {
			return b.ShiftRightBy(left, right), nil
		}
		// Signed right shift is arithmetic on this target.
		return b.ShiftRightArithmeticBy(left, right), nil
	case "<", "<=", ">", ">=", "==", "!=":
		common := leftType
		if leftType.IsInteger() && rightType.IsInteger() {
			common = frontend.TargetCommonInt(leftType, rightType)
		} else if rightType.IsPointer() {
			common = rightType
		}
		left = convertValue(b, left, leftType, common)
		right = convertValue(b, right, rightType, common)
		return b.PredicateValue(b.Compare(left, comparisonCondition(op, common.Unsigned), right), uint8(resultType.MachineBits())), nil
	}
	left = convertValue(b, left, leftType, resultType)
	right = convertValue(b, right, rightType, resultType)
	value, err := l.arithmetic(op, resultType, left, right)
	if err != nil {
		return nyanjit.Value{}, err
	}
	return canonicalBitInt(b, value, resultType), nil
}

func (l *intLowerer) objectAddress(object *frontend.IntObjectDecl) (nyanjit.Value, error) {
	symbol, ok := l.objects[object]
	if !ok {
		return nyanjit.Value{}, object.Pos.Errorf("unresolved object %q", object.Name)
	}
	if object.ThreadLocal {
		offset, local := l.threadOffsets[symbol]
		if l.ilp32() && l.threadOffsets == nil {
			// The accessor ($tls$name, local-exec) returns the thread's address.
			l.calls = true
			target := l.callTarget(l.loadWord(l.symbol(symbol)))
			return l.addressWord(l.callRoundedC(target, callFloats{}, false)), nil
		}
		l.calls = true
		b := l.b
		if local {
			base := l.addressWord(b.CallC(callSlot(b, tlsGetterSymbol)))
			return l.offsetAddress(base, offset), nil
		}
		return l.addressWord(b.CallC(callSlot(b, symbol))), nil
	}
	return l.symbol(symbol), nil
}

func (l *intLowerer) functionAddress(decl *frontend.IntFunctionDecl) (nyanjit.Value, error) {
	symbol, ok := l.targets[decl]
	if !ok {
		return nyanjit.Value{}, fmt.Errorf("unresolved reference to %q: link the translation units with CompileProgram", decl.Name)
	}
	return l.loadWord(l.symbol(symbol)), nil
}

func (l *intLowerer) callExpression(expr *frontend.IntExpression) (nyanjit.Value, error) {
	if callee := l.inlined[expr]; callee != nil {
		return l.inlineCall(expr, callee)
	}
	b := l.b
	if l.goABI {
		if value, handled, err := l.goUnwindCall(expr); handled {
			return value, err
		}
	}
	if expr.DirectCall && expr.Callee != nil && frontend.IsJumpIntrinsic(expr.Callee) {
		return l.jumpIntrinsic(expr)
	}
	if expr.Callee != nil && (expr.Callee.GoABI || expr.Callee.GoCallout != nil) {
		return l.goABICall(expr)
	}
	var target func() nyanjit.Value
	var signature *frontend.CFunctionType
	if expr.Callee != nil {
		// A direct callee's address is loaded after the arguments are
		// evaluated, so deeply nested calls do not hold one address each
		// across the calls inside them.
		if _, ok := l.targets[expr.Callee]; !ok {
			if _, err := l.functionAddress(expr.Callee); err != nil {
				return nyanjit.Value{}, err
			}
		}
		target = func() nyanjit.Value {
			value, _ := l.functionAddress(expr.Callee)
			return value
		}
		signature = frontend.DeclarationFunctionType(expr.Callee).Function
	} else {
		value, err := l.expression(expr.Left)
		if err != nil {
			return nyanjit.Value{}, err
		}
		target = func() nyanjit.Value { return value }
		signature = expr.Left.Typ.Elem.Function
	}
	if signature.Variadic && l.architecture == "ppc64le" {
		// ELFv2 requires a parameter save area on every variadic call.
		return nyanjit.Value{}, fmt.Errorf("variadic C calls on %s require a parameter save area", l.architecture)
	}
	l.calls = true
	if l.ilp32() && l.needsAdapter386(signature, expr.Arguments) {
		if l.goABI || l.xcallNeeded(expr) {
			return nyanjit.Value{}, unsupported386("Go ABI calls")
		}
		rounded := l.fenvRound != frontend.FenvDynamic && expr.DirectCall && roundedLibraryFunction(expr.Callee)
		value, err := l.call386(target, signature, expr.Arguments, rounded)
		if err != nil || expr.Typ.IsVoid() || expr.Typ.IsMemoryValue() {
			return value, err
		}
		return scalarCallResult(b, value, expr.Typ), nil
	}
	layout, err := l.outboundCallLayout(signature, expr.Arguments)
	if err != nil {
		return nyanjit.Value{}, err
	}
	xcall := l.xcallNeeded(expr)
	if layout == nil && xcall {
		if layout, err = l.forcedLayout(signature, expr.Arguments); err != nil {
			return nyanjit.Value{}, err
		}
	}
	rounded := l.fenvRound != frontend.FenvDynamic && expr.DirectCall && roundedLibraryFunction(expr.Callee)
	if layout != nil {
		if frontend.IsSetjmpCall(expr) {
			return nyanjit.Value{}, fmt.Errorf("setjmp requires a direct native call")
		}
		if l.goABI {
			if err := l.checkGoABIOutbound(expr, layout); err != nil {
				return nyanjit.Value{}, err
			}
		}
		l.xcall = xcall
		value, err := l.callWithOutboundArea(target, signature, expr.Arguments, layout, rounded)
		l.xcall = false
		if err != nil || expr.Typ.IsVoid() || expr.Typ.IsMemoryValue() {
			return value, err
		}
		return scalarCallResult(b, value, expr.Typ), nil
	}
	args := make([]nyanjit.Value, len(expr.Arguments))
	floats := signatureFloats(signature)
	// On RISC-V and LoongArch only named arguments use the FP argument
	// registers. The other supported targets use them for trailing arguments too.
	variadicFloats := l.architecture != "riscv64" && l.architecture != "loong64"
	for _, i := range l.evaluationOrder(expr.Arguments) {
		arg := expr.Arguments[i]
		value, err := l.expression(arg)
		if err != nil {
			return nyanjit.Value{}, err
		}
		typ := arg.Typ
		if i < len(signature.Params) {
			typ = signature.Params[i].Typ
			value, err = l.convertValue(value, arg.Typ, typ)
			if err != nil {
				return nyanjit.Value{}, err
			}
		} else if typ.IsFloating() && variadicFloats {
			floats.markArgument(i)
		}
		if i >= len(signature.Params) && signedNarrowInteger(typ) {
			value = cCallArgument(b, value, typ)
		}
		args[i] = value
	}
	value := l.callRoundedC(l.callTarget(target()), floats, rounded, args...)
	if expr.Typ.IsVoid() {
		return value, nil
	}
	return scalarCallResult(b, value, expr.Typ), nil
}

func cCallArgument(b *nyanjit.Builder, value nyanjit.Value, parameter frontend.CType) nyanjit.Value {
	// NyanJIT zero-extends narrow CallC operands. Widen signed
	// parameters first to pass their sign-extended representation.
	if !parameter.Unsigned && parameter.Width < frontend.TargetIntType.Width {
		return convertValue(b, value, parameter, frontend.TargetIntType)
	}
	return value
}

func lowerGoGateway(fn *frontend.IntFunction, symbol string) (loweredIntFunction, error) {
	b := nyanjit.NewBuilder()
	args := make([]nyanjit.Value, len(fn.Params))
	for i, param := range fn.Params {
		args[i] = b.ParamWord(entryWord(param.Typ))
	}
	for i, param := range fn.Params {
		args[i] = canonicalBitInt(b, args[i], param.Typ)
	}
	results := entryResults(fn.Result)
	if len(results) != 0 {
		b.Results(results...)
	}
	value := b.Call(abi.C, callSlot(b, symbol), functionFloats(fn).signature(args), args...)[0]
	if fn.Result.IsVoid() {
		b.Return(b.ConstBits(64, 0))
	} else {
		b.Return(scalarCallResult(b, value, fn.Result))
	}
	program, err := b.Finish()
	return loweredIntFunction{program: program, calls: true, results: results}, err
}

func (l *intLowerer) unary(expr *frontend.IntExpression, value nyanjit.Value) (nyanjit.Value, error) {
	b := l.b
	if expr.Op == "!" {
		return b.PredicateValue(l.zeroPredicate(value, expr.Left.Typ), uint8(expr.Typ.MachineBits())), nil
	}
	if expr.Typ.IsComplex() {
		if expr.Op == "-" {
			return l.complexNegate(value, expr.Typ), nil
		}
		return value, nil
	}
	if expr.Typ.IsLongDouble() && expr.Op == "-" {
		return l.negateLongDouble(value), nil
	}
	value = convertValue(b, value, expr.Left.Typ, expr.Typ)
	switch expr.Op {
	case "+":
		return value, nil
	case "-":
		if expr.Typ.IsFloating() {
			return b.FNeg(value), nil
		}
		negated := b.Sub(b.ConstBits(uint8(expr.Typ.MachineBits()), 0), value)
		return canonicalBitInt(b, negated, expr.Typ), nil
	case "~":
		complement := b.Xor(value, b.ConstBits(uint8(expr.Typ.MachineBits()), ^uint64(0)))
		return canonicalBitInt(b, complement, expr.Typ), nil
	default:
		return nyanjit.Value{}, fmt.Errorf("unsupported unary operator %q", expr.Op)
	}
}

func comparisonCondition(op string, unsigned bool) ir.BranchCondition {
	switch op {
	case "==":
		return ir.BranchEqual
	case "!=":
		return ir.BranchNotEqual
	case "<":
		if unsigned {
			return ir.BranchBelow
		}
		return ir.BranchLess
	case "<=":
		if unsigned {
			return ir.BranchBelowEqual
		}
		return ir.BranchLessEqual
	case ">":
		if unsigned {
			return ir.BranchAbove
		}
		return ir.BranchGreater
	case ">=":
		if unsigned {
			return ir.BranchAboveEqual
		}
		return ir.BranchGreaterEqual
	default:
		panic("non-comparison operator")
	}
}

func (l *intLowerer) arithmetic(op string, typ frontend.CType, left, right nyanjit.Value) (nyanjit.Value, error) {
	b := l.b
	switch op {
	case "+":
		return b.Add(left, right), nil
	case "-":
		return b.Sub(left, right), nil
	case "*":
		return b.Mul(left, right), nil
	case "/":
		if typ.Unsigned {
			return b.Div(left, right), nil
		}
		return b.DivSigned(left, right), nil
	case "%":
		if typ.Unsigned {
			return b.Rem(left, right), nil
		}
		return b.RemSigned(left, right), nil
	case "&":
		return b.And(left, right), nil
	case "^":
		return b.Xor(left, right), nil
	case "|":
		return b.Or(left, right), nil
	default:
		return nyanjit.Value{}, fmt.Errorf("unsupported binary operator %q", op)
	}
}
