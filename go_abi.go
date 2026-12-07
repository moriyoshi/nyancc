package nyancc

// [[nyancc::go_abi]]: a function whose body is lowered with the Go ABI
// (docs/STUDY-go-abi.md). It runs on the goroutine stack, in a registered
// managed frame, and reaches C functions through cross-calls. This file holds
// the declaration-level rules; the link-level and body-level restrictions are
// in go_abi_check.go and the lowering hooks in lowering.go.

import (
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// goABIConfig is the compile configuration of every go_abi body: a managed Go
// function, registered with the Go runtime when bound, whose pointer-free
// frame lives on the goroutine stack. With Go's split prologue (go1.27) the
// frame is bounded only by the budget below; other Go releases keep nyanjit's
// older 640-byte nosplit frames and cannot call other generated functions.
func goABIConfig() compile.Func {
	return compile.Func{
		ABI: abi.Go, Context: compile.ContextGoManaged, AssumePointerFree: true,
		Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: goABIFrameBytes},
	}
}

func hasGoABIFunction(linked *frontend.LinkedIntProgram) bool {
	for _, fn := range linked.Functions {
		if fn.Definition.GoABI {
			return true
		}
	}
	return false
}

// lowerGoABIFunction lowers a go_abi body: no packed-argument capture, no
// native storage for large frames (neither exists on a goroutine stack).
func lowerGoABIFunction(fn *frontend.IntFunction, linked *frontend.LinkedIntProgram, architecture string, threadOffsets map[string]int) (loweredIntFunction, error) {
	return lowerIntFunctionBody(fn, linked.Targets, linked.ObjectTargets, architecture, false, threadOffsets, false, nil, nil)
}

// compileGoABITemplate compiles a lowered go_abi body. There is no fallback:
// when nyanjit cannot lower the body as a managed Go function, the function is
// refused with the reason.
func compileGoABITemplate(target compile.Target, lowered loweredIntFunction, fn *frontend.IntFunction, symbol string) (intNativeTemplate, error) {
	if lowered.goCalls && !frontend.GoABISplit {
		return intNativeTemplate{}, fmt.Errorf("%s: go_abi function %q calls another go_abi function, which needs Go's split prologue: build with Go 1.27 (this build has Go %s, or the nyanjit_no_split_prologue tag)", frontend.PosString(fn.GoABIPos), fn.Name, runtime.Version())
	}
	template, err := compileIntTemplate(target, lowered, goABIConfig(), symbol)
	if err != nil {
		return intNativeTemplate{}, goABICompileError(fn, err)
	}
	template.goGroup = true
	return template, nil
}

// goABICompileError turns a nyanjit refusal into a diagnostic that names the
// function and says what to change. The messages of nyanjit name values of its
// IR, which a C author cannot map to the source, so the cause is described in
// C terms and nyanjit's own text follows.
func goABICompileError(fn *frontend.IntFunction, err error) error {
	where := frontend.PosString(fn.GoABIPos)
	var reason string
	switch {
	case strings.Contains(err.Error(), "stack area") && strings.Contains(err.Error(), "bytes"):
		reason = "an automatic object is larger than 65,536 bytes, the most one frame area holds on the Go stack: allocate it with calloc (and free it), or make it static"
	case errors.Is(err, compile.ErrBackendLimit), errors.Is(err, compile.ErrStackRequired):
		reason = "the body needs more frame, registers or live values across calls than a managed Go function can have"
		if !frontend.GoABISplit {
			reason += " (this build limits managed frames to 640 bytes: build with Go 1.27 for stack-growing frames)"
		}
		reason += "; reduce local objects and values kept across calls, or move the work into a C function that the go_abi function calls"
	case errors.Is(err, compile.ErrUnsupported):
		reason = "nyanjit rejects a construct of the body in a managed Go function: a pointer to a local object kept in a variable or live across a call, passed to a Go function, stored or returned is not allowed, because the Go stack can move; pass a local's address only directly as a C call argument and recompute it after each call"
	default:
		reason = "the body cannot be compiled as a managed Go function"
	}
	return fmt.Errorf("%s: go_abi function %q: %s (%v)", where, fn.Name, reason, err)
}

