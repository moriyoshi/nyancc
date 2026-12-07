# Plan: goroutines and channels for user C programs

Status: 2026-12-10. Phases 1 to 3 implemented (see "Phase 1 status", "Phase 2 status" and "Phase 3 status" at the end); phases 4 and 5 not started. User guide: docs/GOROUTINES.md.

## 1. What "expose" means

A C23 program compiled by nyancc into a JIT `Program` can start goroutines, communicate over Go channels, `select`, wait on groups, sleep, and exchange channels with its Go host. It uses ordinary C syntax: no new keywords (standing rule), so the surface is a bundled header `<nyancc/go.h>` with functions and macros.

Out of scope for v1: objects, `-o` executables, `.syso` and Go assembly output (they carry no Go runtime: every use is a compile error naming the reason, as `go_abi` already does). The existing `<threads.h>` stays the answer there.

## 2. What we build on (verified in the tree, see docs/STUDY-go-abi.md and IMPLEMENTATION_DEFINED.md "go_abi")

- A `[[nyancc::go_abi]]` function is a managed Go function on the goroutine stack. It calls Go call-outs (`extern "Go"` prototypes resolved from `NativeSymbols.GoFunctions`): scalars and `uintptr` only, the Go function may block, grow the stack, collect or panic.
- Go-to-Go calls between go_abi functions work (recursion too). Split prologues need Go 1.27, which we require.
- Calls into C are cross-calls (about 160 ns); C code runs on the system stack for the call.
- Thread pinning, unwinding in status form and result handling already exist.

Consequence that shapes the design: **only go_abi code can block on a channel**, because blocking needs a goroutine to park, and plain C-ABI code runs on g0 during a call. This is a restriction, enforced at compile time (fail-stop), not worked around.

## 3. Surface (`<nyancc/go.h>`)

```c
typedef struct go_chan go_chan;          /* opaque handle, 64 bits (index + generation) */

go_chan go_chan_make(size_t elem_size, size_t cap);   /* cap 0 = unbuffered */
bool    go_chan_send(go_chan, const void *elem);      /* false: closed -> raises per policy */
bool    go_chan_recv(go_chan, void *elem);            /* false: closed and drained */
bool    go_chan_try_send(go_chan, const void *elem);
bool    go_chan_try_recv(go_chan, void *elem, bool *ok);
void    go_chan_close(go_chan);
size_t  go_chan_len(go_chan), go_chan_cap(go_chan);

void go_spawn(void (*fn)(void *), void *arg);         /* fn must be a go_abi function */
#define GO(f, ...)                                    /* sugar: wraps args into a heap block */

int  go_select(go_case *cases, size_t n, bool has_default);   /* index chosen, -1 default */
#define GO_SEND_CASE(ch, ptr) / GO_RECV_CASE(ch, ptr)

void go_sleep_ns(long long), go_yield(void);
typedef struct go_wg go_wg;  go_wg_add/done/wait;   go_mutex lock/unlock/trylock; go_once
long long go_after(long long ns /* channel of time */);        /* time.After equivalent */
```

All of these are `extern "Go"` call-outs whose Go side is the runtime in section 4. `go_chan` is a struct wrapping `uint64_t` so type checking catches mixing with integers. `GO(f, ...)` is a macro only; it packs arguments into a block allocated with `malloc`, passed as `arg`, and freed by the trampoline.

Compile-time rules (all diagnosed with position and name, none silent):
- `go_chan_send/recv/select/sleep/wg_wait/mutex_lock` (the blocking calls) are accepted only in `go_abi` functions. A plain C function that calls them is an error naming the call; the non-blocking `try_*`, `len`, `cap`, `close`, `go_spawn`, `go_wg_done`, `go_mutex_unlock` are allowed from C-ABI code too, through the ordinary callback path if phase 1 shows one exists (otherwise go_abi only).
- `go_spawn` takes a function whose address resolves to a go_abi function; the "address of a go_abi function cannot be taken" rule is relaxed for this one use (the macro takes the entry symbol, not a C pointer).
- Element size is fixed at `go_chan_make`; send and recv check nothing but the pointer: sizes are the program's business. Elements are copied as bytes. **No Go heap pointers cross** (the frame and the elements are invisible to the collector, same rule as call-outs).

## 4. Runtime (Go side, root package, `go_runtime.go`)

