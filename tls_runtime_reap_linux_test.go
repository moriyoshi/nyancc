//go:build linux && (amd64 || arm64)

package nyancc

import (
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"golang.org/x/sys/unix"
)

func TestTLSRuntimeReapsExitedThreads(t *testing.T) {
	requireJITHost(t)
	runtime.LockOSThread()
	fd, err := unix.PidfdOpen(unix.Gettid(), unix.O_EXCL) // PIDFD_THREAD
	runtime.UnlockOSThread()
	supported := err == nil
	if supported {
		if err := unix.Close(fd); err != nil {
			t.Fatal(err)
		}
	} else if !errors.Is(err, unix.ENOSYS) && !errors.Is(err, unix.EINVAL) && !errors.Is(err, unix.EPERM) {
		t.Fatalf("probe PIDFD_THREAD: %v", err)
	} else {
		t.Logf("PIDFD_THREAD unavailable (%v), checking cleanup at Close", err)
	}

	functions := make(map[string]uintptr)
	for _, name := range append(tlsRuntimeFunctionNames[:], "pthread_create", "pthread_join", "syscall") {
		addr, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			t.Fatalf("resolve %s: %v", name, err)
		}
		functions[name] = addr
		functions[TLSRuntimeSymbolPrefix+name] = addr
	}
	// Track only posix_memalign allocations: the runtime also calls free for
	// its calloc-allocated state. All fixture calls run serially with joins.
	provider, err := CompileProgramWithSymbols([]TranslationUnit{{Source: `
int posix_memalign(void **, unsigned long, unsigned long);
void free(void *);
static void *blocks[64];
static int allocated, released;
int tracked_alloc(void **out, unsigned long align, unsigned long size) {
    int rc = posix_memalign(out, align, size);
    if (!rc) {
        for (int i = 0; i < 64; ++i) {
            if (!blocks[i]) { blocks[i] = *out; ++allocated; break; }
        }
    }
    return rc;
}
void tracked_free(void *p) {
    for (int i = 0; i < 64; ++i) {
        if (p && blocks[i] == p) { blocks[i] = 0; ++released; break; }
    }
    free(p);
}
int allocations(void) { return allocated; }
int outstanding(void) { return allocated - released; }
`}}, compile.TargetSpec{}, abi.C, NativeSymbols{Functions: functions})
	if err != nil {
		t.Fatal(err)
	}
	defer provider.Close()
	for _, hook := range []struct{ name, wrapper string }{{"posix_memalign", "tracked_alloc"}, {"free", "tracked_free"}} {
		addr, err := provider.native.codes[provider.exports[hook.wrapper]].EntryAddress()
		if err != nil {
			t.Fatal(err)
		}
		functions[TLSRuntimeSymbolPrefix+hook.name] = addr
	}
	const source = `
typedef unsigned long pthread_t;
int pthread_create(pthread_t *, const void *, void *(*)(void *), void *);
int pthread_join(pthread_t, void **);
long syscall(long, long, long);
struct worker_args { int result; int fd; long gettid_nr; long pidfd_nr; int flags; };
static int last_fd;
static thread_local int value = 37;
static void *worker(void *arg) {
    struct worker_args *args = arg;
    if (args->flags) {
        long tid = syscall(args->gettid_nr, 0, 0);
        args->fd = syscall(args->pidfd_nr, tid, args->flags);
    }
    args->result = value++;
    if (value != 38) args->result = -1;
    return nullptr;
}
int run_worker(long gettid_nr, long pidfd_nr, int flags) {
    pthread_t thread;
    struct worker_args args = {-2, -1, gettid_nr, pidfd_nr, flags};
    if (pthread_create(&thread, nullptr, worker, &args)) return -3;
    if (pthread_join(thread, nullptr)) return -4;
    last_fd = args.fd;
    return args.result;
}
int worker_fd(void) { return last_fd; }
int bump(void) { return value++; }
`
	for _, tc := range []struct {
		name       string
		convention abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			before, err := provider.Call("allocations")
			if err != nil {
				t.Fatal(err)
			}
			program, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.convention, NativeSymbols{Functions: functions})
			if err != nil {
				t.Fatal(err)
			}
			closed := false
			defer func() {
				if !closed {
					if err := program.Close(); err != nil {
						t.Error(err)
					}
				}
			}()
			// Keep a TLS block on a live OS thread throughout the sweep.
			type result struct {
				value uintptr
				err   error
			}
			live := make(chan result, 1)
			checkLive := make(chan struct{})
			releaseLive := make(chan struct{})
			liveDone := make(chan struct{})
			go func() {
				defer close(liveDone)
				runtime.LockOSThread()
				defer runtime.UnlockOSThread()
				value, err := program.Call("bump")
				live <- result{value, err}
				select {
				case <-checkLive:
					value, err := program.Call("bump")
					live <- result{value, err}
					<-releaseLive
				case <-releaseLive:
				}
			}()
			defer func() {
				close(releaseLive)
				<-liveDone
			}()
			if got := <-live; got.err != nil || got.value != 37 {
				t.Fatalf("live thread starts with %d, %v; want 37", got.value, got.err)
			}
			before++ // the live thread's allocation
			for i := 1; i <= 8; i++ {
				flags := uintptr(0)
				if supported {
					flags = unix.O_EXCL
				}
				got, err := program.Call("run_worker", unix.SYS_GETTID, unix.SYS_PIDFD_OPEN, flags)
				if err != nil || got != 37 {
					t.Fatalf("worker %d = %d, %v; want 37", i, got, err)
				}
				if supported {
					threadFD, err := program.Call("worker_fd")
					if err != nil || int32(threadFD) < 0 {
						t.Fatalf("worker %d pidfd = %d, %v", i, int32(threadFD), err)
					}
					pollFD := []unix.PollFd{{Fd: int32(threadFD), Events: unix.POLLIN}}
					deadline := time.Now().Add(5 * time.Second)
					n, pollErr := unix.Poll(pollFD, 5000)
					for errors.Is(pollErr, unix.EINTR) && time.Now().Before(deadline) {
						n, pollErr = unix.Poll(pollFD, max(0, int(time.Until(deadline).Milliseconds())))
					}
					closeErr := unix.Close(int(threadFD))
					if pollErr != nil || n != 1 || pollFD[0].Revents&(unix.POLLIN|unix.POLLHUP) == 0 || closeErr != nil {
						t.Fatalf("worker %d exit poll = %d, %#x, %v; close = %v", i, n, pollFD[0].Revents, pollErr, closeErr)
					}
				}
				allocated, err := provider.Call("allocations")
				if err != nil || allocated != before+uintptr(i) {
					t.Fatalf("worker %d allocations = %d, %v; want %d", i, allocated, err, before+uintptr(i))
				}
				outstanding, err := provider.Call("outstanding")
				want := uintptr(i + 1)
				if supported {
					want = 2
				}
				if err != nil || outstanding != want {
					t.Fatalf("worker %d outstanding = %d, %v; want %d (PIDFD_THREAD supported: %t)", i, outstanding, err, want, supported)
				}
			}
			close(checkLive)
			if got := <-live; got.err != nil || got.value != 38 {
				t.Fatalf("live thread after sweeping = %d, %v; want 38", got.value, got.err)
			}
			if err := program.Close(); err != nil {
				t.Fatal(err)
			}
			closed = true
			outstanding, err := provider.Call("outstanding")
			if err != nil || outstanding != 0 {
				t.Fatalf("after Close outstanding = %d, %v; want 0", outstanding, err)
			}
		})
	}
}