// goABICall lowers a direct call from a go_abi body to another go_abi
// function (a generated Go-to-Go call to the callee's entry, which bindGoGroup
// resolves, with the callee's own signature) or to a Go function supplied by
// the embedder (a call-out, go_abi_callout.go).
func (l *intLowerer) goABICall(expr *frontend.IntExpression) (nyanjit.Value, error) {
	b := l.b
	callee := expr.Callee
	if !l.goABI {
		if callee.GoCallout != nil {
			return nyanjit.Value{}, fmt.Errorf("Go function %q is called from a function that is not go_abi", callee.Name)
		}
		return nyanjit.Value{}, fmt.Errorf("go_abi function %q is called from a function that is not go_abi", callee.Name)
	}
	var target nyanjit.Value
	if callee.GoCallout != nil {
		target = b.ConstNative(uint64(callee.GoCallout.Entry))
	} else {
		symbol, ok := l.targets[callee]
		if !ok {
			return nyanjit.Value{}, fmt.Errorf("unresolved reference to %q: link the translation units with CompileProgram", callee.Name)
		}
		name := "go:" + symbol
		if callee.GoABICtx {
			if !l.hasCtx {
				return nyanjit.Value{}, fmt.Errorf("go_abi function %q takes a context but its caller has none", callee.Name)
			}
			name += goABICtxSuffix
		}
		target = b.Symbol(name)
		if hostNativeBits != 64 {
			target = b.CastNative(target) // Builder.Symbol is 64 bits wide
		}
		l.goCalls = true
	}
	signature := frontend.DeclarationFunctionType(callee).Function
	if len(expr.Arguments) != len(signature.Params) {
		return nyanjit.Value{}, fmt.Errorf("call of %q has %d arguments for %d parameters", callee.Name, len(expr.Arguments), len(signature.Params))
	}
	l.calls = true
	args := make([]nyanjit.Value, len(expr.Arguments))
	words := make([]abi.Word, len(expr.Arguments))
	for i, arg := range expr.Arguments {
		value, err := l.expression(arg)
		if err != nil {
			return nyanjit.Value{}, err
		}
		typ := signature.Params[i].Typ
		if args[i], err = l.convertValue(value, arg.Typ, typ); err != nil {
			return nyanjit.Value{}, err
		}
		words[i] = entryWord(typ)
	}
	results := entryResults(signature.Result)
	if results == nil {
		results = []abi.Word{{Bits: 64}}
	}
	if callee.GoABICtx && callee.GoCallout == nil {
		words = append(words, abi.Word{Bits: 64})
		args = append(args, l.ctx)
	}
	value := b.Call(abi.Go, target, abi.Signature{Params: words, Results: results}, args...)[0]
	if callee.GoABICtx && callee.GoABIMayUnwind && callee.GoCallout == nil {
		l.statusBranch()
	}
	if expr.Typ.IsVoid() {
		return value, nil
	}
	return scalarCallResult(b, value, expr.Typ), nil
}

// rejectGoABIUnits refuses [[nyancc::go_abi]] in the outputs that cannot carry a
// managed Go function. A Go-ABI body is registered with the Go runtime of the
// running process (pclntab entry, split prologue, stack maps): only a JIT
// Program has that. Silently emitting a C-ABI body instead would run the
// function on the wrong stack.
func rejectGoABIUnits(units []*frontend.IntTranslationUnit, mode string) error {
	if err := rejectGoRuntimeUnits(units, mode); err != nil {
		return err
	}
	var why string
	switch mode {
	case "object":
		why = "an ELF object (-o, -emit-object) carries no Go runtime frame metadata, so its code cannot be a managed Go function"
	case "syso":
		why = "a .syso body has no pclntab entry, so the Go runtime cannot walk a frame that runs in it (docs/STUDY-go-abi.md B.3)"
	case "go-asm":
		why = "Go assembly cannot yet carry non-leaf Go-ABI bodies: that needs nyanjit's full Go assembler text (R4)"
	default:
		why = "this output cannot carry a managed Go function"
	}
	for _, unit := range units {
		for _, decl := range unit.Declarations {
			if decl.GoABI {
				return decl.GoABIPos.Errorf("go_abi function %q is available only in JIT programs (CompileProgram, nyancc run): %s; remove [[nyancc::go_abi]] or run the program in the JIT", decl.Name, why)
			}
		}
	}
	return nil
}
