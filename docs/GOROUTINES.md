# Goroutines and channels in C programs (`<nyancc/go.h>`)

Status: phases 1 to 3 of docs/PLAN-goroutines.md (channels, `GO`, `select`, timers, wait groups, mutexes, once; the host API of "Host API" below).

A C23 program compiled into a JIT `Program` can start goroutines and exchange data over Go channels. The surface is one header, `<nyancc/go.h>`, with functions and macros (no keywords). The runtime is Go's own: a channel is a Go `chan`, a goroutine is a Go goroutine running C code that nyancc compiled as a managed Go function (`[[nyancc::go_abi]]`, docs/STUDY-go-abi.md). The embedder supplies nothing: `CompileProgram` binds the header's operations to its runtime.

```c
#include <nyancc/go.h>

[[nyancc::go_abi]] void worker(go_chan in, go_chan out) {
    long *v = __nyancc_alloca(sizeof *v);       /* element memory: C memory */
    while (go_chan_recv(in, v)) {                /* false: closed and drained */
        *v *= 2;
        if (!go_chan_send(out, v)) return;       /* false: the program is closing */
    }
    go_chan_close(out);
}

[[nyancc::go_abi]] long run(long n) {
    go_chan a = go_chan_make(sizeof(long), 0), b = go_chan_make(sizeof(long), 8);
    GO(worker, a, b);
    ...
}
```

The Go host calls `run` with `Program.Call` or `GoFunc`; C `main` cannot (see "Rules").

## API

All names are in `headers/nyancc/go.h`.