- **Handle table.** `go_chan` is `generation<<32 | index` into a mutex-protected slab owned by the `Program`. The table holds the real channel (`chan` of a sized byte array, built with `reflect.ArrayOf`; fast paths for 1, 2, 4 and 8 byte elements using `chan uint8/uint16/uint32/uint64`). A stale or foreign handle is a fatal error with a message (fail-stop), never undefined behaviour.
- **Lifetime.** Channels live until `Program.Close`; `go_chan_free` is explicit and optional. Closed-and-drained channels may be reclaimed by a sweep on `Close`. This is a documented leak model, not a hidden one.
- **Goroutines.** `go_spawn` is a Go function that starts `go func(){ call entry(arg) }()`. The entry is the go_abi function's Go entry (the Program's own `GoFunc`), so the new goroutine really runs C-compiled code on its own Go stack. A panic in a goroutine is Go's panic: it crashes the process as in Go. A `raise` that reaches the entry is a boundary (docs/DESIGN-unwind.md): the program stops with the existing message.
- **Select.** `reflect.Select` for the general case (mixed element sizes); a two-case fast path later if measurements justify it.
- **sync.** `go_wg`, `go_mutex`, `go_once` are handles in the same table, wrapping `sync.WaitGroup`, `sync.Mutex`, `sync.Once`.
- **Deadlock.** If every goroutine is parked Go reports `all goroutines are asleep` as usual; goroutines blocked in C calls are not parked, and nothing special is added.
- **Registration cost.** Call-outs are resolved through `NativeSymbols.GoFunctions`; the runtime registers its table automatically when the unit includes `<nyancc/go.h>`, so users do not supply it. A `Program` option `Config.NoGoRuntime` can refuse the header.

## 5. Interactions

- **Thread pinning.** Channel ops need no thread affinity, but a goroutine that uses errno, TLS, etc. is already pinned by go_abi rules. A goroutine that blocks while pinned holds its OS thread: documented cost.
- **C calls from goroutines.** A goroutine in a long C call (cross-call) occupies an M, as in cgo. Many concurrent such goroutines create many threads; `GOMAXPROCS` does not limit them. Documented.
- **Unwinding.** `try/catch` inside a goroutine works in status form like any go_abi function; the goroutine entry is a hard boundary.
- **Memory safety.** Elements and `arg` blocks live in C memory (malloc). Pointers to automatic objects of the spawning function are refused by the existing go_abi rule (they may move or die); the diagnostic is reused and extended to `go_spawn` arguments.
- **Preemption.** Go preempts goroutines with signals; go_abi frames run on the goroutine stack, so nyanjit's preemption contract for managed code applies. Phase 0 must confirm tight C-compiled loops in go_abi bodies are preemptible, or document that they are not (a goroutine spinning in managed code without calls would starve others only if async preemption cannot see it).
- **Host exchange.** Host helpers: `Program.NewChan(elemSize, cap) go_chan` and the generic `nyancc.Chan[T]` wrapper that exposes the Go `chan T` for `T` of fixed size, so host and C can share channels. `Program.Go(entry, arg)` already exists as `GoFunc`; add a goroutine-starting convenience only if the user asks.
- **386, amd64.** Same code; only the `uintptr` width differs (handles stay 64 bits, passed as two words on 386 through the existing multi-word call-out path, or kept 32 bits there: decide in phase 1).

## 6. Phases

0. **Spike (1 agent, no tree changes beyond tests/scratch).** Measure on arm64 and amd64: (a) a go_abi function blocking on a Go channel through a call-out; (b) goroutine spawned from C-compiled code running a go_abi entry; (c) async preemption of a tight loop in a go_abi body; (d) whether a C-ABI function can call a Go call-out at all (cgocallback path), including blocking in the callback; (e) cost per operation (call-out about 160 ns expected). Output: numbers and a go/no-go note in this file.
1. **Runtime and header for unbuffered/buffered channels, `go_spawn`, `GO`.** Handle table, call-outs, header, compile-time rules, tests with a differential Go program as oracle (same producer/consumer written in Go, output compared).
2. **`go_select`, timers, `go_wg`, `go_mutex`, `go_once`.**
3. **Host exchange API and docs** (`docs/FRONTEND-API.md` unaffected; add `docs/GOROUTINES.md` for users, update IMPLEMENTATION_DEFINED.md).
4. **Hardening:** fuzz (random producer/consumer graphs against a Go reference), stress under `-race`-free runs with the memory-capped runner, vienne amd64 run, 386 after the 386 JIT lands.
5. **Optional:** C-ABI callers blocking (only if phase 0(d) shows a sound path), two-case select fast path, `go_chan_free` sweep.

