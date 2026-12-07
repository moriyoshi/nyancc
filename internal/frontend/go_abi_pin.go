package frontend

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
)

// goABIThreadAffine names C library functions whose behaviour or result depends
// on the calling thread. errno is reached through __errno_location.
var goABIThreadAffine = map[string]bool{
	"__errno_location": true, "strerror": true, "perror": true,
	"uselocale": true, "localeconv": true, "nl_langinfo": true,
	"pthread_self": true, "pthread_mutex_lock": true, "pthread_mutex_unlock": true,
	"pthread_mutex_trylock": true, "pthread_mutex_timedlock": true,
	"pthread_cond_wait": true, "pthread_cond_timedwait": true,
	"pthread_getspecific": true, "pthread_setspecific": true, "pthread_sigmask": true,
	"pthread_setcancelstate": true, "pthread_setcanceltype": true, "pthread_testcancel": true,
	"mtx_lock": true, "mtx_unlock": true, "mtx_trylock": true, "mtx_timedlock": true,
	"cnd_wait": true, "cnd_timedwait": true, "thrd_current": true, "tss_get": true, "tss_set": true,
	"sigprocmask": true, "sigsuspend": true, "sigpending": true, "sigwait": true, "sigtimedwait": true,
	"sigaltstack": true, "gettid": true, "sched_getcpu": true, "flockfile": true,
	"funlockfile": true, "ftrylockfile": true,
	"fegetround": true, "fesetround": true, "fegetenv": true, "fesetenv": true,
	"feholdexcept": true, "feupdateenv": true, "feclearexcept": true, "feraiseexcept": true,
	"fetestexcept": true, "fegetexceptflag": true, "fesetexceptflag": true,
}

// GoABIPin says why a go_abi function pins its thread, and where.
type GoABIPin struct {
	Reason string
	Pos    SourcePosition
	Note   string
}

// goABIThreadState reports the first thread-affine reference of fn, following
// direct calls into other nyancc C functions (not go_abi ones, which pin for
// themselves), or nil.
func goABIThreadState(fn *IntFunction) *GoABIPin {
	seen := make(map[*IntFunction]bool)
	var find func(fn *IntFunction, root bool) *GoABIPin
	find = func(fn *IntFunction, root bool) *GoABIPin {
		if seen[fn] {
			return nil
		}
		seen[fn] = true
		var found *GoABIPin
		set := func(pos SourcePosition, note, reason string) {
			if found != nil {
				return
			}
			found = &GoABIPin{Reason: reason, Pos: pos, Note: note}
		}
		GoABIWalk(fn, func(stmt *IntStatement, expr *IntExpression) {
			if found != nil {
				return
			}
			pos, note := GoABIPosition(stmt, expr)
			if !root {
				pos, note = SourcePosition{}, ""
			}
			switch {
			case expr.Op == "object" && expr.Object != nil && expr.Object.ThreadLocal:
				set(pos, note, fmt.Sprintf("thread-local object %q", expr.Object.Name))
			case (expr.Op == "call" || expr.Op == "function") && expr.Callee != nil:
				callee := expr.Callee
				if goABIThreadAffine[callee.Name] && callee.Definition == nil {
					set(pos, note, fmt.Sprintf("%q", callee.Name))
				} else if expr.Op == "call" && callee.Definition != nil && !callee.GoABI && !callee.Definition.Library {
					if inner := find(callee.Definition, false); inner != nil {
						if root {
							inner.Pos, inner.Note = pos, note
							inner.Reason = fmt.Sprintf("%q, which uses %s", callee.Name, inner.Reason)
						}
						found = inner
					}
				}
			}
		}, nil)
		if found == nil && (fn.FenvAccess || fn.FenvRound != FenvDynamic) {
			found = &GoABIPin{Reason: "the floating-point environment (FENV_ACCESS or a rounding pragma)", Pos: fn.GoABIPos}
		}
		return found
	}
	return find(fn, true)
}
