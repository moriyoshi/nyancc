//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/nyanjit/nyancc/internal/frontend"
)

var pinLocks, pinUnlocks atomic.Int64

//go:noinline
func countingLock() {
	pinLocks.Add(1)
	runtime.LockOSThread()
}

//go:noinline
func countingUnlock() {
	pinUnlocks.Add(1)
	runtime.UnlockOSThread()
}

// countPins makes the pin functions count their calls for one test.
func countPins(t *testing.T) {
	t.Helper()
	saved := goABIPinFunctions
	goABIPinFunctions = func() (uintptr, uintptr, error) {
		return reflect.ValueOf(countingLock).Pointer(), reflect.ValueOf(countingUnlock).Pointer(), nil
	}
	t.Cleanup(func() { goABIPinFunctions = saved })
	pinLocks.Store(0)
	pinUnlocks.Store(0)
}

const pinSource = `
#include <errno.h>
static void set(int v) { errno = v; }
static int get(void) { return errno; }
typedef long (*callback)(long);
[[nyancc::go_abi]] int via_callees(int v) { set(v); return get(); }
[[nyancc::go_abi]] int direct(int v) { errno = v; return errno; }
[[nyancc::go_abi]] int early(int v) {
  for (int i = 0; i < 3; i++) { set(v + i); if (i == 1) return get(); }
  return -1;
}
[[nyancc::go_abi]] int through(callback cb, int v) { set(v); cb(v); return get(); }
[[nyancc::go_abi]] int plain(int v) { return v + 1; }
`
const pinNestedSource = pinSource + `
[[nyancc::go_abi]] int caller_of_pinned(int v) { return direct(v) + plain(v); }
`

// A go_abi function that uses errno, directly or through the nyancc C functions
// it calls, holds the thread pin for its whole body and releases it on every
// return; one that does not use thread state does not pin.
func TestGoABIThreadPinBalanced(t *testing.T) {
	countPins(t)
	program := goABIMustCompile(t, pinSource, libcSymbols(t, "__errno_location"))
	cb := purego.NewCallback(func(n uintptr) uintptr { runtime.Gosched(); return n })
	for _, tc := range []struct {
		name  string
		args  []uintptr
		want  uintptr
		locks int64
	}{
		{"via_callees", []uintptr{21}, 21, 1},
		{"direct", []uintptr{22}, 22, 1},
		{"early", []uintptr{30}, 31, 1},
		{"through", []uintptr{cb, 23}, 23, 1},
		{"plain", []uintptr{1}, 2, 0},
	} {
		before := pinLocks.Load()
		if got := goABICall(t, program, tc.name, tc.args...); got != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, got, tc.want)
		}
		if locks := pinLocks.Load() - before; locks != tc.locks {
			t.Errorf("%s locked %d times, want %d", tc.name, locks, tc.locks)
		}
		if pinLocks.Load() != pinUnlocks.Load() {
			t.Errorf("%s left the pin unbalanced: %d locks, %d unlocks", tc.name, pinLocks.Load(), pinUnlocks.Load())
		}
	}
}

// errno set by one cross-call is read by the next on the same thread, with many
// goroutines running and the pinned body calling back into Go (which yields).
func TestGoABIThreadPinKeepsErrno(t *testing.T) {
	old := runtime.GOMAXPROCS(8)
	defer runtime.GOMAXPROCS(old)
	program := goABIMustCompile(t, pinSource, libcSymbols(t, "__errno_location"))
	cb := purego.NewCallback(func(n uintptr) uintptr { runtime.Gosched(); return n })
	stop := make(chan struct{})
	var noise sync.WaitGroup
	for i := 0; i < 8; i++ {
		noise.Add(1)
		go func() {
			defer noise.Done()
			for {
				select {
				case <-stop:
					return
				default:
					runtime.Gosched()
				}
			}
		}()
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 3000; i++ {
				v := uintptr(g*10000 + i)
				if got := goABICall(t, program, "through", cb, v); got != v {
					t.Errorf("errno changed between cross-calls: wrote %d, read %d", v, got)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(stop)
	noise.Wait()
}

// Without a usable pin a function that depends on the thread is refused, with
// the reference named.
func TestGoABIThreadStateWithoutPinIsDiagnosed(t *testing.T) {
	saved := goABIPinFunctions
	goABIPinFunctions = func() (uintptr, uintptr, error) { return 0, 0, nil }
	defer func() { goABIPinFunctions = saved }()
	for _, tc := range []struct{ source, want string }{
		{pinSource, `"__errno_location"`},
		{`#include <fenv.h>
#pragma STDC FENV_ACCESS ON
[[nyancc::go_abi]] int f(void) { return fegetround(); }`, `"fegetround"`},
	} {
		err := compileGoABISources(t, libcSymbols(t, "__errno_location", "fegetround"), tc.source)
		wantGoABIError(t, err, `go_abi function`, "thread pin is unavailable", tc.want)
	}
	// Functions without thread state do not need it.
	if err := compileGoABISources(t, nil, `[[nyancc::go_abi]] int f(int x) { return x; }`); err != nil {
		t.Fatal(err)
	}
}

// A caller that is not itself thread-dependent calls a pinned go_abi function:
// one lock, one unlock, in the callee only.
func TestGoABIThreadPinNested(t *testing.T) {
	if !frontend.GoABISplit {
		t.Skip("direct calls between go_abi functions need Go's split prologue (go1.27)")
	}
	countPins(t)
	program := goABIMustCompile(t, pinNestedSource, libcSymbols(t, "__errno_location"))
	if got := goABICall(t, program, "caller_of_pinned", 5); got != 5+6 {
		t.Errorf("caller_of_pinned = %d", got)
	}
	if pinLocks.Load() != 1 || pinUnlocks.Load() != 1 {
		t.Errorf("locks %d, unlocks %d, want 1 and 1", pinLocks.Load(), pinUnlocks.Load())
	}
}