| Name | Meaning |
|---|---|
| `go_chan` | `unsigned long`: a channel handle (index and generation; 0 is never valid). |
| `go_chan_make(elem_size, cap)` | A channel of `cap` elements of `elem_size` bytes (0 to 65,535); `cap` 0 is unbuffered. A macro (it passes the program's identity). |
| `bool go_chan_send(ch, const void *elem)` | Blocks until sent. `false`: the program is closing. Closed channel: fatal. |
| `bool go_chan_recv(ch, void *elem)` | Blocks until an element arrives. `false`: closed and drained, or the program is closing. |
| `bool go_chan_try_send(ch, const void *elem)` | Never blocks. `true`: sent. `false`: no room or no receiver. Closed: fatal. |
| `int go_chan_try_recv(ch, void *elem)` | Never blocks. 1: received. 0: nothing ready. -1: closed and drained. |
| `void go_chan_close(ch)` | Closes. Closing twice is fatal. |
| `size_t go_chan_len(ch)`, `go_chan_cap(ch)` | Buffered count and capacity. |
| `void go_chan_free(ch)` | Forgets the channel; the handle is invalid afterwards. |
| `go_shutdown()` | `true` once `Program.Close` has started (tells a closed channel from a closing program after `false`). |
| `GO(f, a, ...)` | Starts a goroutine running `f(a, ...)`. |

`GO(f, ...)`: `f` is a `[[nyancc::go_abi]]` function with external linkage, at most four parameters, each an integer or a pointer (not floating point; pointers must point to C memory), and exactly as many arguments as parameters. The result is ignored. `f` is named by its identifier (`GO` passes the name as a string literal; the runtime looks it up once per call site), so nothing takes the address of a go_abi function. A misuse (unknown or static function, a C-ABI function, wrong count, a floating-point parameter) is a fatal error at the first execution of that `GO`, with a message.

### Select

```c
go_case *cs = __nyancc_alloca(2 * sizeof *cs);       /* C memory, like element pointers */
cs[0] = GO_RECV_CASE(jobs, &job);                      /* job: C memory */
cs[1] = GO_SEND_CASE(results, &result);
switch (go_select(cs, 2, false)) {
case 0: if (cs[0].ok) { /* job received */ } else { /* jobs is closed and drained */ } break;
case 1: /* result sent */ break;
case GO_SELECT_CLOSING: return;                         /* the program is closing */
}
```

| Name | Meaning |
|---|---|
| `go_case` | `{ go_chan chan; void *elem; int kind; int ok; }`. Build with `GO_SEND_CASE(ch, ptr)` and `GO_RECV_CASE(ch, ptr)` (compound literals: assign them to elements of a C-memory array). |
| `int go_select(cases, n, has_default)` | A macro. Blocks until a case is ready and performs it; returns its index. Channel 0 in a case: never ready (Go's nil channel; clear `chan` to retire a closed channel from a loop). `has_default`: returns `GO_SELECT_DEFAULT` (-1) instead of blocking. `GO_SELECT_CLOSING` (-2): the program is closing and no case was ready (it may also be chosen when one was). `n` of 0 with no default blocks until the program closes. |
| `cases[i].ok` | Set by `go_select` for every case: 1 for the chosen send and for a receive that stored an element, else 0 (a closed and drained channel leaves the element untouched). |

**Fairness.** Among the ready cases the choice is uniformly random, as with Go's `select`: `go_select` polls the cases in a uniformly random order and, when none is ready and there is no default, waits in `reflect.Select` over the channels of the cases plus the program's quit channel, so it has Go's semantics, including a panic for a send on a closed channel. At most 65,534 cases. A stale or wrong-kind handle in a case, a kind other than the two macros' and a null element pointer (for an element size above 0) are fatal with a message.

### Time

| Name | Meaning |
|---|---|
| `long long go_now_ns()` | Nanoseconds on a monotonic clock that starts at 0 with the process. |
| `bool go_sleep_ns(ns)` | A macro. Sleeps at least `ns` nanoseconds; `false` if the program is closing (the sleep ends at once). `ns <= 0` returns `true` (`false` if closing) at once. |
| `void go_yield()` | `runtime.Gosched`. |
| `go_chan go_after(ns)` | A macro. A channel of 8-byte elements (the `go_now_ns()` of the moment) that receives one element after `ns` nanoseconds; use it as a case for a timeout. |
| `go_chan go_tick(ns)` | A macro. The same every `ns` nanoseconds (fixed rate; a tick that finds the buffer full is dropped; `ns` must be positive). |
| `bool go_timer_stop(ch)` | Stops the timer behind `ch` and keeps the channel; `true` if it was pending (an element already sent stays). Not a timer channel: fatal. |

A timer channel is an ordinary channel of element size 8 and capacity 1 (receive, `try_recv`, `len`, select cases work), freed with `go_chan_free`, which also stops the timer. Timers that are neither freed nor stopped are stopped at `Program.Close`. A pending timer is not a goroutine: it costs one runtime timer; nothing is left running after stop, free or Close.

### Wait group, mutex, once

Each is a handle of the same generation table as channels (a stale handle, or one of another kind, is fatal with a message that names both kinds), made by a macro and ended by a free function; what a program never frees is released at `Program.Close`.

| Name | Meaning |
|---|---|
| `go_wg go_wg_make()`, `go_wg_free(wg)` | |
| `go_wg_add(wg, long delta)`, `go_wg_done(wg)` | A counter that would become negative is fatal. |
| `bool go_wg_wait(wg)` | Blocks until the counter is zero (returns at once if it is). `false`: the program is closing. The group can be used again after it reached zero. |
| `go_mutex go_mutex_make()`, `go_mutex_free(m)` | |
| `bool go_mutex_lock(m)` | Blocks until the lock is held (`true`), or returns `false` if the program is closing before it could be taken: a free mutex is taken even then, and on `false` the caller must not unlock. Not recursive; no owner (any goroutine may unlock, as with `sync.Mutex`); contended waiters are served in no promised order. |
| `bool go_mutex_trylock(m)`, `void go_mutex_unlock(m)` | Unlocking an unlocked mutex is fatal. |
| `go_once go_once_make()`, `go_once_free(o)` | |
| `int go_once_begin(o)`, `go_once_end(o)` | `go_once_begin` returns 1 to exactly one caller, which runs the initializer and calls `go_once_end`; every other caller blocks until then and returns 0 (and 0 at once when it is long done); -1: the program is closing while it waited. `go_once_end` without a begin that returned 1 is fatal. |

```c
if (go_once_begin(once) == 1) { init(); go_once_end(once); }
```

Why a pair and not `go_once_do(o, f)`: the callback would be a second Go entry (`Program.Call`) made from a goroutine that already holds the program's read lock, which deadlocks `Close` (a waiting writer blocks the nested reader), and it would take a name literal and arguments like `GO`. The pair runs the initializer in the caller's own function, with its locals. An initializer that never reaches `go_once_end` blocks the waiters until `Close` (they get -1).

## Host API (Go code sharing channels and sync objects with C)

A `Program` that includes `<nyancc/go.h>` has a runtime (one per program, made at compile time). Go code of the embedder can make channels, wait groups and mutexes that C uses by handle, and view the ones C made. A handle is the `uintptr` that C holds as `go_chan`, `go_wg` or `go_mutex`: pass it as an argument of `Program.Call`, or take it from a C function's result. A program that does not include the header has no runtime and every constructor returns an error saying so.

```go
in, _ := nyancc.MakeChan[int64](p, 0)        // *Chan[int64]; C sees a go_chan of 8-byte elements
go func() { for i := int64(1); i <= 10; i++ { in.Send(i) } }()
total, _ := p.Call("sum", in.Handle(), 10)   // a go_abi function that go_chan_recv's ten times
```

| Name | Meaning |
|---|---|
| `func (p *Program) NewChan(elemSize, capacity int) (uintptr, error)` | A channel as `go_chan_make` makes it; returns its handle. View it with `ChanOf`. |
| `func MakeChan[T any](p *Program, capacity int) (*Chan[T], error)` | A channel of `T` in the program's table. |
| `func RegisterChan[T any](p *Program, ch chan T) (*Chan[T], error)` | Puts a channel that the host made into the table (a non-nil, bidirectional `chan T`; buffered elements are shared). Two registrations give two handles of one channel. |
| `func ChanOf[T any](p *Program, handle uintptr) (*Chan[T], error)` | A typed view of the channel that a handle names (made by C, by `NewChan` or registered). |
| `Chan[T]`: `Handle() uintptr`, `Chan() chan T`, `Len()`, `Cap()` | The handle for C; the Go channel itself (select, range). |
| `Send(v T) error`, `TrySend(v T) (sent bool, err error)` | `ErrChanClosed` for a closed channel (Go would panic); `Send` returns `execution.ErrClosed` if the program began to close while it waited. |
| `Recv() (v T, ok bool)`, `TryRecv() (v T, ready, ok bool)` | `ok` false: closed and drained, or (`Recv`) the program is closing. `TryRecv` is a select with a default: `ready` false means nothing could be received, otherwise `ok` is false only for a closed, drained channel. |
| `Close() error`, `Free() error` | `Close` is `go_chan_close` (a second one is `ErrChanClosed`). `Free` is `go_chan_free`: the handle becomes invalid, the Go channel is untouched. |
| `func (p *Program) Closing() <-chan struct{}` | Closed when `Program.Close` begins: the host's quit case for a `select` over `Chan()` (nil for a program without the header). |
| `func (p *Program) NewWaitGroup() (*WaitGroup, error)`, `func (p *Program) WaitGroup(handle uintptr) (*WaitGroup, error)` | Make, or view a `go_wg_make` one. `Handle()`, `Add(delta int) error` (a negative counter is an error, not fatal), `Done() error`, `Wait() error` (`execution.ErrClosed` if closing), `Free() error`. |
| `func (p *Program) NewMutex() (*Mutex, error)`, `func (p *Program) Mutex(handle uintptr) (*Mutex, error)` | Make, or view a `go_mutex_make` one. `Handle()`, `Lock() error` (`execution.ErrClosed` if closing before it was taken), `TryLock() (bool, error)`, `Unlock() error` (unlocking an unlocked mutex is an error), `Free() error`. Not recursive, no owner: Go and C goroutines may unlock each other's locks. |
| `ErrInvalidHandle`, `ErrChanClosed` | Wrapped by (or returned for) the errors above. |

**One channel, two views.** A channel of the handle table is one Go channel whose element type follows the element size (`uint8` ... `uint64`, `[16]byte`, `[24]byte`, `[32]byte`, else `[size]byte` through reflect; docs/PLAN-goroutines.md section 4). `Chan[T]` does not convert through an adapter goroutine or a copy: it views the same runtime channel (the same `hchan`: buffer, wait queues, close state) as a `chan T`. That is sound because `T` must be pointer-free: numbers, bools, `uintptr`, and arrays and structs of them (no string, slice, map, interface, pointer, channel or func, at any depth: a Go heap pointer must not cross, and C cannot make one), at most 65,535 bytes. The Go runtime moves `elemsize` bytes with the channel's own element type and never consults the static type of the view, and there is nothing in the buffer for the collector to scan. The same holds the other way round for `RegisterChan`: the table views the host's `chan T` as the canonical channel of its size. The cost is none per operation: `Chan()` is the plain Go channel (measured 38 ns for a send plus a receive of a 16-byte element on a buffered channel at one proc, plain Go 39); `Send` and `Recv` add a non-blocking attempt and a `select` with the quit channel on the slow path (46 ns); `ChanOf` is 68 ns (a lookup and the reflect type of `T`), `MakeChan` plus `Free` 250 ns. The element's padding bytes and float bit patterns are copied as they are (a NaN stays the same NaN). Rejected: a channel of `[N]byte` for everything with a conversion on each operation (a copy and no `chan T` for the host to select on), a bridge goroutine between a `chan T` and the table's channel (changes `len`, `cap`, close timing and unbuffered rendezvous), and a table of `any` that C reaches by reflection (slow for every C operation).

**Lifetime and who closes.** A handle made by the host lives until `Free`, `go_chan_free` (or the wait group and mutex frees) or `Program.Close`, which releases what is left, host objects included: afterwards the handles are invalid (`ChanOf` returns `ErrInvalidHandle`, C is fatal), the constructors return `execution.ErrClosed`, and a `Chan[T]` still works as a plain Go channel (its `Send` and `Recv` return at once if they would have to wait). Closing follows Go: the sender closes, whichever language it is. `Chan.Close` and `go_chan_close` are one close; the second is an error in Go and fatal in C. `Program.Close` is unchanged: it closes the quit channel, blocked C operations and host `Send`, `Recv`, `Wait` and `Lock` return, and it then waits for the calls in progress. A host goroutine blocked directly on `Chan()` (a bare `<-ch`) is released only by the other side or a close, so select on `Program.Closing()` too.

**Misuse is an error.** A freed, invented or reused-slot handle, a handle of another program, a handle of another kind (a wait group where a channel was asked for), and an element size that differs from `T`'s are errors wrapping `ErrInvalidHandle`, naming both kinds or sizes; a `T` that contains a pointer-like type is an error naming the type; none of these panics. Handles are process-wide numbers, so a handle of another live program is refused by the accessors (C accepts it, as before). Misuse that Go itself panics on, a send on or close of a closed channel, is `ErrChanClosed` on `Chan[T]`; the same on the C side is fatal as before.

**Rules for C that exchange handles.** Handles cross as plain integers (`uintptr` arguments of `Program.Call`, `unsigned long` results). Elements still cross as bytes of C memory: the host's `T` must have the layout of the C type (a C struct and a Go struct of the same field types, with no padding surprises: check `unsafe.Sizeof` against `sizeof`).

## Rules, all diagnosed

- **Only `[[nyancc::go_abi]]` functions can use the header.** Every operation is a call into Go's runtime, which can block, grow the stack or collect; a plain C function runs on the system stack for the call and cannot. A plain C function that calls one is a compile error naming the operation and the function (`go_chan_send (<nyancc/go.h>) is called in "f", which is not a go_abi function ...`). The driver's own run mode starts a C `main`, so it cannot use the header: goroutines are for embedders that call go_abi functions with `Program.Call` or `GoFunc`.
- **JIT programs only.** `-o`, `-emit-object`, `-emit-go-system-stack`, `-emit-syso`, `-emit-go-asm` and the freestanding executable refuse a unit that includes the header with the reason (the runtime is the running process's). Use `<threads.h>` there.
- **Element memory is C memory.** The pointer of `send`, `recv`, `try_send` and `try_recv` must point to a static or global object, `malloc`ed memory or an `__nyancc_alloca` block (heap-backed, function lifetime). The address of an automatic object is refused (go_abi rule: the goroutine stack can move while a call blocks); the diagnostic says so. Elements are copied by value as bytes: no Go pointer can be an element (the C frame is invisible to the collector).
- **Handles are checked.** A stale handle (freed), a reused slot (the generation differs), 0 or an invented value ends the program with `nyancc: <nyancc/go.h>: invalid channel handle 0x...`. Sending on a closed channel and closing twice are Go panics (`send on closed channel`, `close of closed channel`); a panic ends the process unless recovered in Go, as any Go panic through a call-out. Handles are process-wide numbers: a live channel of another program works, a closed program's handle is invalid.
- **Limits.** Element size below 65,536 bytes, capacity below 2^30, at most 67,108,864 live channels (1,048,576 on 386; 32-bit handles keep 12 bits of generation there), `GO` takes at most four arguments.
- **Preemption.** In a go_abi function every loop without `return`, `goto`, labels, `defer` and clean-ups (a `switch` inside the loop is fine since phase 2; a case label of a switch outside the loop is not) is wrapped in an async-safe scope (nyanjit docs/ir.md 7.1), so `while (!*flag) x++;` is preempted by the Go scheduler and does not stall the garbage collector. A loop that has one of those constructs (`return`, `goto`, a label, `defer`, a clean-up, or a case label of an outer switch), and every loop of a function that can raise, keeps the plain code: an infinite loop there that calls nothing stalls stop-the-world (loops that block on a channel or call C are fine). Needs Go 1.27; the wrapping is on for all go_abi code. Measured: a flag set after 50 ms is seen 2 to 350 microseconds after it is stored, and `runtime.GC()` finishes (300 to 500 ms with one P and a spinning loop) on arm64, amd64 and 386 (the amd64 host took 0.65 to 1 s for the collection).

## Closing

Every call of an entry holds the program's read lock for its whole duration, so `Program.Close` waits for all goroutines that C code started. `Close` first closes a program-wide quit channel that every blocking operation also waits on: they return `false`, `go_shutdown()` is `true`, and the goroutines are expected to return. The same holds for `go_select` (-2), `go_sleep_ns`, `go_wg_wait`, `go_mutex_lock` (when it would have to wait) and `go_once_begin` (-1); tested with 70 goroutines blocked in all of them. **A goroutine that ignores `false` and keeps looping makes `Close` wait for ever.** Operations that do not block keep working during the shutdown. A goroutine that `GO` started but that had not yet entered its function when `Close` began never runs (its entry fails with `ErrClosed`). After `Close` the program's channels are freed.

## Cost

Measured 2026-12-09 on the arm64 Cortex host (Go 1.27.4, core 5, `go test -bench GoChan -benchtime 1000000x`; `-cpu 1,2,8` rows agree within 10%). Each operation is a Go call (about 1 ns) plus the Go channel work plus a handle lookup, and a blocking operation waits with a `select` on the quit channel (after one non-blocking attempt).

| Operation | go_abi C | pure Go |
|---|---|---|
| unbuffered, producer and consumer on goroutines | 223 to 245 ns per element | 130 to 155 |
| buffered (64) | 56 to 59 ns | 43 to 45 |
| `try_send` plus `try_recv` pair (buffered 1) | 46 ns (23 per operation) | |
| `go_chan_len` | 3 ns | |
| `GO` plus a goroutine that closes a channel plus `recv` plus make/free | 1,050 to 1,600 ns | 360 to 520 (goroutine only) |

The same benchmarks on the amd64 host (vienne, WSL2, `-cpu 1`): unbuffered 161 ns (pure Go 114), buffered 33 ns (25), try pair 27 ns, `go_chan_len` 4 ns, `GO` round trip 1,490 ns (282). On a native GOARCH=386 process (same host): unbuffered 280 ns (184), buffered 59 ns (39), try pair 47 ns, `go_chan_len` 7 ns, `GO` round trip 2,200 ns (464).

Phase 2 operations, same method (`-bench 'Go(Select|WaitGroup|Mutex|Once|FanOut|After)' -benchtime 1000000x -cpu 1`, ns per operation; the pure Go column is the same loop written in Go):

| Operation | arm64 C / Go | amd64 (vienne) C / Go | 386 native C / Go |
|---|---|---|---|
| `go_select`, 2 cases, both ready, plus a `try_send` to refill | 222 / 70 | 207 / 43 | 281 / 63 |
| `go_select`, 2 cases, none ready, default | 212 / 46 | 212 / 33 | 245 / 48 |
| `go_wg_add` + `go_wg_done` | 32 / 14 | 9.9 / 5.0 | 21 / 8.6 |
| `go_mutex_lock` + `go_mutex_unlock`, uncontended | 42 / 9.1 | 26 / 3.0 | 41 / 4.6 |
| `go_once_begin` after it is done | 14 / 0.3 | 5.3 / 0.4 | 10.8 / 2.3 |
| `GO` + `go_wg_done` in the goroutine + `go_wg_add`, per goroutine | 1,200 / 580 | 1,590 / 600 | 2,310 / 576 |
| `go_after` + `go_chan_free` (timer made and stopped) | 630 | 372 | 572 |

**Tuned 2026-12-10** (docs/PLAN-goroutines.md section 12; arm64 core 5, `-cpu 1`, medians of 7 alternating runs against the tree before the change; ns per operation):

| Operation | before | after | pure Go |
|---|---|---|---|
| `go_select`, 2 cases, both ready | 226 (3 allocs) | 62 (0) | 72 |
| `go_select`, 2 cases, none ready, default | 215 (3 allocs) | 30 (0) | 45 |
| `go_select`, 2 cases, one is a send | 254 | 68 | 78 |
| `go_select` that blocks (a partner feeds two channels) | 473 | 375 | 242 |
| `go_mutex_lock` + `unlock`, uncontended | 42 to 55 | 20.6 | 9.1 |
| `go_wg_add` + `go_wg_done` | 32 | 24.8 | 13.9 |
| `go_once_begin` after it is done | 14 | 3.1 | 0.3 |
| 16-byte element, unbuffered / buffered (64) / try pair | 427 / 102 / 97 (reflect) | 276 / 59 / 55 | 185 / 45 / 41 |
| `GO` + goroutine that closes a channel + `recv` + make/free | 1,240 | 844 | 390 (goroutine only) |
| `go_chan_make` + `go_chan_free` | 288 (304 B, 2 allocs) | 209 (240 B, 2 allocs) | 61 |
| `go_after` + `go_chan_free` | 648 | 539 | |
| unbuffered, buffered (64) per element | 247 / 57.5 | 247 / 55 | 184 / 44 |

amd64 (vienne, WSL2, `-cpu 1`): select both ready 210 to 48.5 (Go 43), select with default 204 to 35, mutex 26 to 8.5, once 5.3 to 4.0, 16-byte unbuffered 315 to 184, `GO` round trip 1,600 to 639, make/free 245 to 199. `-cpu 4` on arm64 agrees (select 308 to 62, mutex contended 44 to 20, 16-byte buffered 145 to 58, `GO` 1,378 to 942).

What moved, and why: a `go_select` first polls its cases without blocking (typed channels, no reflection, uniformly random among the ready ones through a lazy Fisher-Yates shuffle) and goes to `reflect.Select` only when nothing is ready and there is no default; the mutex is an atomic word with a queue of waiters only under contention, the wait group an atomic counter and the once an atomic state; elements of 16, 24 and 32 bytes have typed channels (other sizes still use reflect); `GO` resolves the function once (the entry caches its `*execution.Code`) and runs on a pool of at most 64 idle goroutines per program, whose stacks have already grown (a fresh goroutine pays for a stack copy through the generated frames); the handle table links an object into its program's list under the table lock instead of a second lock and a map.

**What stays, and why** (intrinsic, measured on a Go twin with the same quit channel): a blocking channel operation waits in a two-case `select` with the program's quit channel, and that `select` costs about 80 to 95 ns more than a plain blocking send or receive on the park path (Go twin, unbuffered, `-cpu 1`: plain 156 to 180, with a quit case 264, with a try-first and a quit case 240); a channel with room or a partner never reaches it. Taking the quit case away would need `Close` to close every channel (a blocked sender then panics and is recovered), which makes sends during the shutdown fail even when there is room and changes what `try_recv` of an empty channel reports: not done (see PLAN-goroutines section 12). The call-out itself is about 1 ns, the handle lookup 2 to 3 ns.

**Threads.** A goroutine that holds `runtime.LockOSThread` costs one OS thread while it is parked: a go_abi function that uses `errno`, thread-local objects or other thread-affine library functions is pinned (docs/IMPLEMENTATION_DEFINED.md, go_abi), so 200 parked pinned goroutines measured 11 to 209 threads (amd64: 16 to 208) and the threads are not retired in the run. The same functions without the pin stay at 11 to 13. No mitigation is planned; keep thread-affine calls out of goroutines that park.

## Not supported

Host-side access to once and timers (the host API covers channels, wait groups and mutexes), channels as elements, C `main` as a user of the header, blocking from C-ABI functions, floating-point arguments to `GO`, a once callback, a recursive or owner-checked mutex, a read-write lock, condition variables, a timer reset.
