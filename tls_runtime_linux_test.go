//go:build linux

package nyancc

import (
	"runtime"
	"sync"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestTLSRuntimeThreadIsolation(t *testing.T) {
	testNativePlatform(t)
	target, err := compile.NewTarget(compile.TargetSpec{})
	if err != nil {
		t.Fatal(err)
	}
	functions := make(map[string]uintptr)
	templates, closeRuntime, err := prepareTLSRuntime(target, 16, 64, functions, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer closeRuntime()
	binding, err := bindIntTemplatesWithExternal(templates, map[string]frontend.NativeDataObject{tlsImageSymbol: {Size: 16, Align: 64, Contents: []byte{42}}}, functions, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer binding.close()
	address, err := binding.codes[tlsGetterSymbol].EntryAddress()
	if err != nil {
		t.Fatal(err)
	}
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(libc)
	memcpyAddress, err := purego.Dlsym(libc, "memcpy")
	if err != nil {
		t.Fatal(err)
	}
	var readNative func(*byte, uintptr, uintptr) uintptr
	purego.RegisterFunc(&readNative, memcpyAddress)
	var get func() uintptr
	purego.RegisterFunc(&get, uintptr(address))
	const count = 8
	values := make(chan uintptr, count)
	release := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			ptr := get()
			var initial byte
			readNative(&initial, ptr, 1)
			if ptr%64 != 0 || initial != 42 || get() != ptr {
				values <- 0
			} else {
				values <- ptr
			}
			<-release
		}()
	}
	seen := map[uintptr]bool{}
	for i := 0; i < count; i++ {
		ptr := <-values
		if ptr == 0 || seen[ptr] {
			t.Errorf("invalid or duplicate TLS pointer %#x", ptr)
		}
		seen[ptr] = true
	}
	close(release)
	wg.Wait()
}