**Phase 0 results (2026-12-09, arm64 Cortex host, Go 1.27.4, CGO_ENABLED=1 unless noted; (e) and (f) and the tight-loop hang also on amd64/WSL2).** Scratch tests and raw logs are outside the tree (the spike was kept out of the repository because (c) hangs by design).

| Question | Verdict | Evidence |
|---|---|---|
| (a) go_abi blocks on a Go channel through a call-out | yes | 1,000,000 values, producer and consumer both go_abi: unbuffered 183 ns/value at GOMAXPROCS 1 (pure Go 182), 152-177 ns at 2 and 8 procs (pure Go 158-172); buffered(64) 46 ns (pure Go 45), 49-55 ns at 2 and 8 procs. The call-out adds about 1 ns; the cost is Go's channel. Mixed C producer and Go consumer is the same. |
| (b) spawn from C through a call-out | yes | The entry is `Program.GoFunc(name, &fn)` (no C entry, no address: `CEntryAddress` fails by design); `go func(){ fn(arg) }()` in the call-out works. 1,000 goroutines parked in go_abi code on a channel: 1,002 goroutines, threads 6 to 23 (GOMAXPROCS 20) and 4 to 4 at GOMAXPROCS 1, no thread per goroutine; all results correct. Spawn+run+finish of a trivial go_abi body: 555 ns (plain Go goroutine 273 ns); a `GoFunc` entry call is 272 ns (reflect.MakeFunc), `Program.Call` 84 ns, so the runtime should keep one `Program.Call`-style function value per entry (not `GoFunc` per spawn). |
| (c) async preemption of a go_abi loop | **no for loops without a call** | `while (!*flag) x++` with a flag set after 50 ms: GOMAXPROCS 1 hangs (killed by `timeout`, exit 124; SIGQUIT shows the goroutine running in `nyanjit.generated`); GOMAXPROCS 2 plus a concurrent `runtime.GC()` hangs too (stop-the-world waits for the spinner for ever, the whole process stalls). Managed frames are registered `FuncFlagAsm`, which makes `isAsyncSafePoint` false. A pure Go loop is preempted in 73 ms (control). A loop that makes a C cross-call each iteration returns in 51-63 ms and `runtime.GC()` returns in 1.3 ms during it (probably the cross-call is a syscall-like state, so the P is retaken: question 2 in section 7). A loop that calls a Go call-out returns in 50-72 ms **only if the call-out has a stack-check prologue**: with a frameless leaf call-out (`func(){}`) the loop took 537 ms (no stack check, so the cooperative request is not seen). Channel operations always have one. |
| (d) C-ABI function calls a call-out | no | Compile error (`only a go_abi body can call a Go function directly; a C-ABI body would need a callback thunk, which does not exist`), also for taking the address. Closest mechanism: a purego `NewCallback` passed as a function pointer (cgocallback). It can block on a channel: 200 goroutines each in `Program.Call` of a C function whose callback blocks give 210 threads (12 before; CGO_ENABLED=0: 204), and the threads stay after release (Go never retires them within the run). Round trip C to callback to Go and back, non-blocking: 759 ns (CGO 1), 551 ns (CGO 0). |
| (e) errno in a goroutine that blocks | yes | 200 goroutines blocked in a pinned go_abi function (errno set, call-out parks on a channel, errno read back): all 200 correct; threads 11 to 209 (amd64: 16 to 208). The same bodies without errno: threads 11 to 13. The pin costs one OS thread per parked goroutine, as the plan says; the threads stay afterwards. |
| (f) panic and `raise` in a spawned goroutine | yes, as claimed | A Go panic in a call-out crashes the process with a Go traceback through `nyanjit.generated` and the entry (exit 2); `recover` in the goroutine's own defer catches it across the managed frame. A `raise` with no handler in the goroutine's entry prints `nyancc: unwind: raise of &E: no handler in this thread's chain (no clean-up has run)` and aborts (SIGABRT, exit 2); `try/catch` inside the goroutine works. The message is the existing unwind message, not the word "boundary". Same on amd64. |

Go/no-go: **go**, with one blocker found and a restriction to document. The blocker: a go_abi loop with no call-out and no C call in it cannot be preempted and stalls every stop-the-world, so goroutines that run user loops are unsafe next to GC. Resolve in phase 1 by one of: (1) nyancc inserts a safe-point on loop back edges of go_abi bodies (a call-out to a tiny Go function with a stack-check prologue every N iterations; costs about 2 ns per poll and N bounds it; blocked by nothing); (2) ask nyanjit for a managed-function registration without `FuncFlagAsm` and with unsafe-point data, so async preemption may stop it at the loop back edges (see the question list). The plan takes (1) now and asks (2) in parallel.

