package nyancc

import (
	"fmt"
	"runtime"

	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func freestandingEntrySignature(fn *frontend.IntFunction, arch string) (int, bool) {
	returnsStatus := frontend.CompatibleCType(fn.Result.Unqualified(), frontend.TargetIntType)
	if !returnsStatus && !fn.Result.IsVoid() {
		return -1, false
	}
	return processEntryArity(fn, arch), returnsStatus
}

// HasFreestandingEntry reports whether the program defines an external _start.
// Its signature is checked by RunFreestanding.
func (p *Program) HasFreestandingEntry() bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return !p.closed && p.native != nil && p.exports["_start"] != ""
}

// RunFreestanding calls the external _start function. It must return int or
// void and take either no arguments or (int, char **). args includes the
// program name when supplied. An int return is the status; void returns zero.
// Arguments and their terminating null pointer remain valid until _start returns.
func (p *Program) RunFreestanding(args []string) (int, error) {
	if p == nil {
		return 0, execution.ErrClosed
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.native == nil || p.closed {
		return 0, execution.ErrClosed
	}
	if p.exports["_start"] == "" {
		return 0, fmt.Errorf("freestanding startup requires an external definition of _start")
	}
	if p.freestandingArity < 0 {
		return 0, fmt.Errorf("freestanding _start must take void or (int, char **) and return int or void")
	}
	var pin runtime.Pinner
	defer pin.Unpin()
	words, err := pinProgramArguments(args, p.freestandingArity, &pin)
	if err != nil {
		return 0, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	status, err := p.callWordsLocked("_start", words)
	if err != nil {
		return 0, fmt.Errorf("call _start: %w", err)
	}
	if !p.freestandingReturnsStatus {
		return 0, nil
	}
	return int(int32(status)), nil
}
