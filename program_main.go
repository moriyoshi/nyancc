package nyancc

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

const (
	mainSetEnvSymbol        = "c:startup:fesetenv"
	mainErrnoLocationSymbol = "c:startup:__errno_location"
)

func hostedMainArity(fn *frontend.IntFunction, arch string) int {
	if !frontend.CompatibleCType(fn.Result.Unqualified(), frontend.TargetIntType) {
		return -1
	}
	return processEntryArity(fn, arch)
}

func processEntryArity(fn *frontend.IntFunction, arch string) int {
	if fn.Variadic {
		return -1
	}
	if len(fn.Params) == 0 {
		return 0
	}
	// char **argv: plain char is one type whatever its signedness, which the
	// unit may have overridden (-fsigned-char), so accept both.
	signed := frontend.PointerTo(frontend.PointerTo(frontend.TargetPlainChar(frontend.TargetFor(arch).WithPlainChar(frontend.CharSigned))))
	unsigned := frontend.PointerTo(frontend.PointerTo(frontend.TargetPlainChar(frontend.TargetFor(arch).WithPlainChar(frontend.CharUnsigned))))
	if len(fn.Params) == 2 &&
		frontend.CompatibleCType(fn.Params[0].Typ.Unqualified(), frontend.TargetIntType) &&
		(frontend.CompatibleCType(fn.Params[1].Typ.Unqualified(), signed) || frontend.CompatibleCType(fn.Params[1].Typ.Unqualified(), unsigned)) {
		return 2
	}
	return -1
}

func pinProgramArguments(args []string, arity int, pin *runtime.Pinner) ([]uintptr, error) {
	if len(args) > math.MaxInt32 {
		return nil, fmt.Errorf("argument count exceeds the range of C int")
	}
	for _, arg := range args {
		if strings.IndexByte(arg, 0) >= 0 {
			return nil, fmt.Errorf("program argument contains a NUL byte")
		}
	}
	if arity != 2 {
		return nil, nil
	}
	argv := make([]uintptr, len(args)+1)
	pin.Pin(&argv[0])
	for i, arg := range args {
		value := make([]byte, len(arg)+1)
		copy(value, arg)
		pin.Pin(&value[0])
		argv[i] = uintptr(unsafe.Pointer(&value[0]))
	}
	return []uintptr{uintptr(len(args)), uintptr(unsafe.Pointer(&argv[0]))}, nil
}

// RunMain starts a hosted C program with int main(void) or
// int main(int, char **). args includes the program name when supplied.
// Returning from main terminates the process through the C exit function.
// RunMain returns only when startup or termination fails.
func (p *Program) RunMain(args []string) (err error) {
	if p == nil {
		return execution.ErrClosed
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.native == nil || p.closed {
		return execution.ErrClosed
	}
	if p.exports["main"] == "" {
		return fmt.Errorf("no external definition of main")
	}
	if p.mainArity < 0 {
		return fmt.Errorf("hosted main must have type int (void) or int (int, char **)")
	}
	if p.mainEntry == "" {
		return fmt.Errorf("hosted startup requires GNU libc on Linux amd64, arm64 or 386")
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	words, err := pinProgramArguments(args, p.mainArity, &pin)
	if err != nil {
		return err
	}

	lookup, release, openErr := openNativeLibc()
	if openErr != nil {
		return fmt.Errorf("open C library for hosted startup: %w", openErr)
	}
	defer func() { err = errors.Join(err, release()) }()
	// Keep main and any termination callbacks on one C thread. Keep argv
	// pinned through exit because a callback can retain the strings.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := initializeCLocale(lookup); err != nil {
		return fmt.Errorf("initialize C environment: %w", err)
	}
	status, err := p.native.codes[p.mainEntry].Call(words...)
	if err != nil {
		return fmt.Errorf("call main: %w", err)
	}
	if status == 1 {
		return fmt.Errorf("cannot select the default floating-point environment")
	}
	return fmt.Errorf("C exit function returned")
}

func initializeCLocale(lookup func(string) (uintptr, error)) error {
	locale, err := lookup("setlocale")
	if err != nil {
		return err
	}
	threadLocale, err := lookup("uselocale")
	if err != nil {
		return err
	}
	var setLocale func(int32, string) uintptr
	purego.RegisterFunc(&setLocale, locale)
	const lcAll = 6 // GNU libc LC_ALL.
	const globalLocale = ^uintptr(0)
	if prev, _, _ := purego.SyscallN(threadLocale, globalLocale); prev == 0 || setLocale(lcAll, "C") == 0 {
		return fmt.Errorf("cannot select the initial C locale")
	}
	return nil
}

// Begin and end execution on one foreign stack so main and exit callbacks
// observe the C thread state without intermediate calls into the Go runtime.
func hostedMainTemplates(target compile.Target, main, exit string, arity int, convention abi.Flavor) ([]intNativeTemplate, string, error) {
	b := nyanjit.NewBuilder()
	signature := &frontend.IntFunction{Result: frontend.TargetIntType}
	var args []nyanjit.Value
	if arity == 2 {
		frontendTarget := frontend.TargetFor(target.Architecture())
		argvType := frontendTarget.PointerTo(frontendTarget.PointerTo(frontend.TargetPlainChar(frontendTarget)))
		signature.Params = []frontend.IntParameter{{Typ: frontend.TargetIntType}, {Typ: argvType}}
		args = []nyanjit.Value{b.ParamBits(32), b.ParamNative()}
	}
	const defaultEnv = ^uintptr(0) // GNU libc FE_DFL_ENV on Linux amd64 and arm64.
	fail := b.NewLabel()
	result := b.CallC(callSlot(b, mainSetEnvSymbol), b.ConstNative(uint64(defaultEnv)))
	result = b.CastUnsigned(result, 32)
	b.Branch(b.Compare(result, ir.BranchNotEqual, b.ConstBits(32, 0)), fail)
	errno := b.CallC(callSlot(b, mainErrnoLocationSymbol))
	b.Store32(errno, b.ConstBits(32, 0))
	status := b.CallC(callSlot(b, main), args...)
	b.CallC(callSlot(b, exit), b.CastUnsigned(status, 32))
	b.Return(b.ConstBits(32, 2))
	b.Bind(fail)
	b.Return(b.ConstBits(32, 1))
	program, err := b.Finish()
	if err != nil {
		return nil, "", err
	}
	const entry = "c:startup:main"
	ct, err := compileIntTemplate(target, loweredIntFunction{program: program}, compile.Func{
		ABI: abi.C, Context: compile.ContextForeign,
		Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 4096},
	}, entry)
	if err != nil {
		return nil, "", err
	}
	if convention == abi.C {
		return []intNativeTemplate{ct}, entry, nil
	}
	gateway, err := lowerGoGateway(signature, entry)
	if err != nil {
		return nil, "", err
	}
	goEntry := "go:" + entry
	gt, err := compileIntTemplate(target, gateway, managedGoConfig(), goEntry)
	if err != nil {
		return nil, "", err
	}
	return []intNativeTemplate{ct, gt}, goEntry, nil
}