Each phase ends with gofmt/vet, the memory-capped full suite, amd64 on vienne, and JOURNAL/TODO updates.

## 7. Decisions needed from the user

1. **Surface:** header with functions and macros (recommended; no new keywords) versus a generated Go-style layer (rejected: needs keywords or a preprocessor of our own).
2. **Blocking from plain C code:** forbidden at compile time in v1 (recommended; honest, matches how go_abi works) versus pursuing a callback path in phase 5.
3. **Handle type:** 64-bit generation+index handle (recommended: catches stale handles) versus raw pointer to a pinned Go object (rejected: Go pointers must not cross).
4. **Element model:** fixed byte-size copies, no Go pointers (recommended).
5. **Lifetime:** channels live until `Program.Close` plus optional free (recommended).
6. **nyanjit asks:** none expected. If phase 0 shows async preemption of managed loops is not guaranteed, that goes to the nyanjit session as a question, with a reproducer.
7. **Preemption of go_abi loops (new from phase 0).** Recommended: nyancc inserts a poll on loop back edges of go_abi bodies that contain no call (a call-out to a frame-carrying Go no-op every N iterations, N a power of two chosen by the loop's cost), switchable per function by an attribute only if the user asks; versus documenting "go_abi loops must call something" (rejected: an unbounded stall of the whole process, not just the goroutine).
8. **Spawn takes an entry index, not a pointer.** go_abi functions have no address and no thunk; `GO(f, ...)` expands to a registry index of the entry (the runtime builds one `Program.Call`-style function per go_abi external at bind, 84 ns per call, rather than `GoFunc`'s 272 ns reflect wrapper). Section 3's "the macro takes the entry symbol" is the right reading; `go_spawn` cannot take a C function pointer.
9. **Program.Close and live goroutines.** Every entry call holds the Program's read lock for its whole duration, so `Close` blocks until all goroutines started from C have finished. Recommended: document it, and make the runtime's `Close` close a program-wide quit channel that the blocking call-outs also select on, so blocked goroutines return an error value that the C code must check (the other option, abandoning the goroutines, would leave them running freed code).
10. **Threads.** Pinned (errno) and C-blocked goroutines cost one OS thread each (measured 200 to 200 threads, never retired in the run). Document as in section 5 and add the number; no mitigation planned in v1. Blocking from plain C code stays forbidden (decision 2): the callback route works but is the same price and 4 to 5 times slower per crossing.

**Questions for the nyanjit session (from phase 0):**

1. Can a `ContextGoManaged` function with `AssumePointerFree` be registered without `FuncFlagAsm`, with pcdata marking the prologue/epilogue and any cross-call or Go-call window as unsafe points, so that `isAsyncSafePoint` is true elsewhere (all registers are saved by `asyncPreempt`, and a pointer-free frame has no live-pointer map problem)? If not, which Go runtime condition forbids it? Reproducer (needs only the nyancc tree): a go_abi function `long tight(volatile long *flag) { long x = 0; while (!*flag) x++; return x; }` called through `Program.GoFunc` while another goroutine sets `*flag` after `time.Sleep(50ms)`; with GOMAXPROCS(1) it never returns, and with GOMAXPROCS(2) and `runtime.GC()` called meanwhile the whole process stalls.
2. Does the cross-call (C call out of a managed frame) enter a syscall-like state (`entersyscall`) on every call, or only when long? Phase 0 saw a loop that calls `abs` each iteration preempted in about 60 ms with GOMAXPROCS 1, which suggests the P is retaken during the call; confirm it is intended and stable.
3. For a go_abi body that parks (blocks on a channel in a call-out): confirm that the stack is movable and scannable while parked (the stack-growth tests cover growth; a parked frame during GC with many goroutines, 1,000 in phase 0, passed).

## 8. nyanjit answers (2026-12-09)

- Cause confirmed: managed frames carry `FuncFlagAsm` and an unsafe-point table that marks them unsafe (`backend/goregister/register_linux_abi64.go`), by design; nyanjit's README documents that call-free JIT loops can delay GC and stop-the-world.
- Every managed C call goes through `runtime.cgocall` (`entersyscall`/`exitsyscall` around each call, short or long), which is why loops with a C call are preempted. Stable by design.
- A parked go_abi frame is safe to scan and move during GC (pointer-free registration, tests listed by nyanjit).
- Correction from nyanjit: Go 1.27.4's `asyncPreempt` saves the full vector registers (128 bits on arm64, X0-X15 on amd64), and nyanjit emits only 128-bit vectors, so vectors are no obstacle. The nyanjit user dropped the back-edge poll design and started a design round for real asynchronous preemption of `ContextGoManaged` frames (no `FuncFlagAsm`, precise unsafe-point tables). Nothing has landed.
- Consequence for decision 7: the poll in phase 1 is a temporary workaround, kept behind one switch so it can be deleted when nyanjit's async preemption lands; nyanjit will tell us.

### 8.1 Async-safe scopes landed (nyanjit bfad8b7 / 140139a, 2026-12-09)

Replaces the poll workaround. A go_abi function opens the loop's scope with `b.Enter(builder.AsyncSafe)` (raw IR: `ir.ScopeExit.AsyncSafe = true`, bracketed by `OpScopeEnter`/`OpScopeLeave`). Inside it the Go runtime may preempt asynchronously; the `while(!*flag) x++` reproducer returns 21-58 ms after the flag is set, and `runtime.GC()` completes, on all six targets. Limits: Go 1.27 only; ignored outside `ContextGoManaged` and by the SSA pipeline (TierOptimized fallback, e.g. vector programs and Min/Max ops: those loops still do not yield until nyanjit stage 2); ppc64le functions with vectors or CTR loops get no safe ranges; marked arm64/loong64 functions lose X27/R30 for allocation (+3.9% on one kernel under heavy register pressure). Decision 7 therefore becomes: wrap call-free loops (and, simplest, whole go_abi bodies' loop scopes) in an AsyncSafe scope in the lowering; no poll call-out. Verify with a nyancc-side test on arm64 and amd64 before phase 1 relies on it.

### 8.2 Async-safe scopes stage 2 (nyanjit af60bb9 / 1eb4ddb, 2026-12-09)

The SSA pipeline now honours `Enter(builder.AsyncSafe)` too: marked loops in TierOptimized programs (vectors, Min/Max, engine refusals, frame-fit fallbacks) are preempted as well (reproducer through SSA: 22-60 ms, six targets). The only remaining limits: Go 1.27, `ContextGoManaged` only, and on ppc64le functions with vector operations (scalar Min/Max included) or CTR loops get no safe ranges at either tier. The tier caveat of 8.1 is gone.

## 9. Phase 1 status (2026-12-09)

Built: `<nyancc/go.h>` (`headers/nyancc/go.h`), the Go runtime (`go_runtime.go`: handle table, channels with 1/2/4/8-byte fast paths and reflect for other sizes, `GO` spawn through a name registry, quit channel), automatic registration of the call-outs and of the program identity object in `CompileProgramWithSymbols`, `Program.Close` shutdown, async-safe loop scopes in go_abi bodies (`lower_loops.go`), the compile-time rules (go_abi only, with a diagnostic naming the operation; JIT only, in every other output), tests `go_runtime_linux_test.go` (arm64, amd64 on vienne, 386 under qemu-i386 and natively on vienne) and benchmarks `go_runtime_bench_linux_test.go`.

Decisions 1 to 5 and 8 to 10 as approved; 7 as 8.1/8.2 (async-safe scopes, no poll). Deviations from sections 3 to 5:

- `go_chan` is an `unsigned long`, not a struct (a call-out takes scalars); the type does not catch mixing with integers.
- The element pointer must point to C memory (static, malloc, `__nyancc_alloca`), not to an automatic object: the go_abi rule against passing frame addresses to Go applies to the runtime too (the stack moves while a call blocks). Not in the plan.
- `go_chan_try_recv` returns `int` (1, 0, -1), not `bool` with a `bool *ok`; blocking operations return `false` also when the program is closing (`go_shutdown()` tells why), `go_chan_send` has no `false` for a closed channel (fatal, as Go).
- `GO` passes the function's name as a string literal and up to four word arguments; no malloc block and no trampoline are needed. The name is checked at run time.
- The blocking call-outs wait with a `select` on the quit channel, which costs 40 to 90 ns on the unbuffered path against phase 0's direct call-outs (docs/GOROUTINES.md, "Cost").
- Loops with `return`, `goto`, labels or `switch` are not wrapped in async-safe scopes (the Builder cannot leave a scope by a jump or a return); they are preempted only if they call something.
- The driver's own run mode cannot use the header (its `main` is a C function).

## 10. Phase 2 status (2026-12-10)

Built: `go_select` with `go_case`, `GO_SEND_CASE` and `GO_RECV_CASE`; `go_sleep_ns`, `go_yield`, `go_now_ns`, `go_after`, `go_tick`, `go_timer_stop`; `go_wg_*`, `go_mutex_*`, `go_once_*`, all in the header `headers/nyancc/go.h`, with the runtime in `go_runtime_sync.go` and the shared handle table of `go_runtime.go` (the entry type is now `goObject` with a kind: channel, wait group, mutex, once; `goLookup` checks the kind, so a handle of the wrong kind is a fatal message). Tests `go_runtime_sync_linux_test.go` (arm64; amd64 on vienne; 386 under qemu-i386 and natively), benchmarks in `go_runtime_bench_linux_test.go`.

Decisions and deviations from section 3:

- `go_select(cases, n, has_default)` is a macro over `__nyancc_go_select(program, ...)` (the program's quit channel is the implicit extra case). A `go_case` is `{go_chan chan; void *elem; int kind; int ok;}`; the layout is the same C and Go struct (24 bytes on LP64, 16 on 386). Returns the index, -1 (`GO_SELECT_DEFAULT`) or -2 (`GO_SELECT_CLOSING`). It is `reflect.Select`, so the choice among ready cases is Go's (uniform), a zero handle is a nil channel (the case is ignored), and a send on a closed channel panics as in Go. The ok flag of each case is written by `go_select` (all zero except the chosen).
- The array of cases must be C memory, like element pointers (the address of an automatic array is refused by the go_abi rule); the macros are compound literals that are assigned into it.
- Timers: `go_after` and `go_tick` return ordinary 8-byte, capacity-1 channels (a `time.AfterFunc` timer sends `go_now_ns()` without blocking); `go_tick` re-arms at a fixed rate and drops a tick if the buffer is full; `go_chan_free` and `Program.Close` stop the timer; `go_timer_stop` stops it and keeps the channel. No goroutine waits for a timer (a goroutine exists only while the callback runs). Not built: `go_timer_reset` (not asked).
- (Replaced by atomics in section 12.) `go_wg` is a mutex-protected counter with a lazily made "reached zero" channel (not `sync.WaitGroup`, whose `Wait` cannot watch the quit channel). `go_mutex` is a token in a channel of capacity 1 (not `sync.Mutex`, whose `Lock` cannot watch the quit channel); an uncontended lock is one non-blocking send. Rejected: an atomic word with a channel for waiters (faster uncontended, more states to get wrong; the numbers below do not call for it yet).
- `go_once` is the pair `go_once_begin`/`go_once_end`, not `go_once_do(o, name, ...)` with a callback: a callback would be a nested `Program.Call` from a goroutine that holds the program's read lock, which deadlocks `Close` (it waits for the write lock while the nested call waits for the read lock); the pair also runs the initializer in the caller's own function. `begin` returns int (1 run it, 0 done, -1 closing) rather than bool to keep "closing" distinguishable.
- `go_wg_add` takes a `long` (the call-out binding checks width and signedness: the Go side is `int`). `go_now_ns`, `go_sleep_ns`, `go_after` and `go_tick` take and return `long long` (`int64`), which works on 386 too (two words).
- Blocking when the program is closing: `go_wg_wait`, `go_mutex_lock`, `go_once_begin`, `go_sleep_ns` and `go_select` return `false`, `false`, -1, `false`, -2 (a mutex that is free is still taken, a counter at zero still returns true).
- All new operations are `extern "Go"` call-outs added to `NativeSymbols.GoFunctions` (reserved names); `GoRuntimeName` (`internal/frontend/go_abi_check.go`) knows the new prefixes, so a plain C function that calls one is refused with the operation named. The other output modes refuse the header as before.
- Preemption (item 4): the limitation for loops with a `switch` is lifted. The case labels of a switch were reserved at the start of the function, outside any scope; they are now made when the switch is lowered (`lower_switch.go`), so a switch inside an async-safe loop belongs to the loop's scope; a loop that holds a case label of a switch outside it (Duff's device with the loop inside the switch) is still not wrapped. Object output of everything else is byte-identical (`scripts/object-identity.sh`, 596 outputs, the one difference is the map-ordered error text of `testdata/i386/context.c` in Go assembly). `return`, `goto`, labels, `defer` and clean-ups in a loop still keep the plain lowering (TODO.md).

## 11. Phase 3 status (2026-12-10)

Built (`go_host.go`; tests `go_host_unit_test.go` without generated code, `go_host_linux_test.go` against C, examples `go_host_example_linux_test.go`, benchmark `go_host_bench_test.go`): the host exchange API of docs/GOROUTINES.md, "Host API". Exported names: `ErrInvalidHandle`, `ErrChanClosed`, `Program.NewChan`, `MakeChan`, `RegisterChan`, `ChanOf`, `Chan[T]` (`Handle`, `Chan`, `Len`, `Cap`, `Send`, `TrySend`, `Recv`, `TryRecv`, `Close`, `Free`), `Program.Closing`, `WaitGroup` and `Mutex` with `Program.NewWaitGroup`, `Program.WaitGroup`, `Program.NewMutex`, `Program.Mutex`.

Decisions and deviations from section 5 ("Host exchange"):

- Handles are plain `uintptr` (what `Program.Call` takes and C holds), not a named type. `Program.Chan(handle)` of the sketch cannot be a method (Go methods have no type parameters): it is the function `ChanOf[T](p, handle)`; `NewChan(elemSize, capacity)` returns the raw handle as in the sketch.
- The typed channel and the table's channel are the same runtime channel viewed as two Go types (pointer-free `T` only), not an adapter: see "One channel, two views" in the guide. `Chan()` exists for every `T`, not only for integer sizes.
- A program that includes the header always has a runtime now (it was made when the program's identity object was referenced, which a C function that only sends on a handle never does): `program.go` makes it when a unit declares one of the header's operations.
- Host operations are errors, not panics: the runtime's fatal messages (`goFatal`, string panics with the header's prefix) are recovered at the host boundary into errors; handle lookup uses `goLookupAny` and the object's kind and program (a `Program` accepts only its own objects).
- `Chan.Send`, `Recv`, `WaitGroup.Wait` and `Mutex.Lock` also watch the quit channel and return at once on `Program.Close`; `Program.Closing()` is the one added accessor beyond the sketch (for a host `select` over `Chan()`).
- Not exposed: once and timers (a host has `sync.Once` and `time`), a goroutine-starting helper (`Program.Call` from a goroutine does it; the sketch said only on request).

## 12. Runtime tuning (2026-12-10)

Goal: profile and speed up the runtime (go_runtime.go, go_runtime_sync.go). Method: benchmarks in go_runtime_bench_linux_test.go (each with a pure-Go twin, `-benchmem`), `-cpuprofile` with `pprof -top/-list`, core 5 (idle apart from background noise), `-test.cpu=1` and `4`, alternating base and new binaries 5 to 7 times, medians. The numbers are in docs/GOROUTINES.md, "Cost".

Where the nanoseconds went (arm64, `-cpu 1`):

- **Unbuffered per element, 247 against 184 ns.** The quit `select` is 60 to 95 ns of it (a Go twin with the same two-case select: 240 to 265 against 156 to 180 for a plain channel; the call-out and the lookup are 3 to 8 ns). Refuted: the handle table (a lookup is 2 to 3 ns, `go_chan_len` is 3.5 ns in all), `reflect` for 1, 2, 4 and 8 bytes (not used there). Confirmed for sizes without a typed channel: reflect was 425 ns unbuffered, 103 buffered, 97 for a try pair, with 2 to 3 allocations per operation.
- **`go_select`, 226 ns.** `reflect.Select` (`reflect.select0` is 170 of 230 ms in the profile; 3 allocations, 56 B) plus the case conversion.
- **Mutex 42 ns, wait group 32, once 14.** Two channel operations (`runtime.lock2/unlock2` is the whole profile), two mutex round trips, one mutex round trip.
- **`GO` round trip, 1,240 ns against 390.** Three string-keyed map lookups in `Program.Call` (exports, captures, codes) plus 24 percent in `runtime.newstack/copystack`: a fresh goroutine grows its stack through the generated frames, which makes the copy expensive (`getStackMap`, `pcvalue`), then the map-guarded entry cache, the closure and `go`. (The profile attributes the first growth to `mapaccess2_faststr`, which is only where the stack ran out.)
- **make/free, 288 ns against 61.** A 190-byte object (two `reflect.Value`s, a `reflect.Type`, five channel fields), two mutexes and a map insert and delete per object.

Done: poll-then-block `go_select` (the poll uses `trySend` and `tryRecv` of the typed channels; a select that must wait still goes to `reflect.Select`); typed channels for 16, 24 and 32 bytes; `goObject` holds `ch any` (the typed channel, asserted per operation) and the reflect state only for odd sizes (112 bytes); the handle table links each object into its program's list under its own lock (no per-program map or mutex); `go_shutdown`, `go_sleep_ns` and the `GO` closing check read an atomic flag; atomic mutex (word plus a queue of waiters, a woken waiter competes again, no hand-off; a quit while queued passes the wake on), wait group (atomic counter, a mutex only for waiters; the check of a negative counter is a CAS loop so that a refused `Done` leaves the counter alone) and once; `GO` caches the `*execution.Code` of the entry (copy-on-write map read without a lock; a captured entry keeps `Program.Call`), runs on pooled goroutines (at most 64 idle per program, released by `shutdown`, waited for by `release`), and a new worker calls a 1 KiB frame first so that its stack grows at a shallow depth (tried 1, 2, 4, 6 and 8 KiB: 1 and 2 KiB best; 8 KiB cost 20 percent more on a fan-out of fresh goroutines because the array is zeroed and a 16 KiB stack allocated).

Rejected, with numbers:

- **Closing every channel at shutdown instead of the quit `select`** (plain blocking operations, senders recover the panic). Would take the unbuffered path to about 180 ns (-25 percent) and remove the contention on the quit channel's lock, but `Program.Close` could then no longer let non-blocking operations "keep working during the shutdown" (a send with room would fail, `try_recv` on an empty channel would report closed), an observable change, and `go_select` would see ready closed channels instead of -2. Left as a decision for the user.
- **A pump that receives or sends zero values to release blocked operations**: corrupts buffered data.
- **`chan []byte` from a buffer pool for the odd sizes** (the parent's idea): a Go twin takes 85 ns buffered against 44 for a typed channel (a pool get and put per element), roughly the 103 ns of the reflect path, and `go_host.go` (phase 3) views the very same runtime channel as `chan T` for the host's `T`, which needs the element to be an array of the size; so the odd sizes stay `chan [size]byte` through reflect, and the typed set grew to 16, 24 and 32 instead.
- **Static `select` statements for 2 to 8 cases instead of `reflect.Select`**: Go cannot select over cases of different element types without one type, so every channel would become `chan item{small uint64; big []byte}` (32 bytes): +2.1 ns (5 percent) on a buffered operation in a Go twin, 8 times the buffer memory for byte channels, and the host's `Chan[T]` view of the same channel is lost. The poll path already serves a select that finds a ready case without reflection (62 ns, as Go's own 72); only a select that has to park (375 against 242 ns, one allocation) would gain, an estimated 100 ns. Not done; reflect remains in the parking path only.
- **Class byte for the dispatch switch (jump table)**: no measurable change over `switch size`.
- **Waking with a hand-off in the mutex**: more complex, and the lost-wakeup argument is simpler without it.

Remaining `reflect` in the runtime: `go_select` that parks (reflect.Select, go_runtime_sync.go `goSelectBlock`, plus `reflect.NewAt` for the element); channels of sizes other than 0, 1, 2, 4, 8, 16, 24 and 32 (`goSlowChan` in go_runtime.go: `reflect.ArrayOf`, `MakeChan`, `TrySend`, `TryRecv`, `Select` for a blocking send or receive, `NewAt`/`Set` for the element); `reflect.ValueOf` of the quit channel and of a typed channel, made at the use (`goObject.value`) for the blocking select; `reflect.TypeOf(c.ch).Elem()` in the same path.

Internal API for phase 3 (go_host.go): `goObject` now has `ch any` (the typed channel, one of `chan struct{}`, `chan uint8` ... `chan [32]byte`) and `slow *goSlowChan` for other sizes (`vt`, `cv` as before); the fields `c0..c8`, `rv`, `vt`, `cv`, `wg`, `mx`, `once` are gone (`data any` holds the `*goWaitGroup`, `*goMutex` or `*goOnce`); `goTableAdd(c)` needs `c.rt` set and links the object into the program's list (`rt.chans` and `rt.mu` are gone); `goTableRemove` takes the `*goObject`, not the handle; `goRegister` is gone (use `goTableAdd`); `goLookup`, `goLookupAny`, `goLookupKind`, `goProgramOf` and `goRTChanMake` are unchanged. `(*goObject).trySend(p)` and `tryRecv(p)` perform the non-blocking operations on a handle's object.

Found on the way: `TestGoChannelTryWithGoroutines` hangs for ever with `-test.cpu=1` (GOMAXPROCS 1) on the tree before this change too: the feeder and the drain loop spin on `try_send` and `try_recv` and the preemption of the spinning go_abi loop does not hand the processor over. Not caused by the tuning; in TODO.md.
