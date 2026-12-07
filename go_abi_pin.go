package nyancc

// Thread pinning for go_abi functions (docs/STUDY-go-abi.md 3.4).
//
// Every C call from a go_abi body is a separate cross-call, and a goroutine may
// move to another OS thread between two of them. State that follows the thread
// (errno, thread_local objects, the floating-point environment, the signal
// mask, mutex ownership, the per-thread locale, thread ids) would then be read
// on a different thread than the one that wrote it. A go_abi function that
// refers to such state, directly or through the nyancc C functions it calls, pins
// its goroutine to its thread for the whole body: runtime.LockOSThread in the
// prologue, runtime.UnlockOSThread before every return. The two are ordinary Go
// functions called with CallGo, so they cost no cross-call.
//
// The pin lasts for one invocation of the function. State carried from one
// invocation (or one go_abi function) to the next is the caller's business, as
// it is for any Go code that uses errno. A panic or runtime.Goexit that leaves a
// go_abi frame skips the unlock: the goroutine stays locked until it exits.

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"reflect"
	"runtime"
)

// goABIPinFunctions supplies the entry addresses of the lock and unlock
// functions. Tests replace it to count calls or to take the pin away.
var goABIPinFunctions = func() (lock, unlock uintptr, err error) {
	return reflect.ValueOf(runtime.LockOSThread).Pointer(), reflect.ValueOf(runtime.UnlockOSThread).Pointer(), nil
}

// pinThread emits the lock at the entry of a pinned go_abi function.
func (l *intLowerer) pinThread(fn *frontend.IntFunction) error {
	pin := fn.GoABIPin
	if pin == nil {
		return nil
	}
	lock, unlock, err := goABIPinFunctions()
	if err != nil || lock == 0 || unlock == 0 {
		if err == nil {
			err = fmt.Errorf("the lock and unlock functions are unavailable")
		}
		return frontend.GoABIErrorf(pin.Pos, pin.Note, fn, "uses %s, which depends on the OS thread, but the thread pin is unavailable (%v): the calling Go code may move to another OS thread between two cross-calls", pin.Reason, err)
	}
	l.pinned = unlock
	l.b.CallGo(l.b.ConstNative(uint64(lock)))
	l.calls = true
	return nil
}

// unpinThread is emitted before every return of a pinned function.
func (l *intLowerer) unpinThread() {
	if l.pinned != 0 {
		l.b.CallGo(l.b.ConstNative(uint64(l.pinned)))
	}
}
