package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/backend/goregister"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// helperDecl finds the declaration of a library function that a built-in
// calls on the program's behalf.
func (l *intLowerer) helperDecl(name string) *frontend.IntFunctionDecl {
	for decl := range l.targets {
		if decl.Name == name && !decl.Internal {
			return decl
		}
	}
	return nil
}

func (l *intLowerer) jumpArguments(expr *frontend.IntExpression, want int) ([]nyanjit.Value, error) {
	signature := frontend.DeclarationFunctionType(expr.Callee).Function
	if len(expr.Arguments) != want || len(signature.Params) != want {
		return nil, fmt.Errorf("%s: unexpected declaration", expr.Callee.Name)
	}
	args := make([]nyanjit.Value, want)
	for i, arg := range expr.Arguments {
		value, err := l.expression(arg)
		if err != nil {
			return nil, err
		}
		value, err = l.convertValue(value, arg.Typ, signature.Params[i].Typ)
		if err != nil {
			return nil, err
		}
		args[i] = cCallArgument(l.b, value, signature.Params[i].Typ)
	}
	return args, nil
}

func (l *intLowerer) jumpIntrinsic(expr *frontend.IntExpression) (nyanjit.Value, error) {
	b := l.b
	if l.targets == nil {
		return nyanjit.Value{}, fmt.Errorf("%s requires CompileProgram", expr.Callee.Name)
	}
	if l.ilp32() {
		switch expr.Callee.Name {
		case frontend.SyscallSymbol, frontend.SetjmpSymbol, frontend.SigsetjmpSymbol, frontend.ResumeSymbol, frontend.FrameAddressSymbol,
			frontend.GetcontextSymbol, frontend.SwapcontextSymbol, frontend.CheckpointStartSymbol, frontend.TryEnterSymbol:
		default:
			return nyanjit.Value{}, unsupported386("unwind entry points")
		}
	}
	l.calls = true
	l.jumps = true
	switch expr.Callee.Name {
	case frontend.TryEnterSymbol:
		return l.tryEnter(expr)
	case frontend.SyscallSymbol:
		args, err := l.jumpArguments(expr, 6)
		if err != nil {
			return nyanjit.Value{}, err
		}
		l.syscallUsed = true
		result := b.CallC(l.callTarget(l.loadWord(l.symbol(frontend.SyscallStubSymbol))), args...)
		if l.ilp32() {
			result = scalarCallResult(b, result, expr.Typ)
		}
		return result, nil
	case frontend.CheckpointStartSymbol:
		args, err := l.jumpArguments(expr, 4)
		if err != nil {
			return nyanjit.Value{}, err
		}
		b.CheckpointStart(l.checkpointOperand(args[0]), l.checkpointOperand(args[1]), l.checkpointOperand(args[2]), l.checkpointOperand(args[3]))
		return b.ConstBits(32, 0), nil
	case frontend.GetcontextSymbol, frontend.SwapcontextSymbol:
		return l.contextIntrinsic(expr)
	case frontend.FrameAddressSymbol:
		if len(expr.Arguments) != 0 {
			return nyanjit.Value{}, fmt.Errorf("%s: unexpected declaration", expr.Callee.Name)
		}
		return l.addressWord(b.FrameAddress()), nil
	case frontend.ResumeSymbol:
		args, err := l.jumpArguments(expr, 3)
		if err != nil {
			return nyanjit.Value{}, err
		}
		b.Resume(l.checkpointOperand(args[0]), l.checkpointOperand(args[1]), l.checkpointOperand(args[2]))
		// Whatever follows is unreachable.
		b.Bind(b.NewLabel())
		return b.ConstBits(32, 0), nil
	}
	enter := l.helperDecl(frontend.SetjmpEnterSymbol)
	if enter == nil {
		return nyanjit.Value{}, fmt.Errorf("%s: <setjmp.h> declares no %s", expr.Callee.Name, frontend.SetjmpEnterSymbol)
	}
	want := 1
	if expr.Callee.Name == frontend.SigsetjmpSymbol {
		want = 2
	}
	args, err := l.jumpArguments(expr, want)
	if err != nil {
		return nyanjit.Value{}, err
	}
	env := args[0]
	save := l.wordConst(0)
	if want == 2 {
		save = args[1]
	}
	// The marker lies in this function's frame: longjmp compares its own
	// stack position with it to notice a frame that has already returned.
	marker := l.newStackArea(8, 8)
	address, err := l.functionAddress(enter)
	if err != nil {
		return nyanjit.Value{}, err
	}
	key := b.CallC(l.callTarget(address), env, marker, save)
	// The resume record is at the start of the buffer.
	status := b.Checkpoint(l.checkpointOperand(env), l.checkpointOperand(key))
	return scalarCallResult(b, status, expr.Typ), nil
}

// ucontextRecordOffset is the offset of uc_mcontext (whose first member is
// nyanjit's resume record) in glibc's ucontext_t, which headers/ucontext.h
// keeps for the target.
func ucontextRecordOffset(architecture string) (int, error) {
	switch architecture {
	case "arm64":
		return 176, nil
	case "amd64":
		return 40, nil
	case "386":
		return 20, nil // flags, link and the 12-byte stack_t precede uc_mcontext
	}
	return 0, fmt.Errorf("getcontext and swapcontext are not supported on %s", architecture)
}

