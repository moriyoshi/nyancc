//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestProgramTLSRuntimeProvider(t *testing.T) {
	functions := make(map[string]uintptr)
	for _, name := range []string{
		"pthread_key_create", "pthread_key_delete", "pthread_getspecific", "pthread_setspecific",
		"pthread_mutex_init", "pthread_mutex_destroy", "pthread_mutex_lock", "pthread_mutex_unlock",
		"posix_memalign", "memcpy", "calloc", "free", "abort",
	} {
		address, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			t.Skipf("host does not expose %s: %v", name, err)
		}
		functions[TLSRuntimeSymbolPrefix+name] = address
	}
	var realKeyCreate func(uintptr, uintptr) int32
	purego.RegisterFunc(&realKeyCreate, functions[TLSRuntimeSymbolPrefix+"pthread_key_create"])
	var creates atomic.Int32
	functions[TLSRuntimeSymbolPrefix+"pthread_key_create"] = purego.NewCallback(func(key, destructor uintptr) int32 {
		creates.Add(1)
		return realKeyCreate(key, destructor)
	})

	const source = `thread_local int value = 11;
int next(void) { return value++; }
int _start(void) { return next(); }
`
	for _, tc := range []struct {
		name       string
		convention abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			creates.Store(0)
			program, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.convention, NativeSymbols{Functions: functions})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := program.Close(); err != nil {
					t.Error(err)
				}
			})
			if got := creates.Load(); got != 1 {
				t.Fatalf("provider key creation called %d times, want 1", got)
			}
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			if got, err := program.RunFreestanding(nil); err != nil || got != 11 {
				t.Fatalf("_start() = %d, %v; want 11", got, err)
			}
			if got, err := program.Call("next"); err != nil || got != 12 {
				t.Fatalf("next() = %d, %v; want 12", got, err)
			}
		})
	}
}

func TestProgramTLSRuntimeProviderIncomplete(t *testing.T) {
	functions := map[string]uintptr{TLSRuntimeSymbolPrefix + "pthread_key_create": 1}
	_, err := CompileProgramWithSymbols([]TranslationUnit{{Source: "thread_local int value; int read_value(void) { return value; }\n"}}, compile.TargetSpec{}, abi.C, NativeSymbols{Functions: functions})
	if err == nil || !strings.Contains(err.Error(), "incomplete TLS runtime provider") {
		t.Fatalf("incomplete TLS provider error = %v, want TLS provider error", err)
	}
}
