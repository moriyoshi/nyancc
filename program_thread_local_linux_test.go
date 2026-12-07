//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"runtime"
	"sync"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestProgramThreadLocalStorage(t *testing.T) {
	const definitions = `
static int ordinary[] = {3, 5, 7};
static int callback(void) { return 17; }
thread_local int shared = 11;
_Thread_local int *address_init = &ordinary[2];
thread_local int (*function_init)(void) = &callback;
alignas(64) thread_local unsigned char aligned[16];
static thread_local struct { int n; int data[3]; } record = {4, {0, 6, 0}};

int local_value(int replacement) {
    static thread_local int value = 23;
    int old = value;
    value = replacement;
    return old;
}

int compound_value(int replacement) {
    int *value = &(static thread_local int){31};
    int old = *value;
    *value = replacement;
    return old;
}

int check_initializers(void) {
    return *address_init == 7 && function_init() == 17 && record.n == 4
           && record.data[0] == 0 && record.data[1] == 6 && record.data[2] == 0
           && aligned[3] == 0 && ((unsigned long)aligned & 63) == 0;
}

unsigned long tls_address(void) { return (unsigned long)aligned; }
`
	const accesses = `
extern thread_local int shared;
int set_shared(int replacement) {
    extern _Thread_local int shared;
    int old = shared;
    shared = replacement;
    return old;
}
int get_shared(void) { return shared; }
`
	for _, entry := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(entry.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{{Source: definitions}, {Source: accesses}}, compile.TargetSpec{}, entry.abi)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := program.Close(); err != nil {
					t.Error(err)
				}
			})
			const threadCount = 4
			var ready, done sync.WaitGroup
			ready.Add(threadCount)
			proceed := make(chan struct{})
			addresses := make([]uintptr, threadCount)
			for i := range addresses {
				done.Go(func() {
					runtime.LockOSThread()
					defer runtime.UnlockOSThread()
					check := func(name string, want uintptr, args ...uintptr) {
						if got, err := program.Call(name, args...); err != nil || got != want {
							t.Errorf("thread %d %s = %d, %v, want %d", i, name, got, err, want)
						}
					}
					value := uintptr(100 + i)
					check("check_initializers", 1)
					check("set_shared", 11, value)
					check("local_value", 23, value)
					check("compound_value", 31, value)
					address, err := program.Call("tls_address")
					if err != nil || address == 0 || address%64 != 0 {
						t.Errorf("thread %d address = %#x, %v", i, address, err)
					}
					addresses[i] = address
					ready.Done()
					<-proceed
					check("get_shared", value)
					check("local_value", value, value+1)
					check("compound_value", value, value+1)
					check("tls_address", address)
				})
			}
			ready.Wait()
			close(proceed)
			done.Wait()
			seen := make(map[uintptr]bool)
			for i, address := range addresses {
				if seen[address] {
					t.Errorf("thread %d shares TLS address %#x with another thread", i, address)
				}
				seen[address] = true
			}
		})
	}
}

func TestThreadLocalNativeInterop(t *testing.T) {
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(libc)
	functions := make(map[string]uintptr)
	for _, name := range []string{"pthread_create", "pthread_join", "__errno_location"} {
		address, err := purego.Dlsym(libc, name)
		if err != nil {
			t.Fatal(err)
		}
		functions[name] = address
	}
	functions["host_thread_local"] = functions["__errno_location"]
	const source = `
typedef unsigned long pthread_t;
int pthread_create(pthread_t *, const void *, void *(*)(void *), void *);
int pthread_join(pthread_t, void **);
int *__errno_location(void);
extern thread_local int host_thread_local;
static thread_local int state = 7;

static void *worker(void *data) {
    int *result = data;
    int old = host_thread_local;
    host_thread_local = 29;
    int matches = &host_thread_local == __errno_location() && *__errno_location() == 29;
    host_thread_local = old;
    *result = state++ + matches;
    return nullptr;
}

int check_threads(void) {
    pthread_t worker_a, worker_b;
    int a = -1, b = -1;
    state = 91;
    if (pthread_create(&worker_a, nullptr, worker, &a) != 0) return 0;
    int started = pthread_create(&worker_b, nullptr, worker, &b) == 0;
    int joined_a = pthread_join(worker_a, nullptr) == 0;
    int joined_b = started ? pthread_join(worker_b, nullptr) == 0 : 0;
    return joined_a && joined_b && a == 8 && b == 8 && state == 91;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		program, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, flavor, NativeSymbols{Functions: functions})
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, program, "check_threads", 1)
		if err := program.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
