//go:build linux

package nyancc

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
	"golang.org/x/sys/unix"
)

const tlsGetterSymbol = "c:tls:get"
const tlsNodeFDOffset = 8

var tlsRuntimeFunctionNames = [...]string{
	"pthread_key_create", "pthread_key_delete", "pthread_getspecific", "pthread_setspecific",
	"pthread_mutex_init", "pthread_mutex_destroy", "pthread_mutex_lock", "pthread_mutex_unlock",
	"posix_memalign", "memcpy", "calloc", "free", "abort",
}

func bindTLSRuntimeProvider(overrides map[string]uintptr) (map[string]uintptr, func() error, error) {
	addresses := make(map[string]uintptr, len(tlsRuntimeFunctionNames))
	for symbol := range overrides {
		if !strings.HasPrefix(symbol, TLSRuntimeSymbolPrefix) {
			continue
		}
		for _, name := range tlsRuntimeFunctionNames {
			address := overrides[TLSRuntimeSymbolPrefix+name]
			if address == 0 {
				return nil, nil, fmt.Errorf("incomplete TLS runtime provider: missing %q", TLSRuntimeSymbolPrefix+name)
			}
			addresses[name] = address
		}
		return addresses, func() error { return nil }, nil
	}
	lookup, release, err := openNativeLibc()
	if err != nil {
		return nil, nil, err
	}
	for _, name := range tlsRuntimeFunctionNames {
		address, err := lookup(name)
		if err != nil {
			return nil, nil, errors.Join(fmt.Errorf("TLS runtime %s: %w", name, err), release())
		}
		addresses[name] = address
	}
	return addresses, release, nil
}