// contextIntrinsic lowers getcontext(ucp) and swapcontext(oucp, ucp):
//
//	key = __nyancc_getcontext_enter(oucp, marker)     fills the header
//	status = checkpoint(&oucp->uc_mcontext, key)   returns twice
//	swapcontext only, first return: __nyancc_context_switch(ucp)
//
// A context is resumed with a non-zero value, so the first return of the
// checkpoint is told from the second; both give the built-in's result 0.
func (l *intLowerer) contextIntrinsic(expr *frontend.IntExpression) (nyanjit.Value, error) {
	b := l.b
	swap := expr.Callee.Name == frontend.SwapcontextSymbol
	offset, err := ucontextRecordOffset(l.architecture)
	if err != nil {
		return nyanjit.Value{}, err
	}
	enter := l.helperDecl(frontend.ContextEnterSymbol)
	if enter == nil {
		return nyanjit.Value{}, fmt.Errorf("%s: <ucontext.h> declares no %s", expr.Callee.Name, frontend.ContextEnterSymbol)
	}
	want := 1
	if swap {
		want = 2
	}
	args, err := l.jumpArguments(expr, want)
	if err != nil {
		return nyanjit.Value{}, err
	}
	// The marker lies in this function's frame: it is the stack position
	// the context's stack range is checked against.
	marker := l.newStackArea(8, 8)
	address, err := l.functionAddress(enter)
	if err != nil {
		return nyanjit.Value{}, err
	}
	key := b.CallC(l.callTarget(address), args[0], marker)
	status := b.Checkpoint(l.checkpointOperand(l.offsetAddress(args[0], offset)), l.checkpointOperand(key))
	if swap {
		leave := l.helperDecl(frontend.ContextSwitchSymbol)
		if leave == nil {
			return nyanjit.Value{}, fmt.Errorf("%s: <ucontext.h> declares no %s", expr.Callee.Name, frontend.ContextSwitchSymbol)
		}
		target, err := l.functionAddress(leave)
		if err != nil {
			return nyanjit.Value{}, err
		}
		resumed := b.NewLabel()
		b.Branch(b.Compare(b.CastNative(status), ir.BranchNotEqual, b.ConstNative(0)), resumed)
		b.CallC(l.callTarget(target), args[1])
		b.Bind(resumed)
	} else {
		// Keep the checkpoint's result in use so it is not dropped.
		resumed := b.NewLabel()
		b.Branch(b.Compare(b.CastNative(status), ir.BranchNotEqual, b.ConstNative(0)), resumed)
		b.Bind(resumed)
	}
	return b.ConstBits(32, 0), nil
}

// syscallStubTemplate builds the helper behind __nyancc_syscall:
// long stub(long number, long a0, ..., long a4): six arguments are all a
// native call can carry on every supported target. Raw system calls need
// ContextExternal lowering. For the JIT the linked code is repackaged as a
// foreign template, as the freestanding automatic storage helpers are.
func syscallStubTemplate(target compile.Target, jit bool) (intNativeTemplate, error) {
	b := nyanjit.NewBuilder()
	if target.Architecture() == "386" {
		// Arguments are 32-bit stack words (long is 32 bits). The system call
		// takes 64-bit values and passes the low words.
		var args [6]nyanjit.Value
		for i := range args {
			args[i] = b.CastUnsigned(b.ParamBits(32), 64)
		}
		b.Return(b.CastUnsigned(b.Syscall(args[0], args[1], args[2], args[3], args[4], args[5]), 32))
	} else {
		number := b.ParamBits(64)
		var args [5]nyanjit.Value
		for i := range args {
			args[i] = b.ParamBits(64)
		}
		b.Return(b.Syscall(number, args[0], args[1], args[2], args[3], args[4]))
	}
	program, err := b.Finish()
	if err != nil {
		return intNativeTemplate{}, fmt.Errorf("build system call helper: %w", err)
	}
	config := compile.Func{
		ABI: abi.C, Context: compile.ContextExternal,
		Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 4096},
	}
	stub, err := compileIntTemplate(target, loweredIntFunction{program: program}, config, frontend.SyscallStubSymbol)
	if err != nil {
		return intNativeTemplate{}, fmt.Errorf("encode system call helper: %w", err)
	}
	if !jit {
		return stub, nil
	}
	code, err := stub.template.Bytes(nil)
	if err != nil {
		return intNativeTemplate{}, fmt.Errorf("link system call helper: %w", err)
	}
	report := stub.template.Report()
	stub.template = execution.NewTemplate(code, report, nil, execution.CodeOptions{
		ABI: abi.C, Foreign: true, Signature: wordSignature(6),
		StackBytes: report.StackBytes(), WorkspaceBytes: report.WorkspaceBytes(),
	}, goregister.Frame{})
	return stub, nil
}