func tlsThreadFDsAvailable(architecture string) bool {
	if architecture != "amd64" && architecture != "arm64" {
		return false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// PIDFD_THREAD uses the O_EXCL value in the Linux UAPI.
	fd, err := unix.PidfdOpen(unix.Gettid(), unix.O_EXCL)
	if err != nil {
		return false
	}
	_ = unix.Close(fd)
	return true
}

// prepareTLSRuntime creates one pthread key per program. On kernels with
// thread pidfds, a new thread's first access can reclaim blocks whose owners
// have exited. Other blocks remain owned by the program until close.
// Like boundIntTemplates.close, close requires all native calls to have ended.
func prepareTLSRuntime(target compile.Target, size, align int, functions, overrides map[string]uintptr) ([]intNativeTemplate, func() error, error) {
	if size <= 0 || align <= 0 || align&(align-1) != 0 {
		return nil, nil, fmt.Errorf("invalid TLS layout")
	}
	align = max(align, 8)
	headerSize := align
	trackThreads := tlsThreadFDsAvailable(target.Architecture())
	if trackThreads {
		headerSize = max(headerSize, tlsNodeFDOffset+8)
	}
	if size > int(^uint(0)>>1)-headerSize {
		return nil, nil, fmt.Errorf("TLS layout too large")
	}
	addresses, release, err := bindTLSRuntimeProvider(overrides)
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) ([]intNativeTemplate, func() error, error) {
		return nil, nil, errors.Join(err, release())
	}
	var templates []intNativeTemplate
	if trackThreads {
		tracking, err := tlsTrackingTemplate(target)
		if err != nil {
			return fail(fmt.Errorf("generate TLS thread tracking: %w", err))
		}
		templates = append(templates, tracking)
	}
	var keyCreate func(*uint32, uintptr) int32
	var keyDelete func(uint32) int32
	var calloc func(uintptr, uintptr) uintptr
	var free func(uintptr)
	var mutexInit func(uintptr, uintptr) int32
	var mutexDestroy func(uintptr) int32
	var readNative func(*uintptr, uintptr, uintptr) uintptr
	purego.RegisterFunc(&keyCreate, addresses["pthread_key_create"])
	purego.RegisterFunc(&keyDelete, addresses["pthread_key_delete"])
	purego.RegisterFunc(&calloc, addresses["calloc"])
	purego.RegisterFunc(&free, addresses["free"])
	purego.RegisterFunc(&mutexInit, addresses["pthread_mutex_init"])
	purego.RegisterFunc(&mutexDestroy, addresses["pthread_mutex_destroy"])
	purego.RegisterFunc(&readNative, addresses["memcpy"])
	// This state contains an initialized pthread_mutex_t and a list head at
	// offset 64. Linux LP64 pthread mutexes fit in the reserved 64-byte area.
	state := calloc(1, 128)
	if state == 0 {
		return fail(fmt.Errorf("allocate TLS runtime state"))
	}
	if rc := mutexInit(state, 0); rc != 0 {
		free(state)
		return fail(fmt.Errorf("initialize TLS mutex: %d", rc))
	}
	var key uint32
	if rc := keyCreate(&key, 0); rc != 0 {
		mutexDestroy(state)
		free(state)
		return fail(fmt.Errorf("create TLS key: %d", rc))
	}
	closed := false
	closeRuntime := func() error {
		if closed {
			return nil
		}
		closed = true
		rc := keyDelete(key)
		var node uintptr
		readNative(&node, state+64, hostWordBytes)
		for node != 0 {
			var next uintptr
			readNative(&next, node, hostWordBytes)
			if trackThreads {
				var word uintptr
				readNative(&word, node+tlsNodeFDOffset, 8)
				if fd := int(word); fd >= 0 {
					_ = unix.Close(fd)
				}
			}
			free(node)
			node = next
		}
		mr := mutexDestroy(state)
		free(state)
		var errs []error
		if rc != 0 {
			errs = append(errs, fmt.Errorf("delete TLS key: %d", rc))
		}
		if mr != 0 {
			errs = append(errs, fmt.Errorf("destroy TLS mutex: %d", mr))
		}
		errs = append(errs, release())
		return errors.Join(errs...)
	}
	for name, address := range addresses {
		functions[TLSRuntimeSymbolPrefix+name] = address
	}
	b := nyanjit.NewBuilder()
	call := func(name string, args ...nyanjit.Value) nyanjit.Value {
		if hostNativeBits == 32 {
			// A 32-bit C call returns its word in EAX: CallC would read EDX:EAX.
			word := abi.Word{Bits: abi.NativeWidth}
			signature := abi.Signature{Params: slices.Repeat([]abi.Word{word}, len(args)), Results: []abi.Word{word}}
			return b.Call(abi.C, callSlot(b, TLSRuntimeSymbolPrefix+name), signature, args...)[0]
		}
		return b.CallC(callSlot(b, TLSRuntimeSymbolPrefix+name), args...)
	}
	nonzero := b.NewLabel()
	existing := b.CastNative(call("pthread_getspecific", b.ConstNative(uint64(key))))
	b.Branch(b.IsZero(existing), nonzero)
	b.Return(existing)
	b.Bind(nonzero)
	slot := nyanjit.StackData[uint64](b)
	failed := b.NewLabel()
	rc := call("posix_memalign", slot.Addr(), b.ConstNative(uint64(align)), b.ConstNative(uint64(size+headerSize)))
	b.Branch(b.CompareImmediate(rc, ir.BranchNotEqual, 0), failed)
	// posix_memalign stores one pointer word, not the 64 bits of the slot.
	allocation := b.CastNative(slot.Load())
	payload := b.Add(allocation, b.ConstNative(uint64(headerSize)))
	call("memcpy", payload, b.Symbol(tlsImageSymbol), b.ConstNative(uint64(size)))
	rc = call("pthread_setspecific", b.ConstNative(uint64(key)), payload)
	b.Branch(b.CompareImmediate(rc, ir.BranchNotEqual, 0), failed)
	rc = call("pthread_mutex_lock", b.ConstNative(uint64(state)))
	b.Branch(b.CompareImmediate(rc, ir.BranchNotEqual, 0), failed)
	head := b.ConstNative(uint64(state + 64))
	if trackThreads {
		freeAddress := b.Load64(b.Symbol(TLSRuntimeSymbolPrefix + "free"))
		fd := b.CallC(callSlot(b, tlsTrackThreadSymbol), head, freeAddress)
		b.Store64(b.Add(allocation, b.ConstNative(tlsNodeFDOffset)), fd)
	}
	storeNativeWord(b, allocation, loadNativeWord(b, head))
	storeNativeWord(b, head, allocation)
	rc = call("pthread_mutex_unlock", b.ConstNative(uint64(state)))
	b.Branch(b.CompareImmediate(rc, ir.BranchNotEqual, 0), failed)
	b.Return(payload)
	b.Bind(failed)
	call("abort")
	b.Return(b.ConstNative(0))
	program, err := b.Finish()
	if err != nil {
		return nil, nil, errors.Join(err, closeRuntime())
	}
	unit, err := compile.Lower(target, program, compile.Func{ABI: abi.C, Context: compile.ContextForeign, Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 4096}})
	if err != nil {
		return nil, nil, errors.Join(err, closeRuntime())
	}
	tmpl, err := unit.Template()
	if err != nil {
		return nil, nil, errors.Join(err, closeRuntime())
	}
	templates = append(templates, intNativeTemplate{name: tlsGetterSymbol, template: tmpl})
	return templates, closeRuntime, nil
}
