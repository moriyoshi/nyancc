# Study: `[[nyancc::go_abi]]` (Go-ABI function bodies) and what it needs

Status: read-only study, 2026-12-06. No source, test, TODO.md, JOURNAL.md or nyanjit file was changed. Experiments ran in a private copy of the tree under the session scratchpad (a debug print in `compileGoIntTemplate`, plus scratch tests); nothing from it is in the tree.

Tags: **[read]** read in the source or docs; **[run]** verified by running (arm64 native, go 1.27.4; amd64 via qemu-x86_64 with the existing sysroot where stated); **[infer]** reasoned from code, not run.
Paths are relative to `/home/moriyoshi/src/nyancc` unless they start with `nyanjit:` (= `/home/moriyoshi/src/nyanjit`).

## 0. Summary

1. **There is no per-function ABI today.** Every function body is lowered once, as a C-ABI `ContextForeign` template (`program.go:220`). `-abi go` and `extern "Go"` only decide which *exports* also get a Go entry symbol `go:<sym>` (`program.go:264`). That Go entry is either the same IR recompiled as a managed Go-ABI function (the "direct" form) or a one-call gateway into the C body. [read, run]
2. **The direct form already is a Go-ABI body that calls C.** `compileGoIntTemplate` (`program.go:448`) compiles the C lowering with `managedGoConfig()` (ABI Go, `ContextGoManaged`, 640-byte stack). In it every `CallC` goes through nyanjit's managed bridge (Go helper, then PureGo `SyscallN`, then the runtime's cgocall onto the system stack). So "call an ordinary C declaration from a Go-ABI function" works **today** for an exported function, in the JIT, when the body fits nyanjit's rules; a callback into Go that grows the stack, and a GC at every level, were run on arm64 and amd64/QEMU. [run] `[[nyancc::go_abi]]` therefore needs very little *lowering* for step one; what it adds is a strict contract (an error instead of a silent fallback to the gateway) and the diagnostics.
3. **`[[nyancc::go_abi]]` is silently ignored right now** (unknown `nyancc::` attributes are dropped, `__has_c_attribute(nyancc::go_abi)` is 0). [run] That breaks the fail-stop rule as soon as someone writes it, so recognising it is step 1.
4. **nyanjit's managed-frame rules, not nyancc, set the limits of "almost free".** [read, with [run] confirmation of each]:
   - A `ContextGoManaged` function with **stack areas and calls is `ErrUnsupported`**. In nyancc every array, record, atomic, volatile, address-taken local and VLA slot is a stack area, so a Go-ABI body with calls may have *scalar register locals only*.
   - **A generated function cannot be a `CallGo` target** (also not a registered one). A Go-ABI nyancc function cannot call another Go-ABI nyancc function directly. `CallGo` reaches only fixed ordinary Go functions.
   - Managed frames are NOSPLIT-like: **no stack-growth check, at most 640 bytes, all pointer maps zero**. Deep recursion has to go through Go frames (a Go callback), never through generated frames.
   - A call returns **one scalar register**, so a `(value, status)` result pair does not exist for Go-ABI calls.
5. A cross-call costs about **160 ns** (arm64, `abs`), against about 2 ns when the same loop runs inside one C body behind a gateway. [run]
6. Recommended order is in section 7: attribute and strict contract, then the C-decl experiment, then thread pinning (`errno`), then Go call-outs, with the nyanjit requests of section 2.8 started in parallel. `try`/`raise` status lowering comes last, because it depends on both nyanjit work and the unwind chain.

## 1. Today's ABI selection

### 1.1 Program-wide switch and per-export Go entries

- `CompileProgramWithSymbols(sources, spec, convention, symbols)` takes one `convention` (`program.go:84` region). It never changes how a body is lowered. Every function gets `config := compile.Func{ABI: abi.C, Context: compile.ContextForeign, Stack: {StackPlatform, 4096}}` (`program.go:220-224`). [read]
- A function is a Go entry if `convention == abi.Go || linked.goExports[name]` (`program.go:264`). `goExports` is set from `extern "Go"` on any declaration of the symbol (`unit_symbols.go:141, 256-260`; parse at `unit_parser.go:188, 354`, `declaration_specifiers.go:175`). [read]
- For a Go entry: if the C entry needs a capture trampoline (variadic, record signature, more integer parameters than registers: `program.go:208-209`) the Go entry is `lowerGoGateway(signature, bodySymbol)` over a packed-argument pointer (`program.go:271-286`). Otherwise `compileGoIntTemplate` (`program.go:294-301`). [read]
- `compileGoIntTemplate` (`program.go:448-474`):
  1. no calls: compile the same `lowered` IR as `compile.Func{ABI: abi.Go}` (default context `ContextNative`, workspace supplied by `Code.Call`), a leaf;
  2. calls: try **direct** with `managedGoConfig()` (`program.go:441-446`: `abi.Go`, `ContextGoManaged`, `AssumePointerFree`, `StackPlatform` with 640 bytes) only if `!lowered.stackAreas && !lowered.jumps && !threadBound`, and fall back on `ErrBackendLimit` or `ErrStackRequired`;
  3. otherwise a **gateway**: `lowerGoGateway(fn.definition, fn.symbol)` = a Go-ABI function whose only action is one `CallC` to the C body `fn.symbol` (`lowering.go:1111-1129`). The C body then runs on the system stack for the whole call.
- `threadBound` (`program.go:163-164`) is true if the program uses the threads library, any hosted libc (`hosted.lookup != nil`), the math library, TLS objects or external thread locals. It forces **every** Go entry of the program to the gateway, because C TLS and `errno` follow the OS thread and a goroutine may migrate between two direct cross-calls. [read; run: a hosted program calling `puts` and `strlen` gave `threadBound true, direct skipped (gateway)`; a program with only `NativeSymbols` calls was direct]
- `extern "Go"` is only an entry-point marker: it never reaches `lowering.go`; there is no call-out (Go function called from nyancc) anywhere. `goEntry` on an *undefined* declaration is only used to refuse it in `-go-system-stack` objects (`object_go_system_stack.go:38-42`) and to skip libc imports in Go assembly (`go_assembly_imports.go:98`). [read; grep for `CallGo` in nyancc finds nothing]

### 1.2 Entry / emission targets

| Mode | Where the ABI is chosen | What a Go-ABI non-leaf does today |
|---|---|---|
| JIT `CompileProgram` | `program.go` as above | direct managed body, or gateway |
| `-emit-object -abi go` | `compileObjectFunctions(linked, target, convention)` (`object.go:293-`), whole object one ABI; callees inlined (`object.go:304-310`, `lower_inline.go`) | **error** "Go object entries require leaf functions" (`object.go:352`), "setjmp, longjmp and system calls are unavailable" (`object.go:345`), "require scalar, nonvariadic signatures" (`object.go:320`), "no stack frame, workspace, or calls" (`object.go:359`). [run: `nyancc -emit-object -abi go t3.c` with an `abs` call prints the leaf error] |
| `-emit-object -abi go -go-system-stack` | `emitGoSystemStackObject` (`object_go_system_stack.go:14`) compiles **every body as `abi.C`** and adds assembly gateways (`object_go_gateway_*.go`) that move Go registers to C registers; callers must already be on the system stack | no Go-ABI body at all |
| `-emit-go-asm` / `-emit-go-decl` | `EmitGoAssembly` (`go_assembly.go:163`): `emitDirectGoAssembly` for all entries, else the whole package falls back to `emitForeignGoAssembly` (`go_assembly.go:167`) | direct form: "Go assembly requires a leaf function" (`go_assembly.go:200, 202`), "leaf machine code with a fixed stack pointer" (`go_assembly.go:210`). Foreign form: C body in a NOSPLIT\|NOFRAME TEXT symbol, entered through PureGo from generated Go. [run: output shows `TEXT nyancc_native_0<>(SB), NOSPLIT\|NOFRAME`] |
| `-emit-syso`, `-o` | always a C-ABI object (`syso.go`, `object.go`); `-abi go` diagnosed for syso | n/a |
| hosted `main` | `hostedMainTemplates(..., convention)` (`program_main.go:169-187`) makes a C startup plus a `go:` gateway with `managedGoConfig()` | gateway only |

### 1.3 What `[[nyancc::go_abi]]` has to lift, exactly

Per function, in the JIT: nothing new in nyanjit is needed to start. The direct form already exists. To lift:

- `compileGoIntTemplate` is entered only for exports; make it run for any function marked `go_abi`, be **strict** (no gateway fallback: report the nyanjit reason as a diagnostic naming the function), and ignore `threadBound` for that function (the user chose it; section 3.4 gives the pinning rule).
- A `go_abi` function that is not exported still needs a symbol that nyancc C-ABI callers can use. Decision for v1 (needs the user): keep **two bodies of the same source**: the C twin under `fn.symbol` (unchanged, used by C-ABI nyancc callers, address-taken uses and C callbacks) and the Go body under `go:<sym>` (used by Go callers). That is exactly what an `extern "Go"` function is today.
- The restrictions of section 5 move from nyanjit `ErrUnsupported` to nyancc diagnostics.

Not liftable by nyancc alone: `-emit-object` (ELF objects carry no Go runtime frame metadata, `object.go` Go convention requires no frame), `-emit-syso` and `-o`. `go_abi` must be an error in those modes. `-emit-go-asm` could carry real Go-ABI bodies only with nyanjit work (request R5).

### 1.4 What assumes one ABI per program

- `program.go:84-440`: one `convention`; `goSignatures` allocated by `convention == abi.Go || len(goExports) != 0` (`program.go:182`); `exports` map one symbol per name (`program.go:267, 298`).
- `lowering.go:178, 182`: `lowerIntFunctionBody(..., capture, threadOffsets, programRuntime, frame, inline)`. `programRuntime` (large-frame native storage, `lower_frame_storage.go:19-`) and `capture` (packed C argument capture) are C-ABI notions; a Go body must be lowered with both off. `inline *inlineAssembly` is the Go object/asm leaf mode (`object.go:324`).
- `object.go:293`: `compileObjectFunctions(linked, target, convention)`; `go_assembly.go:163-170`: direct-or-foreign is wholesale for the package.
- `unit_symbols.go:439`: `boundary` records are decided per symbol by address-taken or `goEntry` (a natural place to also read `goABI`).
- `lowerGoGateway` is used by three sites (`program.go:277, 466`, `program_main.go:178`).
- `ContextGoManaged` appears only in `managedGoConfig` (`program.go:441`); `ContextExternal`/`ContextForeign` everywhere else (grep, section 1.2).

## 2. What nyanjit supports for a Go-ABI function that makes calls

### 2.1 Calls to Go functions [read; [run] for the supported case]

- `OpCallGo` in `ContextGoManaged`: scalar arguments, one scalar result, target must be a *fixed* ordinary Go function (constant or symbol, through casts, `Select` and Vars whose every assignment is fixed), validated at `Bind` (`nyanjit:docs/ir.md:272`, `nyanjit:README.md:630`, `nyanjit:backend/execution/go_target.go:23-35`).
- **Generated entries are rejected as targets**, including registered ones: `validateGoCallTarget` rejects `goregister.IsRegisteredPC`; tests `nyanjit:compile/generated_calls_linux_test.go:19` (`TestGeneratedGoCallNestingRejected`: leaf, registered, foreign) and `:86` (recursion). This is why a Go-ABI nyancc function cannot call another Go-ABI nyancc function.
- [run] A managed function calling `runtime.LockOSThread`, a user Go helper and a C function `gettid` in one body compiled, bound and ran (scratch test, `ContextGoManaged`, 640 bytes).
- nyancc emits no `CallGo` today (grep).

### 2.2 Calls to C functions [read; [run]]

- `OpCallC` in `ContextGoManaged` is rewritten by `bridgeManagedCCalls` (`nyanjit:compile/call_bridge.go:13-`): the original target and arguments become arguments of a Go helper `cCallBridgeN` (`nyanjit:compile/c_call_bridge_linux.go:13-41`, arities 0-8), which calls `execution.CallForeign` (`nyanjit:backend/execution/execution.go:124`) and then `purego.SyscallN` (`nyanjit:backend/execution/foreign_words_linux.go:7-13`, or the aligned entry in `foreign_aligned_linux.go:27`). That is the runtime's cgocall: the call runs on the system stack (g0), the goroutine is in a syscall state, no Go code of this goroutine runs until the call returns or calls back. So the "op" is `OpCallC`; the "gateway" is a Go function; the "policy" is `StackPlatform` with a 640-byte frame. [read]
- A call with float passing goes through a generated adapter and takes one argument fewer (`nyanjit:docs/ir.md:274-290`, `call_bridge.go` float adapter). [read] [run] `double pow(double,double)` and `float fmaf(float,float,float)` through the direct form returned 8 and 10.
- Limits found in nyancc [run, `SCRATCH_FORCE` scratch]:

| Function shape (all `extern "Go"`) | Result |
|---|---|
| `write(1,"hi\n",3)`, 8 integer args, 7 double args, indirect call through a function pointer object | direct |
| address-taken local passed to a call (`int *p=&a; write(...)`) | `Go-managed function with stack areas calls at value N: ... unsupported` |
| `char buf[700]` plus a call | same error |
| VLA `int v[n]` plus any call | same error (the VLA slot is a stack area, `lowering.go:411-415`; storage is `posix_memalign`, `lower_vla.go:78-90`) |
| 9 integer arguments, struct by value argument or result | stack area for the outbound block, so same error (gateway used today) |
| 120 values live across calls (frame over 640) | `allocate arm64 registers: ... this call lowering requires a stack frame`, nyancc falls back to the gateway (runs, correct) |
| a program using hosted libc anywhere | gateway for every export (`threadBound`) |

### 2.3 Stack growth, frames, maps [read]

- Managed frames have **no stack-split prologue**. They are registered with the runtime as assembly-flagged functions (`FuncFlagAsm`, no async preemption) with one pointer-free argument map and one pointer-free locals map (`nyanjit:backend/goregister/register_linux_abi64.go:313-326`). The 640-byte maximum leaves 160 bytes of Go's 800-byte nosplit reserve for gateways (`register_linux_abi64.go:255-262`; `nyanjit:README.md:353, 626`). `ErrBackendLimit` at `Bind` for larger frames (`nyanjit:docs/ir.md:584`, `LimitFrameBytes`). nyancc passes `BytesAvailable: 640` so the limit shows up at `Lower` and nyancc can fall back.
- A frame that the runtime must copy (the goroutine stack grows in a callee or in a callback) is rebased by the runtime with the registered pcsp table; pointer-free frames survive. [run] a direct Go body called a purego callback that recursed 100,000 Go frames deep and ran `runtime.GC()`, then used its pre-call locals: correct on arm64 and amd64/QEMU, with `GOGC=1 GODEBUG=gccheckmark=1`.
- [run] Mutual recursion nyancc-direct to Go callback to `Program.Call` to nyancc-direct, 1,500 levels (arm64) and 300 levels (amd64/QEMU), `GOGC=1`, `runtime.GC()` at each level, `gccheckmark=1`: correct. Each level adds one registered frame of at most 640 bytes plus Go frames, so stack growth and shrink happen with generated frames in the middle.
- GC: values in generated frames are invisible (all-zero maps, `AssumePointerFree`). A Go heap pointer held only in a generated frame can be collected. Go pointers reach nyancc only as arguments pinned by `execution.Words` for the call, or as results of `CallGo` helpers; a `go_abi` rule must forbid Go-pointer results from call-outs.
- Spill rules: 4,096 spill words (`nyanjit:README.md:624`), 512 live values across calls and a 16,384-node budget (STUDY-unwind 2.4). Unchanged by the ABI.
- SSA fallback: an entry whose engine frame is over 640 and whose SSA unit fits is taken from the SSA pipeline (`nyanjit:README.md:481`). So a body that "fits in 640" depends on the tier; nyancc should treat `ErrBackendLimit`/`ErrStackRequired` as one diagnostic.

### 2.4 Pointers to locals [read; [run] for the rejection]

nyanjit rejects any managed function with stack areas that makes a call (`nyanjit:docs/ir.md:248`, `README.md:624`). The reason it gives is correct for its own bridge: the bridge is a splittable Go function, so the stack can move between the generated code taking the address and the C function using it. [infer] nyancc stores every array, record, atomic, volatile and address-taken object in a stack area (`lowering.go:353`, `lower_storage.go:26-76`), so these are all unavailable in a Go-ABI body that calls anything. Passing `&local` to C needs an object that does not live on the goroutine stack (section 5, rule R2).

### 2.5 `try`/checkpoint [read]

Checkpoints exist only in C-ABI `ContextForeign`/`ContextExternal` functions (`nyanjit:docs/ir.md:363`, DESIGN-unwind Addendum 3 item 3). Not available in a Go-ABI body; this is the premise of the status form.

### 2.6 Result registers [read]

A call and a function return **one scalar** (or a straight-line 128-bit `ResultParts`). There is no `(value, status)` pair for `OpCallGo` or a Go-ABI entry (`nyanjit:docs/ir.md:29, 404`).

### 2.7 Callbacks [read; [run]]

A C function called from a managed body can call a PureGo callback (`purego.NewCallback`); the callback runs as Go on the goroutine, may grow its stack, and may re-enter generated code through `Code.Call`. [run] Section 2.3. nyanjit's `foreign` package and `RegisterForeignCallback` (`nyanjit:backend/execution/execution.go:144-151`) are the supported way to give C a callable address that reaches Go. A C-ABI **nyancc** function calling a Go-ABI **nyancc** function therefore needs a generated callback thunk (callback into Go, then `Code.Call` into the Go body); nothing in nyancc builds that.

### 2.8 Requests to the nyanjit session

Each has a minimal reproducer. Priority order.

- **R1 (high): stack areas in `ContextGoManaged` functions that call.** Allow them when no value derived from `OpStackAddress` is live across a call or escapes (is passed to a call, stored, put in a Var/select/label parameter); require the address to be recomputed after each call (it is documented as pure). This gives local arrays, records, volatile/atomic locals, VLA slots and call arguments in one frame. Reproducer (nyancc): `extern "Go" int f(int x){ int a[4]={x}; write(1,"",0); return a[x&3]; }` fails today with "Go-managed function with stack areas calls". IR reproducer: `StackAddress(0)`, `Store`, `CallC`, `StackAddress(0)`, `Load`, return, with `Func{ABI: abi.Go, Context: ContextGoManaged, AssumePointerFree: true}`.
- **R2 (high): a way for generated Go-ABI code to call generated Go-ABI code**, with a real split prologue (`morestack`) in the callee, so frames can exceed the 800-byte nosplit budget and recurse. Reproducer: the two cases in `nyanjit:compile/generated_calls_linux_test.go` (nested registered target, recursion), which are rejected by design today. Without it a `go_abi` function cannot call another `go_abi` function except through a C twin plus a callback.
- **R3 (medium): two results from a Go-ABI call and from a Go-ABI entry** (`value, status`, as Go's ABIInternal returns multiple registers), e.g. `OpCallGoPair` / `ResultParts` for Go ABI with a second result `Value`. Needed for the status form (section 4). Interim without it: status in a memory cell (4.1).
- **R4 (medium): a `ContextExternal` Go-ABI mode with calls in a frame provided by the Go assembler** (workspace `StackNoUse` plus calls allowed; the Go assembler inserts the split check and pcsp for `TEXT ·f(SB), $N-M`). This would let `-emit-go-asm` carry non-leaf `go_abi` bodies. Reproducer: `nyancc -emit-go-asm pkg t3.c` for `extern "Go" int F(int x){ return abs(x)+1; }` gives the PureGo foreign form today.
- **R5 (low): `Func.AssumePointerFree` plus a flag naming "may hold Go heap pointers"** is not requested; document the rule instead.
- **Not requested:** a thread pin for cross-calls (nyancc can call `runtime.LockOSThread` as a fixed `CallGo` target, section 3.4), or pointer-to-local support (section 5 uses a non-moving box instead).

## 3. Cross-calls

How a `go_abi` body calls "an ordinary C declaration" [read; [run]]:

- Lowering is unchanged: `callExpression` (`lowering.go:1021-1100`) loads the callee address (`functionAddress`, `lowering.go:1013`) and emits `Builder.Call(abi.C, ...)` with a per-call `abi.Signature` (`callRoundedC`). Callee kinds: a native symbol from `NativeSymbols.Functions` or a hosted library, a nyancc C function in the same program (`fn.symbol`, the C-ABI body), or a function pointer value. [run: `h(x-1)` inside a direct Go entry calls the C body of `h`; `cb` as a native callback]
- Arguments and results: integer/pointer/bool/enum as native words; `cCallArgument` widens narrow signed arguments (`lowering.go:1102`); floats by `WordFloat` words in the call `abi.Signature` (so up to 7 float/mixed arguments through the adapter). **By-value records, `long double`, complex, more than 8 integer arguments (or more than the register count) use the outbound block** (`callWithOutboundArea`, `lower_outbound.go`): an `abi.C` adapter template (`outboundCallTemplates`, `ContextForeign`) and a stack area, which a Go-ABI body cannot hold with calls (R1). [run: struct by value and 9 integer arguments are rejected in the direct form]
- Variadic callees: `AL`/float marks as in C; same limits.
- `errno`: not saved by the bridge (`purego.SyscallN` result 3 is discarded in `foreign_words_linux.go:11`). nyancc reads it with a later `__errno_location()` call, which is a *second* cross-call that may run on another OS thread after the goroutine migrated. [infer] This is the reason for `threadBound`.
- Signal masks: cgocall does not change the thread mask; C runs with the Go runtime's mask. Not verified; a `go_abi` function that calls `sigprocmask`/`pthread_sigmask` has the same thread-migration problem as `errno`.
- Callback case: C calls back into Go; the goroutine stack can grow or shrink inside the callback and the goroutine may resume on another thread. The Go frame of the caller (registered) is rebased. A pointer to the goroutine stack held by C across the callback is dangling. [run] for the registered frame; [infer] for the C-held pointer.
- Cost [run, arm64]: `for (i<2e6) s += abs(-i)` in a direct Go-ABI entry: **160 ns per call**; the same loop behind the gateway (C body, one cgocall): **2 ns per call**. A `go_abi` function that is a hot loop over cheap C calls should say so in the diagnostics of the experiment.

### 3.4 Thread pinning for `errno`, TLS, locale

- [run] A managed body that calls `runtime.LockOSThread`, a Go helper, two C calls and `runtime.UnlockOSThread` compiled and ran. [infer] LockOSThread/Unlock as fixed `CallGo` targets give a per-function pin without any nyanjit change. Rule proposal: a `go_abi` function that references `errno`, a `_Thread_local` object or a hosted function that is thread-affine pins for its whole body (lock in the prologue, unlock on every exit including the status exits). The first experiment should not pin; it should state the hazard.

## 4. The hidden status result (section 2.5 of DESIGN-unwind)

Premises (everything below depends on them): v1 Go-ABI functions cannot call each other directly (R2), so status checks are needed after calls to **nyancc functions reached through cross-calls and callbacks**, and after Go call-outs that are themselves nyancc `go_abi` entries. Calls to native C and to ordinary Go functions cannot unwind and need no check.

### 4.1 Where the status lives

- Internal Go-ABI signature = visible signature plus a hidden parameter `ctx` (native word, appended after the declared parameters; it consumes one of the `abi.MaxArguments()` registers; `lowerIntFunctionBody` already appends symbolic parameters, `lowering.go:216-226`). The Go-visible entry (`go:<sym>`, `goSignatures`, bindings in `go_native_bindings.go`, `go_assembly.go` declarations, `Program.exports`) keeps the declared signature. Because generated entries cannot call generated entries (R2), the Go-visible entry **is** the body: it takes `ctx` from a per-entry allocation (a small C-heap block obtained by a cross-call at entry and freed at every exit), not from the caller.
- Status delivery without R3: `ctx->status` (and `ctx->payload` pointer, `ctx->handlers`) in C memory; after a call that may unwind: `Load64(ctx+off); Branch(!= 0, ladder_k)`. With R3: the status is the second result register and `ctx` shrinks to the handler counter. The memory cell version is [infer] and costs one load per checked call.
- Allocating `ctx` per entry costs two cross-calls (about 320 ns) and is only paid by `go_abi` functions that contain `try`, a cleanup or a call to a may-unwind callee (decided by the existing `analyzeUnwind`, `unwind_scope.go:36-`).

### 4.2 Emitting checks after calls

- Single funnel: `callExpression` (`lowering.go:1021`), `callWithOutboundArea` (called at `lowering.go:1066`), `callRoundedC`. After each `CallC` whose callee is a nyancc function that may unwind, or an indirect call (unknown), emit the check. `lower_unwind.go` shows the hook style (`unwindCall`, `l.calls = true`).
- A call inside an expression leaves temporaries live in nyanjit Values/Vars across the branch; that is fine for values (pointer-free) and bounded by the 512-live-values rule.

### 4.3 Clean-ups on the status edge: reuse of the scope plan

- `planVLACleanups` (`vla_scopes.go:38-149`) already gives, per statement, `before[stmt]` (what a jump leaves), `after[block]`, `atEnd`, and (new, from the unwind-chain work) `node`/`parent`/`ids` per action, a scope tree. `runScopeActions` (`lower_vla.go:74-86`) emits the actions inline at every exit edge.
- For the status form use an **exit ladder**, as STUDY-unwind 2.1 point 6 suggested: one landing label per scope node. `ladder[k]`: run action of node k, then `Jump(ladder[parent(k)])`; `ladder[root]`: exit with the status (return, after `ctx` release). A checked call at lexical scope node k does `Branch(status != 0, ladder[k])`. The current node at a call is static (declarations dominate later statements and jumping past a declaration is already a constraint violation, DESIGN-unwind 2.1): track `l.curNode` in `statement()` (`lowering.go:629`): set it in the `cleanup`/`defer`/VLA `decl` cases (where `declareAction` is called, `lowering.go:~716`) and restore it on `block` exit. The chain pad (`emitUnwindPad`, `lower_unwind.go:~108`) keeps a *runtime* state variable in memory because a resume has no static position; the status form does not need one.
- Problems found:
  1. `cleanup` calls take `&object` (`cleanup.go: cleanupCall`), so the object is an address-taken stack area, and a cleanup call in a Go-ABI body is exactly "stack area + call". Needs R1 or R2-style boxing. With the box rule (5.R2) the object lives in the heap box and the cleanup receives that address.
  2. Scope actions on the status edge run **with a status in flight**: a cleanup that calls a may-unwind function must not overwrite `ctx->status` (save and restore around the action, or forbid raising inside clean-ups on the status edge, as the design does for the chain: "a raise inside the action unwinds only what is left").
  3. `defer` bodies are inlined statements (`runAction`, `lower_vla.go:96-106`), so they work the same in the ladder, but each ladder node is emitted once (not per edge), which also removes the "emitted per edge" growth problem for the Go form.
  4. VLA release is `CallC(free, address)` on the slot (`lower_vla.go:108-118`): works unchanged on the ladder, but the slot is a stack area (R1).

### 4.4 `try` in a Go-ABI function

`<stdunwind.h>` must expand to a compiler primitive with two lowerings (DESIGN-unwind 2.5). Status form: the `try` frame gives a handler label; a checked call inside the body at scope node k does `Branch(status != 0, ladder[k])`; the ladder runs actions down to the `try` node, then the `try` node's landing tests `ctx->status` against the handlers' tags in order (tag identity is an address in the payload header), runs the matching handler body (payload copied from `ctx->payload`), or continues up the ladder if none matches. `reraise` jumps up with the status kept. This is a branch-only lowering, no checkpoint, so no `jumps` flag and no `Resume`. [infer]

`raise` in a Go-ABI body: allocate the payload (cross-call to a runtime function), store tag and payload pointer in `ctx`, `status = 1`, jump to the ladder node of the call site. A `raise` is lowered like a "call that always fails".

### 4.5 Two-phase search and the handler counter

A Go frame cannot be walked by nyancc. Phase 1 therefore needs state kept by `try`: `ctx->handlers` incremented when a `try` body is entered and decremented on every exit of the body (through the ladder, so it is balanced on status exits too). `raise` with `handlers == 0` and no enclosing chain handler terminates at the raise site (message, abort) with all frames intact. With `handlers > 0` it unwinds by status; an unmatched tag is only discovered when the status reaches the entry (late termination, frames already cleaned). A **handler stack of tag sets** in `ctx` instead of a counter restores exact phase 1 for the Go part of the stack; the doc's "per-goroutine count" corresponds to this `ctx`, since a goroutine has no other stable per-goroutine storage reachable from generated code (no `g`). Across the boundary the chain's own handler search continues (below).

### 4.6 Gateways

- **Status arriving at a C-ABI frame becomes `raise`.** A C-ABI nyancc function (or a bundled C runtime helper) calls a `go_abi` function through a **callback thunk** (2.7): C ABI entry, callback into Go, `Code.Call` of the Go body with a fresh `ctx`; on return the thunk checks `ctx->status`; if set it calls the runtime `raise` with the stored tag/payload from the thunk's own C-ABI frame (a boundary record is pushed by the thunk, DESIGN-unwind 2.2 rule "entered from native pushes a boundary"). The Go side must not unwind through the C frames of the callback: the thunk is the only place where Go and chain meet. [infer]
- **A `raise` reaching a Go-ABI boundary becomes a status.** A Go-ABI body calls a C-ABI nyancc function through a **cross-call stub** (C ABI, bundled in `library/`), `__nyancc_xcall(fn, args, ctx)`: it registers a boundary record whose resume lands in the stub, calls `fn`, and if the unwinder resumes the stub it stores the in-flight tag/payload into `ctx` and returns a failure marker. Only calls to callees that may unwind (known through the same `analyzeUnwind` closure over the link, unknown through function pointers) go through the stub; ordinary libc calls do not. The stub is C-ABI so the checkpoint rule (C-ABI functions only) is met. [infer]
- A Go function that is not a nyancc `go_abi` function and calls a nyancc entry sees a wrapper that bails when `ctx->status` is set (DESIGN-unwind 2.5 fail-stop): the Go-visible entry's last step is "if `ctx->status`, abort with message" (or `panic(*Unwind)`), so a status can never be ignored.

## 5. Restrictions and their enforcement

Cheapest sound rules for v1, with the pass that implements each:

| # | Rule | Pass / hook | Cost |
|---|---|---|---|
| G1 | No `setjmp`, `longjmp`, `sigsetjmp`, `getcontext`/`makecontext`/`swapcontext`, `__nyancc_checkpoint` | `fn.hasSetjmp` (`unit_parser.go:445-453`), `lowered.jumps` (`lowering.go:~330`), the jump intrinsics `isJumpIntrinsic` | trivial; a diagnostic with the function and callee name |
| G2 | **No memory-resident object in a function that makes a call** (arrays, records, atomic, volatile, address-taken locals and parameters, compound literals, VLA slots, `alignas` objects). This is R0 below. | after `prepareFunctionObjects` (`lowering.go:350-420`): `lowerer.locals[i].memory`/`params[i].memory` plus `lowerer.calls`; or nyanjit's `ErrUnsupported` as the backstop | zero new analysis; exact because it reuses `markAddressable`/`markAddressableExpr` (`lower_storage.go:26-76`) |
| G3 | No VLA, no `alloca` | `local.typ.isVLA()` | trivial |
| G4 | Frame fits 640 bytes | `ErrBackendLimit`/`ErrStackRequired` from `compileIntTemplate`, mapped to a diagnostic; do not fall back | already detected (run: "this call lowering requires a stack frame") |
| G5 | No variadic definition, no record/complex/long double signature, at most 8 integer + float arguments | `fn.variadic`, `recordSignature` (`program.go:208`), parameter count | trivial |
| G6 | No `_Thread_local`/TLS object or `errno` unless the function pins (section 3.4) | the linked object table (`tls.offsets` use in `lowering.go:~890`), `errno` macro expands to `__errno_location` | small |
| G7 | No address of the function's own frame reaches a call, a store or a return | G2 makes it vacuous in a function with calls; with R1 (below) use R2 | see below |
| G8 | Result/arguments from Go call-outs are scalars and never Go heap pointers | call-out declaration check | small |
| G9 | `go_abi` only where a Go runtime exists: JIT `Program`; error in `-o`, `-emit-object`, `-emit-syso`, and (until R4) `-emit-go-asm` | `object.go`, `syso.go`, `go_assembly.go` entry validation | small |

**R0 (cheapest sound rule).** "In a `go_abi` function that makes a call, no automatic object has an address-taken, aggregate, atomic, volatile or VLA storage class", detected as `memory` after `prepareFunctionObjects`. It needs no new analysis and is exactly what nyanjit enforces, with a nyancc diagnostic naming the object. Functions without calls may use memory objects (they compile as leaves).

**R1 (after nyanjit R1).** Allow memory objects when the address is formed only as the immediate operand of `*`, `[]`, `.`, `->`, or `+/-` feeding one of those. A syntactic walk over `intExpression` (`op` values `addr`, `decay`, `member`, `index`, `compound_literal`; parents known from the recursion in `markAddressableExpr`) rejects every other use of a pointer to an automatic object: call arguments, assignments of the pointer, returns, casts to integers, comparisons, conditionals. That is the "no pointer to a local escapes a statement" rule, which is sound for stack moves because the address never survives into a Var or across a call.

**R2 (pointer to a local for C).** The goroutine stack can move in any callback, so `&local` passed to C cannot be a stack address. Sound v2 rule: address-taken objects of a `go_abi` function live in one **frame box** per invocation allocated in non-moving C memory at entry (`calloc` through a cross-call, aligned), released on every exit edge, including the status exits (they are scope actions of the function node; the plan machinery treats it like a VLA release). The box pointer is a Var, never a stack address. Cost: two cross-calls (about 320 ns) per invocation and a `longjmp`-style leak on a Go panic/Goexit through the frame (document; the registered frame has no cleanup hook). nyancc already did this once for large frames (JOURNAL 2026-12-04, stage 1 "heap-backed aligned storage"), so the code shape exists (`frameStorage`, `frameBaseSymbol`, `lowering.go:230-235`).

Large automatic objects: nothing like `largeFrameStorage` (page-probed native stack) exists on a goroutine stack; any object over what fits the 640-byte frame must be boxed (R2) or rejected.

Thread-local objects: rejected or pinned (G6).

## 6. Escape analysis in this compiler's passes

- Single place to do it: a new walk next to `markAddressable` (`lower_storage.go:26`) invoked from `lowerIntFunctionBody` only when `fn.goABI`. It already visits every expression/statement, bounds, array initializers, compound-literal initializers and parameter bounds; copy its traversal.
- The facts available: `intExpression.op` (`addr`, `decay`, `local`, `parameter`, `member`, `deref`/`*`, `call`), `intLocal.addressable` (set for compound literals and `register`), `locals[i].memory`, `fn.params[i].registerAddress`. `intFunction` has no per-object "escapes" bit, so the pass computes one: for each `addr`/`decay` node, the parent op decides (allowed parents listed under R1).
- Static-storage addresses are fine (globals, string literals, function addresses): the walk only treats `local`/`parameter` roots.
- Interprocedural facts are not needed for R0/R1 because they are syntactic and local. A callee that keeps a pointer is out of reach and is the documented user responsibility (section 2.5 of DESIGN-unwind).

## 7. Work breakdown (in order)

Effort: S small (hours), M medium (a day or two), L large.

| Step | What | Files | Effort |
|---|---|---|---|
| 1 | Recognise `[[nyancc::go_abi]]` (function declaration/definition context only; declaration and every later declaration must agree like `noreturn`), `__has_c_attribute`/`__has_attribute`, record `goABI` on `intFunctionDecl` and `intFunction`; refuse it on non-function sites and on `main`/variadics. Today `nyancc::` unknown names are dropped (`attributes.go:~286` `case prefix == "nyancc": return nil`; `knownImplementationAttribute` at `attributes.go:93`). | `attributes.go`, `unit_parser.go` (`:304-353`, `:453`), `parser.go:31`, tests `attributes_test.go`, `program_attributes_test.go` | S |
| 2 | Strict Go body in the JIT: for `goABI` functions build the Go template with `managedGoConfig()`; map `ErrUnsupported`/`ErrBackendLimit`/`ErrStackRequired` to diagnostics; no gateway fallback; ignore `threadBound` for them; lower with `capture=false`, `programRuntime=false`; keep the C twin under `fn.symbol`; mark as an entry (`goEntry`) so `Program.Call` works. Reject in `-o`, `-emit-object`, `-emit-syso`, `-emit-go-asm`. | `program.go` (`:264-301`, `:448`), `object.go` (`:304`, error text), `go_assembly.go`, `syso.go`, `lowering.go:178-185` | M |
| 3 | **First experiment** (section 8). | scratch only, then `program_go_abi_linux_test.go` | S |
| 4 | Restriction pass G1-G9 (R0), with positions in the messages. | new `go_abi.go`; hooks in `lowering.go` after `prepareFunctionObjects` | M |
| 5 | Thread pinning: a nyancc-side Go helper set (`LockOSThread`/`Unlock` addresses) bound as `CallGo` symbols; `errno`/TLS functions pin; unpin on all exits. | `lowering.go` (new `goCall`), `program.go` (bind symbols), `lower_vla.go` scope-action list | M |
| 6 | Go call-outs: an undefined `extern "Go"` prototype = a call to a Go function supplied in a new `NativeSymbols.GoFunctions`, emitted as `CallGo` with a symbol; scalar signature; check at `Bind`. Interacts with `go_assembly_imports.go:98` and `object_go_system_stack.go:38-42`. | `program.go`, `unit_symbols.go`, `lowering.go:1021` | M |
| 7 | nyanjit R1 (stack areas with calls) then box rule R1/R2 of section 5; VLAs and local arrays become legal. | nyanjit; nyancc `lower_storage.go`, `lower_frame_storage.go` | M (nyancc side) |
| 8 | Status form: `ctx` and entry/exit, exit ladder, `curNode` tracking, checks after may-unwind calls, handler counter, `try`/`raise` lowering, callback thunk and `__nyancc_xcall` stub in `library/`. Depends on the unwind chain landing and on nyanjit R3 (R2 for direct Go-to-Go). | `lowering.go`, `lower_unwind.go` (new `lower_unwind_go.go`), `cleanup.go`, `lower_vla.go`, `library/*.c`, `program.go` | L |
| 9 | `-emit-go-asm` with non-leaf `go_abi` (needs R4). Optional. | `go_assembly*.go` | L |

Risks, ranked:

1. nyanjit shape (R1, R2, R3): the language rules "calls both C and Go functions almost freely" are limited by "no stack areas with calls" and "no generated Go target". Mitigation: state the v1 contract as scalar register locals plus entry-only, and file R1/R2 early.
2. Thread identity: `errno`, TLS, signal masks across two cross-calls (section 3). A silent wrong answer, not a crash. Mitigation: pin by rule (step 5) and fail on use without it.
3. Callbacks and the goroutine stack: C holding a stack address across a callback is undetectable; the box rule (R2) is the only sound answer; until then forbid pointers to locals (R0).
4. `ErrUnsupported` messages are nyanjit-internal ("native execution is unsupported on this platform"): users get unusable errors unless step 2 translates them.
5. The cost cliff: 160 ns per C call versus 2 ns in a gateway body; a `go_abi` function may be much slower than the same function without the attribute. Say so in the documentation.
6. The status ABI (section 4): `ctx` per entry costs two cross-calls; decide between memory cell and R3 before step 8.
7. Silent acceptance today (`go_abi` ignored): any user code written now compiles but runs on the system stack. Step 1 first.
8. Large nyanjit changes may not be approved, in which case the feature stays "Go entries that call C" (still valuable: the user's first experiment).

## 8. First experiment and test plan

**First experiment (the user's request): call an ordinary C declaration from a Go-ABI function.** It needs no compiler change; the harness and results below were run, all in a private copy.

Source (every case below is `extern "Go"` and compiled with `CompileProgramWithSymbols(..., abi.Go, NativeSymbols{Functions: {"write": dlsym write}})`):

```c
long write(int, const void *, unsigned long);
extern "Go" int f(int x) { write(1, "hi\n", 3); return x + 1; }
```

Observed [run, arm64 and amd64/QEMU]: `f(5)` returns 6, "hi" printed, template path = direct (`stackAreas=false, jumps=false, threadBound=false`). Then repeat with: (a) a callback `cb(100000)` that grows the Go stack and calls `runtime.GC()`; (b) a loop of 50 callbacks; (c) mutual recursion Go-ABI to Go callback to `Program.Call`, 1,500 deep (arm64) and 300 deep (amd64); (d) float calls `pow`, `fmaf`; (e) indirect call through a function-pointer object. All correct, `GOGC=1 GODEBUG=gccheckmark=1` included.

Then adjust the plan by what the experiment says: if the 160 ns cross-call is too slow, the contract needs "batch many C calls in one C body" guidance; if R1 is refused the language stays scalar-only; if R2 is refused Go-to-Go calls stay cross-calls.

Test plan for the feature (all new tests in `program_go_abi_linux_test.go`, plus driver tests):

- Both entry paths: `Program.Call` (`Code.Call`, words) and typed Go calls through `Code.Func`/`go_native_bindings` for `-emit-go-asm`; hosted `main` gateway (`program_main.go:178`).
- Goroutine stack growth: deep Go recursion around a `go_abi` function (the mutual recursion of section 8c), GC at each level, from a fresh goroutine so the stack starts small; assert no crash and the result.
- GC stress: `GOGC=1`, `GODEBUG=gccheckmark=1`, `runtime.GC()` inside callbacks, and with a pinned Go argument (`execution.Words`) while the callback shrinks the stack.
- cgo and PureGo: run the package tests with `CGO_ENABLED=0` (PureGo) and `CGO_ENABLED=1`; with cgo the callback path differs (`foreign` callbacks attach C-created threads).
- Attribute and diagnostics: every restriction G1-G9 as one compile-error test with the function and object named; `__has_c_attribute(nyancc::go_abi)`; macro-built attribute (STUDY-unwind 9).
- `-emit-go-asm`, `-emit-object`, `-emit-syso`, `-o`: each rejects `go_abi` with a clear message (step 2); `-emit-go-asm` accepts it later only with R4.
- amd64 under QEMU: `QEMU_LD_PREFIX=/tmp/nyancc-amd64-libc.ZeBbpY/sysroot/usr/x86_64-linux-gnu GOARCH=amd64 go test -exec qemu-x86_64 ...` worked for the scratch tests. [run] The sysroot is in `/tmp` and may disappear: `scripts/amd64-sysroot.sh` rebuilds it (JOURNAL 2026-12-05). ELF-linking tests still fail there for lack of an amd64 cross `cc` (JOURNAL), so run only the JIT and GC tests under QEMU; the GC-at-every-level tests need small depths there (16 s for 300 levels).
- Thread pinning (step 5): a test that sets `errno` in one C call and reads it in the next across many goroutines with `GOMAXPROCS>1`, with and without the pin; the unpinned form must be diagnosed.
- Status form (step 8): the mirror of the unwind tests (`program_unwind_scope_test.go`, `unwind_test.go`) for `try`/`raise` in a `go_abi` function through both directions of the boundary; clean-ups on status edges; a raise with no handler terminates.

## 9. Recommended order

1. Step 1 now (attribute recognised; the silent-ignore hole closes).
2. Run the first experiment as a committed test (step 3) together with step 2 (strict direct body, diagnostics, mode rejections). This is what the user asked to start with.
3. File nyanjit R1 and R2 immediately (they are long-lead); R3 only when step 8 is next.
4. Steps 4-6 (restriction pass, thread pinning, Go call-outs).
5. Boxes/arrays/VLAs when R1 lands (step 7).
6. Status form and `try`/`raise` (step 8) after the unwind chain is stable.
7. `-emit-go-asm` with real Go-ABI bodies (step 9) last, only with R4.

Decisions needed from the user: (a) the C-twin plus Go-body model for `go_abi` functions (section 1.3); (b) v1 contract scalar-only inside a Go-ABI body that calls (section 5, R0); (c) `go_abi` is an error, not a fallback, in `-o`/`-emit-object`/`-emit-syso`; (d) status in a memory cell now, or wait for nyanjit R3.

## Addendum: what Bao's journal says (read 2026-12-06; ../bao/JOURNAL.md and its memory notes)

Read, not run. Bao is the translator behind nyancc's `.syso` path. Claims here come from its journal and should be re-checked against the current Bao before relying on them.

1. **No unwind crosses Go.** Bao's native unwinding checks (Rust panic with two RAII drops, C++ exceptions) all catch inside native code; none crosses a Go frame. That matches the boundary-conversion rule in DESIGN-unwind.md 2.5: a `raise` that reaches a Go boundary becomes a status or a Go panic, never a native unwind through Go frames.
2. **Bao already registers unwind data.** Linux translation recognizes a bundled `__register_frame` and emits an address accessor for local FDE registration, with negative controls (omit the registration and the native panic aborts). This is the working model for the later `.eh_frame` phase (nyanjit phase 4): nyancc's objects have no `.eh_frame`, and for `.syso` output the registration step would be Bao's, fed by FDEs that nyanjit would have to describe.
3. **Static TLS is unavailable in Go-linked executables.** Go's internal linker has no `SHF_TLS` support for host objects, so Bao reaches thread-local data through a thunk (arm64 and amd64 first), later optimized by a per-thread record cache keyed by a hash of the thread pointer, with an opt-in static-TLS stub DSO as a further step. Consequences: (a) nyanjit's planned `ThreadPointer` operation helps `-o` executables with TP-offset relocations but not Go-linked `.syso` programs; (b) the unwind chain's per-thread head costs a call there, and Bao's record-cache design (about 50% of instructions in an allocation-heavy CPython before the cache) is the model to copy if the chain's cost matters; (c) measure the chain's cost in `.syso` mode, not only in the JIT.
4. **Go process exit skips native exit work.** Bao records that automatic static destruction and libc `atexit` callbacks do not run when Go's `main` returns; it exposes a shutdown/finalize API instead. This is why round 6's `atexit` routing through `__cxa_atexit` works only if the program ends through `exit`, not through Go returning; document this for `-emit-go-asm` and `-emit-syso` programs.
5. **Thread lifecycle.** A Go caller must use `LockOSThread` and a native thread-finalize call before releasing an OS thread whose native TLS needs cleanup. For `go_abi` functions that cross-call C, goroutine migration between two cross-calls is the same hazard; the study's idea of pinning with `runtime.LockOSThread` around the C calls matches Bao's own practice.
6. **One bootstrap per executable.** Two generated Bao packages in one executable fail to link (`duplicated definition of symbol crosscall2`), combination with PureGo's own fakecgo was not tested, and cgo needs `-linkmode=internal`. A `go_abi` design that links more than one nyancc `.syso` into one program must account for this.
7. **Toolchain.** Bao pins Go 1.26.x with GOROOT unset and records that Go 1.27 consumers fail with "cgocall unavailable". Decision (user, 2026-12-06): nyancc supports Go 1.27 along the way, so the Go-ABI tests are not pinned to 1.26. Facts checked here: this host's Go is 1.27.4 (`go version`, mise), `go.mod` says `go 1.26.0`, and every nyancc and cmd/nyancc test run in this session, the whole suite included, ran under 1.27.4. So nyancc's JIT and its `.syso` and Go-assembly tests already pass on 1.27.4; Bao's failure concerns its own bootstrap, which a nyancc consumer reaches only with `-emit-syso`. Follow-ups: run the `-emit-syso` link-and-run tests under both 1.26.x (GOROOT unset) and 1.27.x and record the result; find out what 1.27 changed for `runtime.cgocall` (a linkname restriction is the likely cause) and whether nyancc's call path (nyanjit's `execution.CallForeign`, `purego.SyscallN`) depends on it; and keep the Go-ABI work off any runtime-internal linkname so it keeps working on later releases.
8. **Callbacks.** A native Rust callback invoked by libc `qsort` is a standing Bao check. Bao also lists callbacks and aggregate or variadic signatures as outside its typed-binding profile for some modes, so a C-calls-back-into-`go_abi` test should run through the same path Bao uses (PureGo registration) and not assume typed bindings.

---

# Addendum (2026-12-06, after the user's decisions)

User decisions recorded: (1) no C twin for a `go_abi` function; (2) not restricted to register scalars, structs must work, and Go/C struct layout has to be reconciled; (3) the user asks whether Go-ABI and C-ABI functions can share one `.syso`; (4) nyanjit R1-R4 were sent, and the status uses R3 (a second result), not a memory cell.

Consequences for the sections above, before the new material:
- Decision 1 removes the "C twin" model of section 1.3. A `go_abi` function has one body, the Go one, under `go:<sym>`. Callers inside nyancc (C-ABI bodies, address-taken uses, C callbacks) reach it through a generated **C-ABI callback thunk** (callback into Go, then `Code.Call`, section 2.7), and Go-ABI callers reach it with R2 (generated Go-to-Go call) when nyanjit lands it. Until R2 exists, a `go_abi` function is callable from Go and from C-ABI nyancc code (through the thunk, expensive), and its address can only be taken as the thunk's address (a C function pointer value); the thunk is also the boundary record site of DESIGN-unwind 2.5. [infer]
- Decision 4: the status is the second result register; the `ctx` cell of 4.1 shrinks to the handler counter and payload pointer, and R3 must cover **N results** (structs returned in registers need up to 9 integer plus 15 FP result registers on amd64, 16 plus 16 on arm64), not only two. Say so in the request: "results assigned by the Go ABIInternal algorithm", not "a pair".
- Decision 2 makes nyanjit R1 mandatory (structs are stack areas), and needs struct parameters/results in nyanjit's Go ABI entry (section A.3).

## A. Struct layout between Go and C

### A.1 How the two layouts differ [read: `abi-internal.md`, `cmd/cgo/gcc.go`, `cmd/cgo/doc.go`; layout rows [run]]

Same target (linux amd64/arm64, LP64), `nyancc`, `gcc` and `go` run on one struct set (scratch `lay/`):

| Aspect | C (gcc, nyancc) | Go | Reconciliation |
|---|---|---|---|
| Order and padding | declaration order, natural alignment, tail padded to struct alignment | the same algorithm for the same field types. [run] A struct `{char c; _Bool b; short s; long l; void *p; float f; double d; int a[3]; struct{char x; int y;} n}` is 56 bytes with `n` at 52 in gcc, nyancc and Go (`int8,bool,int16,int64,uintptr,float32,float64,[3]int32,struct{int8;int32}`) | identical for ordinary types; generate and assert |
| Widths | `char` 1 (signed on amd64, **unsigned on arm64 Linux**), `short` 2, `int` 4, `long` 8, `long long` 8, `_Bool` 1, enum = `int` or its underlying type, `wchar_t` 4, `_BitInt(N)` rounded up to 1/2/4/8 (nyancc: `machineBits`) | `int8`..`int64`, `bool`, `float32/64`, `uintptr`, `int` 8 | map by width and signedness of the *target* char, never by C spelling (nyancc's `sysoScalarType` and `goAssemblyType` already do) |
| `long double` | 16 bytes, **align 16** (x87 80-bit on amd64, binary128 on arm64) [run] | no such type | `[16]byte` carrier; Go cannot express align 16 (a struct carrying it has Go align 1) |
| Over-aligned (`_Alignas(16)`, `__int128`) | size and align 16 [run: `struct M` size 16 align 16] | the maximum alignment of any Go type is 8 | cannot be a by-value Go struct; reject at the Go boundary, allow behind a pointer |
| Pointers | 8 bytes | `unsafe.Pointer`/`*T`/`uintptr`, 8 bytes | generate `uintptr` (nyancc does, `go_assembly_signature.go:16`). `unsafe.Pointer` in a struct that holds arbitrary or stale C values makes the GC scan it and may abort ("found bad pointer in Go heap"); `uintptr` is invisible to the GC (the user must keep Go referents alive) |
| Arrays | `T[N]` inline; `T[]` flexible, `T[0]` GNU | `[N]T` inline; no flexible member | flexible member dropped from the Go type (nyancc already returns "" for `containsFlexibleArray`, `syso_aggregate.go:68`) and reachable by pointer arithmetic from `unsafe.Sizeof` |
| Unions | overlay | none | `[N]byte` carrier (cgo does the same, `doc.go:188`; nyancc `goOpaqueRecord`, `syso_aggregate.go:~150`). Alignment of the union is lost (Go align 1): put explicit `_ [0]uint64`-style alignment fields or reject when the union's alignment exceeds what the enclosing Go struct will provide |
| Bit-fields | implementation-defined packing | none | byte-array carrier plus generated accessors, or reject. cgo **drops** every bit-field, and any field whose offset it cannot reproduce (`gcc.go:3143-3170`); nyancc uses an opaque carrier for the whole record |
| Anonymous members, unnamed struct/union members | promoted names | embedding promotes fields but is not layout-neutral and cgo forbids C-typed embedded fields (`doc.go:193`) | name them `Anon0`, `Anon1` (cgo: `anon%d`) |
| `#pragma pack` / packed | fields at any offset | every field is naturally aligned | **cannot be a Go struct.** [run] `#pragma pack(1) struct {char c; int i;}`: gcc and nyancc size 5 with `i` at 1; the equivalent Go struct is 8 with `i` at 4. cgo drops the misaligned field. Carrier `[N]byte` plus generated unaligned accessors, or reject |
| Zero-size fields | GNU empty struct is size 0 (nyancc rejects empty records: "empty record definitions are unsupported", run) | a **trailing zero-size field adds padding**: `struct{int32; struct{}}` is 8 bytes, gcc's is 4 [run] | omit trailing zero-size fields (cgo does, `gcc.go:3196-3204`); keep interior ones only if useful |
| Field names | `a`, `_a`, keywords legal | exported-ness matters for use from other packages; `type`, `func`, ... are keywords | export the first letter or keep as-is in the same package; rename keywords with a leading `_` (cgo rule); `nyancc` already has `goAggregateFieldNames` |
| `bool` values | `_Bool` is 0 or 1 | a Go `bool` that is not 0 or 1 is undefined behavior in the compiler | nyancc `_Bool` is always 0/1; for values coming from C memory the byte must be normalized first |
| Endianness, `long` on other OS | little endian, LP64 | same | Windows/386 are not targets |

### A.2 Where size/offset facts are available in nyancc

`cRecord` has `bytes`, `alignment`, per-field `offset`, `bitField`, `anonymous`, `flexible`, `alignment` and `pack` (`c_record.go:13-18`, `:67`, `:113-115`); a Go carrier generator with validation already exists (`syso_aggregate.go`: `goType` for register-eligible flat records, `goMemoryType` for any record, `rememberRecord` sharing identical layouts, `memoryAlignment`) and a compile-time size assertion in generated Go (`go_native_aggregate.go:134`: `var _ [N-int(unsafe.Sizeof(v))]byte; var _ [int(unsafe.Sizeof(v))-N]byte`). Inside C source, nyancc evaluates `_Static_assert` with `sizeof`/`offsetof` (`static_assert.go`, `offsetof.go`) [run: a failing assertion prints `static assertion failed: ...`; matching layouts pass; nyancc and gcc gave identical `sizeof`, `_Alignof`, `offsetof` for every row above on arm64].

### A.3 How a Go-ABI nyancc function receives and returns structs

Go ABIInternal (`abi-internal.md:165-190`, [read]): each struct field is **register-assigned separately** (its own integer or FP register; nothing is packed into eightbytes), nested structs recursively, zero-size values are stack-assigned, an array of length 0 or 1 is register-assigned, **an array of length greater than 1 makes the whole argument stack-assigned**, and so does anything that does not fit in the remaining registers (amd64: 9 integer RAX RBX RCX RDI RSI R8 R9 R10 R11, 15 FP; arm64: 16 and 16). Results use the same algorithm independently of the arguments.

C ABIs differ and each rule matters at a cross-call (not at the Go entry):
- SysV amd64: classify by eightbyte; at most 16 bytes in registers (INTEGER and SSE mixed per eightbyte), larger or unaligned by memory (stack copy; `sret` for results).
- AAPCS64: composite of at most 16 bytes goes in x0/x1 packed (so `{int a; int b;}` is **one** register), larger by reference to a caller copy; an HFA of 1-4 same-type floats goes in `v0`-`v3`.
- Consequence: `struct {int a; int b;}` is one x0 in C and two registers in Go on arm64. `{float, float, float}` is three FP registers in both on arm64 (HFA) but amd64 C packs two floats in one XMM0 and the third in XMM1; Go uses three XMM. nyancc already has both converters: `planCall` (`abi_records.go`, `abi_record_x86_64.go`, `abi_record_aarch64.go`) for the C side and `object_go_gateway_*.go` for the Go-register side (JOURNAL 2026-12-04: "field-by-field Go structs").

For a `go_abi` function:
1. **Receiving**: the entry parameter list is the flattening of the Go parameter list. Each register-assignable struct is expanded into scalar parameters in field order (`ParamWord` per field, `WordFloat` for FP fields, in `ir.Program.Signature`), which is what nyanjit's Go entry already accepts; the body reconstructs the struct in a stack area (R1) or keeps the fields as register Vars (when the struct is never address-taken). Stack-assigned aggregates (array length > 1, too many registers) need stack-argument entry parameters, which nyanjit's Go entries do not accept (nyancc's direct Go assembly handles stack-passed *scalars* only, JOURNAL 2026-12-04 item 4). **v1 rule: reject, at compile time, a `go_abi` parameter or result that the Go algorithm stack-assigns.** The user-facing remedy is to pass a pointer.
2. **Returning**: needs R3 with N results. Until then only structs whose register assignment is a single register (one scalar field or a flat struct of two fields on a target allowing a pair) can return; larger ones are rejected.
3. **Calling C with a struct by value** from a Go body: unchanged lowering (`callWithOutboundArea`, `lower_outbound.go`, an outbound block in a stack area), legal with R1.
4. **Passing pointers to structs** (the escape hatch): the C layout rules above apply to the pointee; the pointee must be non-moving (C memory, a pinned Go object) for as long as C may hold it, and a Go stack object must not be passed (R2 rule of section 5).
5. A struct containing a Go pointer must not be passed by value to a Go-ABI nyancc function: the frame is pointer-free (all-zero maps, section 2.3), so a pointer field would be invisible to the GC after the call starts. v1 rule: pointer fields are `uintptr`.

### A.4 Should nyancc generate the Go declaration from the C one?

Yes. It already does for bindings (`syso_aggregate.go`, `go_native_bindings.go`); the new rule is to make the same generator the **single source of truth** and to generate checks, because a hand-written Go struct cannot be proven equal to the C one by nyancc alone.

Rule set (proposal):
1. A C record used in the signature of an exported (`extern "Go"`) function, or named by a new `[[nyancc::go_type]]` on its declaration, gets a generated Go type in the package. Name: the tag, exported by upper-casing the first letter, collision-free (`NyanccStructN` fallback, existing).
2. Field mapping by size and signedness of the target (table A.1). Pointers and function pointers: `uintptr`. Enums: the underlying integer. `_Bool`: `bool`. `_Atomic T`: the representation of `T` with the atomic's alignment checked (nyancc already does, `syso_aggregate.go` comment on atomics). `_BitInt(N)`: sized integer with a documented normalization. `long double`, complex long double: `[16]byte`, `[32]byte`.
3. Padding is emitted as explicit blank fields `_ [n]byte`, exactly the gaps nyancc computes, so the Go layout equals the C layout field for field (cgo's `pad`, `gcc.go:3066`).
4. Representable only if every field is at its natural Go offset. Otherwise the whole record becomes an opaque `[N]byte` carrier (unions, bit-fields, anonymous members, packed records, over-aligned records ≤ 8) with generated accessors for the named non-bit-field members (copy through `binary`/`copy`, so alignment is irrelevant). Over-aligned records with alignment above 8 are an error in a by-value Go signature and allowed behind a pointer.
5. Trailing zero-size members and flexible array members are omitted from the Go type; interior zero-size members are kept only when they do not end the struct. Empty records stay rejected by nyancc.
6. Embedding is never generated; anonymous members get `AnonN` names.
7. **Checks, generated, in both directions.**
   - Go side, at Go compile time, for every generated type: size, alignment and every field offset, using the existing negative-array-length idiom: `var _ [C - int(unsafe.Sizeof(T{}))]byte` and `[int(unsafe.Sizeof(T{})) - C]byte`, the same for `unsafe.Alignof` and `unsafe.Offsetof(T{}.F)`. This is the direction that catches a future Go compiler or a hand-edited type; it costs nothing at run time.
   - C side, at nyancc compile time: nyancc emits no C assertion for a type it generated (it would be tautological); it asserts for a type the user declared on **both** sides: `[[nyancc::go_type("pkg.T")]]` names an existing Go type and nyancc writes a generated `_test`-free check file that contains the offsets from the C record, so the Go compiler checks the hand-written Go type. If the user wants the check inside the C translation unit (a header shared with C code), `_Static_assert(sizeof(struct S) == N && offsetof(struct S, f) == K, ...)` already works and is the documented idiom.
   - Run time (`init`): not needed for layout, only for facts the Go compiler cannot see: that the **C library's** `struct stat`-like types equal what nyancc assumed. For declared-only (non-nyancc-defined) libc structs, emit a run-time size probe in package `init` through one cross-call to a generated C function returning `sizeof` and offsets, and panic on mismatch. Compile-time is preferred; use run time only for imported native types.
8. Diagnostics: error at nyancc compile time when a type used by value in a Go signature is stack-assigned by Go (A.3), over-aligned, or contains a Go pointer; warning when a generated Go type had to become an opaque carrier; error `go_type` mismatch is detected by the Go compiler (generated checks).

### A.5 What Bao and cgo do [read]

- **Bao** has no struct support: its signature manifest accepts only the scalars `int8..uint64, uintptr, pointer, float32, float64` for parameters and results (`bao:bindings/manifest.go:41-58`) and rejects aggregates (`bao:bindings/dwarf_test.go:96` expects "aggregate" as a rejection reason). Its Go side is a typed function over a `baoCallFrame{fn uintptr; result uint64; args [32]uint64}` called through `runtime.cgocall` (`bao:bindings/generate.go:49`). So struct layout is entirely nyancc's problem (nyancc's `syso_aggregate.go` and the packed-argument adapters).
- **cgo** (`cmd/cgo/gcc.go:3075-3215`, `doc.go:160-195`): reads DWARF and builds a Go struct with explicit `_` padding fields, so the Go layout equals the C layout; **drops** bit-fields, misaligned (packed) fields and any field whose Go placement would differ; removes a trailing zero-size field to keep sizes equal (issue 9401); represents unions as byte arrays of the same length; forbids Go structs embedding C types; renames fields that are Go keywords with a leading underscore; maps C pointers to `*T`/`unsafe.Pointer` and `long` to `C.long` (int64). It checks nothing at run time; layout correctness comes from DWARF being the compiler's own view. nyancc has no C compiler DWARF, so it computes layout itself, which is why nyancc must assert (rule 7).

### A.6 First experiment

Done, scratch only: the layout table of A.1 run on nyancc, gcc and Go. Result on arm64: nyancc equals gcc for `sizeof`, `_Alignof` and `offsetof` on every row (including packed 5/1, `_Alignas(16)` 16/16, `long double` 16/16, HFA 12); Go equals the C layout for the ordinary row and differs for packed (8/4 vs 5/1) and trailing zero-size (8 vs 4). Next step (small): add to the existing syso generator the check lines of rule 7 for field offsets and alignment, with a test that a deliberately wrong hand type fails `go build` (a `go vet`-free negative-array-length error). Then the second step: a `go_abi` function taking `struct {int32 a; int32 b;}` and `struct {double x; double y;}` by value and returning one flat struct, run on arm64 and amd64/QEMU, compared with the same function behind the gateway; blocked on nyanjit R1 (struct reconstruction) and R3 (N results) for anything but argument-only structs held in register Vars.

## B. Go-ABI and C-ABI bodies in one `.syso`

### B.1 What the Go runtime needs for a body that runs on a goroutine stack [read; GOROOT 1.27.4 sources, plus the experiment]

- A **pclntab entry** (`_func`: entry pc, frame size via `pcsp` table at every pc, `funcdata` for argument/local pointer maps, `pcfile/pcln`, flags) found by `runtime.findfunc(pc)` through the `findfunctab` buckets. Every runtime service that walks a goroutine stack depends on it: stack **growth** and **shrink** (`copystack` walks frames to adjust pointers, `traceback.go:572` `finishInternal`), **GC stack scanning**, panics and `recover`, `runtime.Callers`, profiling, async preemption (`isAsyncSafePoint` returns false when `!f.valid()`).
- A **split prologue** (compare `SP` with `g.stackguard0`, call `morestack`) unless NOSPLIT with a frame within the nosplit budget (about 800 bytes in total over a chain; nyanjit's managed frames use 640).
- Frame size recorded in pcsp, frame pointer layout on arm64/amd64, `NO_LOCAL_POINTERS` or real stack maps.
- `FuncFlag` asm bit for hand-written code (no async preemption).
All of this is produced by Go's own compiler and assembler into the Go object (`.o`); the Go **internal linker** assembles pclntab only from those.

### B.2 What the internal linker does with a host ELF object [read: `cmd/link/internal/loadelf/ldelf.go`; run]

`loadelf.Load` creates one `STEXT` symbol per `SHF_EXECINSTR` section (named `pkg(.text)`) plus symbols for each `STT_FUNC/OBJECT/NOTYPE` entry as interior symbols of that section (`ldelf.go:514-535, 553-570, 653`). It records no `FuncInfo`, no pcsp, no funcdata. So the code is in the text segment, calls and relocations are applied, but `findfunc` fails for any pc inside it. (A related detail: a global symbol in the object named like a Go function, e.g. `main.hostbody`, crashes the linker, "unexpected non-empty interior symbol", `loader.go:1810`, because it collides with the Go-defined symbol [run].) Only ABI0-visible symbols are reachable, i.e. through an assembly shim or a Go `//go:linkname`-free body-less declaration with a `.s` reference that makes the compiler emit an ABI0 wrapper [run: `relocation target main.hostbody not defined for ABIInternal (but is defined for ABI0)` without the shim].

### B.3 Experiment [run: arm64 native, Go 1.27.4 and Go 1.26.10 (via `GOTOOLCHAIN`), `CGO_ENABLED=0`; amd64 not run for this one]

A hand-assembled ELF object `host.syso` (aarch64 gcc) holding a function `hostbody` that allocates a 64-byte frame, saves `x30`, calls a target address passed in `x0` (`blr x0`) and returns, linked into a Go package with a `.s` shim `callhost` (`MOVD $·grow(SB), R0; CALL hostbody(SB)`). The target `grow` is Go: it recurses with 512-byte frames (forcing stack growth) and/or calls `runtime.GC()`.

- Control (target returns at once): works, "ok".
- Target recurses to depth 10 or calls `runtime.GC()` (depth 1): **`fatal error: traceback did not unwind completely`** (`runtime/traceback.go:572`) from `copystack` (growth) and from stack scanning, on **both** Go 1.27.4 and Go 1.26.10. The goroutine trace stops at `main.grow`; the host frame is invisible to the unwinder.
- A host function that calls a Go function by `bl symbol` hung: the `R_AARCH64_CALL26` against `main.grow` was left as a branch to itself in the linked binary (infinite loop at `hostbody+0x8`, seen with `objdump`). Not a design fact; the linker did not resolve a reference to a Go function by name from a host object. Pass the address in a register instead.

So: **a function body in a `.syso` cannot be a frame the Go runtime walks.** A leaf that never calls Go, never takes a signal that needs a traceback inside it and returns promptly does work (the control), but cannot be preempted (`isAsyncSafePoint` is false for an unknown pc) and a long loop stalls stop-the-world until it returns. Not run: profiling signals (SIGPROF) in the unknown pc.

### B.4 What Bao does with function symbols [read]

`bao translate` rewrites the native image into a Go-linkable ELF relocatable: symbols from executable sections become `STT_FUNC` (`bao:translate/elf.go:110-117`), the generated package carries `.s` files with `MOVD $sym(SB)` address accessors (`SymbolAddr0` etc., seen in the nyancc syso output `symbols_linux_arm64.s`) and Go bindings that call `runtime.cgocall` with a `baoCallFrame`. Bao treats every native function as C-ABI code that runs on the system stack; it has no pclntab, funcdata or stack-map synthesis, and its notes (JOURNAL 646-684, 3851, 4880) show it even fights the internal linker's `findfunctab` density limit (255 functions per 4 KiB) for large images. Its README states the Go-to-native transition is `cgocall`, never a goroutine-stack call.

### B.5 What happens today for a Go-ABI leaf in a `.syso`

`nyancc -emit-syso pkg dir/ -abi go f.c` is refused: `nyancc: syso output requires the C ABI for the native object` [run]. Without `-abi go`, an `extern "Go"` leaf is also a C-ABI body behind a `cgocall` binding (the package contains `bindings_*.s`, `symbols_*.s`, `nyancc_entries_*.go`, `native_N_*.syso` [run, `o2/`]). For `-emit-go-asm`, a Go-ABI leaf is emitted as assembly `TEXT` with a Go-assembler frame (works, the assembler supplies pclntab: `emitDirectGoAssembly`, `go_assembly.go:174-`).

### B.6 Can nyanjit or Bao supply the missing metadata?

- Bao/`loadelf`: **no** with the stock linker. Per-function pclntab entries are generated by the Go toolchain from Go objects; an ELF host object has no channel for them. A linker patch would be needed, which Bao's JOURNAL says must be an explicit decision. Not recommended.
- nyanjit: it registers frames at **run time** (`goregister`, a JIT module with pcsp/funcdata, `register_linux_abi64.go`); that works only in the JIT and in a process, not in a static object. For AOT it has `ContextExternal`, which by its own docs registers nothing (`nyanjit:README.md:295`).
- What nyanjit *can* supply (R4): bytes for a function that lives in a **Go assembly** `TEXT` symbol with a fixed assembler-chosen frame. The Go assembler emits the split prologue, pcsp, `NO_LOCAL_POINTERS` and the frame for it, as `emitDirectGoAssembly` already does for leaves (`TEXT ·f(SB), flags, $frame-args` with the body behind a `NOFRAME` leaf label). For non-leaf bodies the body's calls must be `CALL` instructions the assembler can see, so the generated assembly must contain the call instructions in assembler form (`CALL ·helper(SB)`), not opaque `WORD` data. That is the substance of R4.

### B.7 Closest feasible shape

A single `.syso` cannot hold Go-ABI bodies with calls (B.3). The feasible, already-near shape is **one generated package, built by one `nyancc -emit-syso` command**, whose files are:
- `native_N_*.syso`: all **C-ABI** bodies (as today, via Bao), including bundled library code, cross-call stubs (`__nyancc_xcall`), callback thunks and clean-up helpers;
- `nyancc_goabi_*.s`: the **Go-ABI** bodies as Go assembly `TEXT` symbols, one per `go_abi` function, with assembler frames; their `CALL`s to C go through generated Go helpers (the `baoBindN` closures or a `cgocall` helper, the same transition as Bao's) and their `CALL`s to Go functions are plain `CALL ·fn(SB)`;
- `nyancc_goabi_*.go`: declarations and typed wrappers (the Go callers see ordinary `func F(a T) R`), the generated Go struct types of section A and their checks.
Bao already writes `.s` and `.go` files next to the `.syso` (`bindings_*.s`, `symbols_*.s`, `nyancc_entries_*.go` [run]), so adding nyancc's own `.s` to the same directory is the established pattern; `-emit-go-asm` already generates Go-ABI assembly and the foreign form calls `.syso`-free C bodies, so the pieces exist, but they are not yet joined.
Requirements, all on the nyanjit side: R4 (a `ContextExternal` Go-ABI function with calls in a frame the assembler provides, i.e. the call sites expressed as assembler-visible instructions or a fixed frame with known call sites) and R1 (stack areas in such a frame); and on the nyancc side a symbol-linking step so the `.s` can reference `.syso` symbols (Bao's `MOVD $sym(SB)` accessors) and the `.syso` can call back into the Go-ABI bodies only through the callback thunk (never `bl` into Go text from host code, B.3).

If R4 is refused, the fallback is the existing foreign form for everything (C-ABI bodies in the `.syso`, Go entries as `cgocall` bindings), and `go_abi` stays JIT-only (the direct Go template of section 1.3, in-process, runtime-registered frames), which is also what this study ran.

### B.8 Recommendation on decision 3

Do not make `go_abi` an error in `-emit-syso`; make it a **mode of the same command that emits an additional `.s` file**, gated on nyanjit R4. Until R4 exists, report the precise reason in the diagnostic ("Go-ABI bodies need Go-assembler frames; a `.syso` body has no pclntab entry") instead of the current generic message. Priority: A.4 rule 7 (layout checks) and the A.6 first step now; B.7 after R1/R4 land.

## Status note (2026-12-06): A.4 rule 7 and the A.6 first step are done

Done (no nyanjit change, no `go_abi` work):
- Every Go declaration the syso/Go-assembly generator writes for a record (`sysoAggregateTypes.rememberRecord`, `syso_aggregate.go`) is now followed by size, alignment and per-field-offset assertions in the negative-array-length form (`go_layout_check.go`, `goLayoutSpec.writeGo`); the generated file imports `unsafe` for them. Pointers were already `uintptr` (`goAssemblyType`), so rule A.1 needed no mapping change.
- `nyancc -emit-go-layout` / `nyancc.EmitGoLayoutCheck` take a C record and the name of a hand-written Go type and write the Go assertion file plus a `_Static_assert(sizeof/_Alignof/offsetof)` header for the C side (documented in docs/IMPLEMENTATION_DEFINED.md, "Go-facing record layouts and their compile-time checks").
- Diagnostics for packed records, flexible members and incomplete records in a Go-facing signature now name the member and the offset (`goRecordDiagnostic`).
- Tests (`go_layout_check_linux_test.go`): generated types build and vet under Go 1.26.11 and 1.27.4 for GOARCH arm64 and amd64; ten deliberately wrong hand-written types (field order, missing alignment, `int` for `int64`, trailing zero-size array and empty struct, lost alignment, short carrier, packed as natural struct, `int` for C `long` on 386, int64 alignment on 386) fail `go build` naming the type (the two 386 cases also under `go vet`); the C skeleton is accepted by gcc and by nyancc; a layout differential over the random record shapes of `fuzz_layout_test.go` (400 seeds, 1017 records) found nyancc's layout equal to gcc's and all 858 generated Go carriers build.

Deviations from the proposal in A.4:
- Rule 4 asks to reject alignment above 8 by value. `TestGoBindingsOveralignedRecord` shows frame-passed `alignas(32)` records working (size and offsets correct, Go alignment lower, binding copies at an aligned base), so that case is not rejected; the register path already refuses it. Rejecting it is a one-line change in `goBindingTypeError`'s caller if the user wants A.4 strictly.
- Rule 5 says flexible and trailing zero-size members are dropped from the generated type; the generator still refuses such a record (`goMemoryType` returns ""), now with a precise diagnostic. Dropping is implemented only in the hand-written check (the flexible member is excluded from the offsets).
- Rule 4's accessors for carriers are not generated: the carrier machinery has no accessor generator. What it would take: a method set per carrier (`func (c *NyanccStructN) Field() T { return T(binary.LittleEndian...) }` at the C offset, bit extraction using `member.shift`/`bits`) emitted next to the `[N]byte` type; the offsets are already known and asserted by the C side in the hand-written mode.
- A struct whose C alignment exceeds Go's (carrier, `long double` member, `_Alignas` within 8) keeps Go alignment 1 or the field's; a leading `_ [0]uint64` field would give alignment 8 and is not generated yet.
- The run-time size probe for imported native structs is not implemented (no compile-time number exists for them; it needs one generated C function returning `sizeof`/`offsetof`, called from `init`).

Blocked on nyanjit: everything in A.3 (`go_abi` functions receiving or returning structs) needs R1 (struct stack areas) and R3 (N results); none of it was started.

## Addendum: nyanjit R1 design, approved by the nyanjit user (relayed 2026-12-06)

Implementation starts after nyanjit's Go write-barrier work lands. No new nyanjit API. Rules that bind nyancc's lowering of `[[nyancc::go_abi]]` bodies:
1. An address derived from a stack area may feed loads, stores, atomics, compares, branches and C-call arguments. It may not be live after any call, stored as a value, set into a Var, passed to a Go call, or returned (returning one is rejected outright). Addresses are recomputed after calls.
2. The difference of two addresses of the same frame's stack areas is a clean integer offset and is allowed across calls.
3. A C call with by-value records, or blocks over 8 words: nyanjit copies the area region into a buffer, translates the arguments, calls C and copies back, so the address a C callee receives is valid only for that call. An object whose address a callee keeps across calls must live in heap or C memory.
4. nyancc's outbound packing currently stores absolute addresses of other areas (indirect copies, the result record) into the block. Under rule 1 those must become offsets inside the one outbound area, with the adapters adding the block base. This is nyancc-side work.
Order on the nyanjit side: step 1 (the check, with stack-address C-call arguments still rejected) lands first and already allows arrays, records and address-taken locals in calling functions; the copying bridge follows.

## Addendum: nyanjit R1 step 1 landed (relayed 2026-12-07)

nyanjit main `a50194c` (code), `531daca` (docs: nyanjit docs/ir.md 4.5 and README Safety). `ContextGoManaged` functions that make calls may now have stack areas (arrays, records, address-taken locals). Rule, checked at both tiers: a value derived from a stack area may address loads and stores and feed arithmetic, compares, branches and label arguments, but may not be live across any call, stored as a value, set into a Var, passed to a Go, C, system or tail call, or returned. Recompute addresses after each call. Plain values: the difference of two addresses in the same frame, and an address ANDed with a constant mask below 16 (alignment tests). `StorePointer` never takes a stack address (`ErrInvalidFunction`). Errors are `ErrUnsupported` naming the value and the call. Still rejected until step 2 (the copying bridge, in progress): C calls with stack-address arguments (by-value records, blocks over 8 words). ppc64le C entries in managed context save every nonvolatile register, so their frames exceed the 640-byte managed limit until R2. The nyanjit user's decisions on R2-R4 are in nyanjit TODO.md, "Go-ABI requests from nyancc: follow-ups (2026-12-06)".

## Status note (2026-12-07): steps 1-7 built

Built and tested (JOURNAL 2026-12-07 has the file list): the attribute (step 1), strict managed Go bodies in the JIT (2), the first experiment as a committed test (3), the restriction pass with direct go_abi-to-go_abi calls (4), the thread pin (5), Go call-outs (6), and frame objects next to calls (7). Not built: step 8 (status result, `try`/`raise`/clean-ups/`defer` in go_abi functions) and step 9 (`-emit-go-asm`). Where the later text of this document and the sections above disagree, this note and the addenda win.

What the language is now:
- `[[nyancc::go_abi]]` (spellings: `[[gnu::nyancc_go_abi]]`, `__attribute__((nyancc_go_abi))`) on a file-scope function. One body, the Go one, no C twin (user decision). A go_abi function with external linkage is a Go entry (`Program.Call`, `Program.GoFunc`), whether or not it is `extern "Go"`; it has no C entry (`CEntryAddress` says so).
- Only go_abi functions call a go_abi function (a direct generated Go-to-Go call, R2, bound with `BindGroup`), and no address of one can be taken. A C-ABI caller needs the callback thunk of 2.7, which does not exist; the link refuses it with the position. This is why `main`, variadic, `inline` and signal-handler functions cannot be go_abi.
- A go_abi body calls ordinary C declarations (native symbols, nyancc C functions, function pointers) as cross-calls, and Go functions through `extern "Go"` prototypes without a definition (`NativeSymbols.GoFunctions`, section 6 of the work breakdown). Scalars only, both ways.
- Frame objects (arrays, records, address-taken scalars, VLAs, volatile and atomic objects, compound literals) are allowed next to calls under nyanjit R1: their addresses may be used to access them and as C call arguments, within one expression; a C callee works on a copy of the frame's areas for that call (it must not keep the address, and it sees at most 16-byte alignment). Anything that would hold such an address in a variable, store or return it, or hand it to Go is refused with the object named.
- The pin: a body that uses errno, thread-local objects, thread-affine library functions or the floating-point environment holds `runtime.LockOSThread` for the whole invocation.
- Refused with "not yet supported in Go-ABI functions": `try`, `raise`, clean-up attributes, `defer`, setjmp and the context functions. Refused for lack of nyanjit stage 3: records, complex and `long double` by value in a go_abi signature, and by-value C calls whose outbound block would hold frame addresses (a record result; on arm64 a record over 16 bytes).
- Go releases: Go 1.27 (the tested one). With other releases or `nyanjit_no_split_prologue`, a go_abi function works if it fits 640 bytes and calls no other go_abi function; otherwise the message says which release and why. The suite passes on 1.26.11 with those cases skipped.
- Costs and caveats to document to users: about 160 ns per cross-call; runaway recursion ends in Go's "goroutine stack exceeds" fatal error (frames are checked, so it grows like Go's, with no depth cap); a Go panic or `runtime.Goexit` through a go_abi frame skips the unlock of a pinned function.

Deviations from the proposal in this document:
- G2/R0 (no memory objects with calls) is replaced by the R1 rules, enforced by `checkStackEscapes` (syntactic) with nyanjit's check as the backstop; G3 (no VLA) is lifted (VLAs work: their slot holds a heap pointer, not a frame address).
- The C twin, `ctx` cell and callback thunk of sections 1.3 and 4 are not built.
- Go call-outs take Go function values (not code pointers) so the signature can be checked.
- Thread pin by default for affine references; the "use without the pin" diagnostic exists for the case where the pin functions are unavailable (`goABIPinFunctions`), which is how the test reaches it.

### Step 8: plan, from what nyanjit really provides

R3 stage 1 gives the model (`abi.Signature`, `ParamWord`, `Results`, `Builder.Call(flavor, target, sig, args)`), not the capability: a Go-ABI function and a Go call still have at most one result word. nyancc-side reproducer (a scratch test in package nyancc; `u := abi.Word{Bits: 64}`):

```go
b := nyanjit.NewBuilder()
x := b.ParamWord(u)
b.Results(u, u)
b.Return(x, b.Add(x, b.ConstNative(1)))
p, _ := b.Finish()                       // accepted
_, err := compile.Lower(target, p, goABIConfig()) // "nyanjit: function exceeds backend limits"
// and: b.Call(abi.Go, b.Symbol("go:other"), abi.Signature{Params: ..., Results: []abi.Word{u, u}}, x)
// returns 2 Values, then Finish fails: "call signature lists 2 result words; this version returns at most one: nyanjit: invalid function"
```

Still missing, and what stage 3 must give (ask for Go ABIInternal assignment of the results, up to 9 integer and 15 FP result registers on amd64, 16 and 16 on arm64, not just two): (a) `Return` with several values in a `ContextGoManaged` Go-ABI function and `Func` accepting them; (b) `Builder.Call` and `OpCallResult` for Go calls (generated and ordinary Go) with several result words; (c) a way for the host to receive them: `Code.Func` with tuple results (`func(T) (T, uintptr)`) and an N-word `Code.Call` (today `Call` returns the first word and `CallPair` two for 64-bit results); (d) by-value aggregates in Go entries and Go calls (the register-assignment algorithm of A.3), which also unblocks records in go_abi signatures. Stage 2 (sign extension of C arguments and results) is not needed: nyancc extends by hand (`cCallArgument`, `scalarCallResult`).

Plan once (a)-(c) land:
1. Signature. A go_abi function that may unwind (by `analyzeUnwind` and the transitive closure over go_abi callees and may-unwind C callees; indirect calls count as may-unwind) gets a second result word, the status (0 normal, otherwise the address of the in-flight record in C memory: tag, payload pointer and size). Functions that cannot unwind keep the one-word signature. The entry Go code sees is a wrapper `go:<sym>` that calls the status body `go:<sym>$st` and stops with a message when the status is set (fail-stop), or returns it as an `error`-like word if the user asks (decision needed).
2. Lowering. A per-function exit ladder, one landing label per scope node, built from `planVLACleanups` (`vla_scopes.go`), with `curNode` tracked in `statement()`; after each call that may unwind, `Branch(status != 0, ladder[k])`; `raise` stores the tag and payload and jumps to the ladder; `try` is a branch-only lowering (match the status against the clauses in order, run the handler, or continue up the ladder; `reraise` keeps the status). No checkpoint, so none of the `jumps` machinery; clean-up objects stay in the frame and are passed to the clean-up function as a C call argument (legal now). A clean-up that raises on the status edge must not overwrite the in-flight status (save and restore around the action, or forbid it).
3. The two-phase search needs a handler count across Go frames (a goroutine has no per-goroutine slot reachable from generated code): a hidden `ctx` parameter (a C-memory block holding the handler stack, the in-flight record and the 256-byte payload), allocated by the wrapper with one cross-call per outermost entry (about 320 ns, paid only by may-unwind functions) and passed down through status-form calls.
4. Boundaries: Go-to-chain: a call from a go_abi body to a C function that may unwind goes through a bundled C stub `__nyancc_xcall(fn, args, ctx)` that registers a boundary whose resume lands in the stub and stores the in-flight record into `ctx`; today such a callee is a boundary and a raise stops the program (tested), which stays the fallback. Chain-to-Go: a status reaching a C-ABI frame becomes `raise`, through the callback thunk (callback into Go, `Code.Call` of the status body, check the status, `raise` from the thunk's frame), which is also the missing C-ABI entry of a go_abi function (function pointers to go_abi functions, calls from C).
5. `<stdunwind.h>` macros become a compiler primitive with two lowerings (checkpoint form in C-ABI functions, status form in go_abi functions). `raise`/`try` with no go_abi involved are unchanged.
6. Tests: the mirror of `unwind_test.go` and `program_unwind_scope_test.go` through both directions of the boundary, clean-ups on status edges, a raise with no handler terminating at the raise site, GC and stack growth in the middle, `GOGC=1`, QEMU, real x86-64.
What nyanjit must not be asked for: a thread pin (nyancc has it) or pointer-to-local support (the area bridge covers C calls).

Smaller nyanjit observations from this round, none blocking: (1) the `ErrUnsupported` text for the stack-address rules ends with "native execution is unsupported on this platform", which is wrong for a provenance rule (any go_abi function with `int *p = a;` shows it); (2) `ErrBackendLimit` names no limit ("function exceeds backend limits"); (3) `BindGroup` on a build without the split prologue returns only `ErrInvalidCodeOptions`; (4) an address rounded for `alignas` above 16 (`And` with a high mask) loses the "stack address ANDed with a constant below 16" exemption, so `(unsigned long)&aligned_obj & 15` cannot be returned; (5) the area bridge copies at 16-byte alignment, so an over-aligned object passed to C is refused by nyancc.


## Status note (2026-12-07, later): step 8 built with the status in a memory cell

The coordinator asked to go on without waiting for nyanjit stage 3, with the status in the hidden context block (decision (d) of the first addendum, memory-cell variant) and no dependence on multi-results. What is built, in the four stages that were asked for (all in `go_abi_unwind.go`, `library/unwind.c`, `library/unwind_go.c`, `go_abi_*_test.go`):

- **(a) Clean-ups, `defer` and `[[nyancc::scope]]` on normal paths.** Allowed in go_abi functions (the scope plan of `vla_scopes.go` runs the actions at every exit edge, as in C-ABI functions; cleanup objects are frame objects passed to the clean-up function as a C call argument; VLAs are released). No record is registered.
- **(b) `raise`, `try`, `catch(...)`, `catch (&tag, T x)`, `reraise` between go_abi functions.** The `<stdunwind.h>` macros are unchanged: the lowering recognises the calls they make (`__nyancc_raise`, `__nyancc_reraise`, `__nyancc_try_enter`, `__nyancc_try_leave`, `__nyancc_try_nomatch`) in a go_abi function and lowers them in the status form. A go_abi function that raises, tries, or calls one that does (`goABICtx`, a fixpoint over direct calls, `analyzeGoABIUnwind`) takes a hidden last parameter, a pointer to a context block in C memory (`struct go_ctx`, layout in `library/unwind.c`): status word, handler count, target, match, the in-flight tag/name/size/payload, a `unwinding` counter and 32 entries (one per active try statement: mode, up to 8 clause tags). Body symbol `go:<sym>$st`; the Go-visible entry `go:<sym>` of an external function is a generated wrapper that makes the context (the VLA allocator), calls the body, calls `__nyancc_go_ctx_done` (stops the program if a status survived) and frees it. `raise` calls `__nyancc_go_raise`, which does phase one on the entries (no clean-up has run, an exception no try catches stops the program at the raise: "raise of &E: no handler in this thread's chain (no clean-up has run)", the existing message), sets the status and names the target entry; the function then jumps to its exit ladder. The ladder (`emitLadders`) has one label per scope node of the plan, newest first: run the action (with `unwinding` raised), go to the parent; the root returns with the status still set. After every call to a go_abi function that may leave with a status (`goABIMayUnwind`) the caller reads the status and jumps to the ladder of its current scope (`curNode`, tracked lexically in `statement()`, `declareAction` and `runScopeActions`). A ladder step that is the leave action of a try frame object first asks whether that try is the target and, if so, enters the handler by jumping back into the try statement's condition with the result 1, as the checkpoint form returns twice (the clause tests of the macro then pick the clause by `match` and `cursor`). Nothing in a go_abi frame is registered with the chain: the context is the only state, so a moved stack is harmless. Phase one is exact for the go_abi frames. Deviations: the clause tags of a try statement are copied into the context when it is entered (at most 32 active try statements; a message otherwise); a raise while a clean-up runs during an unwind is "double fault" even if a try inside the clean-up would catch it (the chain allows that; here it is refused); a try statement's handler is not caught by its own try (as in C).
- **(c) Boundaries.** *Go to chain:* a call from a go_abi function that can catch, to a nyancc C function (or through a function pointer), goes through the gate `__nyancc_xcall` / `__nyancc_xcall_f` (`library/unwind_go.c`, linked when the program has a go_abi function and a raise or try somewhere): the call is lowered with the outbound adapter of its shape (the register image in an argument block) and the stub, an ordinary chain function with a `try`/`catch (...)`, calls the adapter. A raise in the callee, through any number of C frames with clean-ups, is caught by the stub after those clean-ups ran; `__nyancc_go_adopt` moves the exception into the context and finds the handler there, and the go_abi caller reads the status after the call and unwinds its own frames. Limits: phase one cannot look into the go_abi frames before the C frames' clean-ups run (the gate catches everything), so an exception that no Go-ABI handler matches stops the program late ("no handler in the Go-ABI functions that called the C code (the clean-ups of its frames have run)"); a call that passes the address of a frame object, or needs the large argument block (more than 3 words for the adapter), cannot be gated: it is a direct call and its callee is a boundary, so a raise that leaves it stops with "reached a boundary" (fail-stop, as before). The outbound adapters are now counted as chain code (the ranges table skips zero-length ranges, which made the whole table unusable before: raw-code templates report no code size, the size is now read from their bytes). *Chain to Go (the callback thunk, a C-ABI entry for a go_abi function, function pointers to go_abi functions, C callers):* not built; the link still refuses a C-ABI caller and an address of a go_abi function with the position. What it needs: a per-function C-ABI thunk that allocates a context on its own frame, calls a purego callback that runs the status body through `Code.Call`, and calls `__nyancc_raise` from its own C frame when the status is set (a raise must never be made from inside the Go callback: it would resume C frames over Go ones).
- **(d) May-unwind analysis and the entry wrapper.** `goABIMayUnwind` (raises, calls a function that may leave with a status, or calls through the gate) decides which calls are followed by a status check; `goABICtx` which functions take the context. A go_abi function that cannot unwind has no context and no check and keeps the one-word-result plain signature. The wrapper stops the program with a message if a status reaches the Go-visible entry; with phase one in the context this is a guard, not an expected path.

Go callers see no error word (conservative choice, user-level: whether a Go caller should receive an `error`-like second result is open; it needs nyanjit stage 3 and a decision). An exception that nothing catches stops the program with the existing message style.

### What moving the status to a second result word would change (nyanjit R3 stage 3)

The status is a word of the context block read and written in four places only: `statusLoad` and `statusBranch` (read it after a call), `goTryLanding`, `goTryLeave` and `go_raise_core` (clear and set it, in `library/unwind.c`), and the wrapper's `__nyancc_go_ctx_done`. With a second result word: (1) the body signature becomes `(params..., ctx) -> (value, status)`; `lowerIntFunctionBody` declares `b.Results(value, status)` and `ladder` root and every `Return` return `(value, status-from-ctx-or-0)`; (2) `goABICall` and `lowerGoABIWrapper` take two results from `Builder.Call` and `statusLoad` becomes the second result `Value` of the call (so `statusBranch` takes it as an argument); (3) the context keeps the handler stack, the in-flight record and the payload but not the status word, so `__nyancc_go_raise` returns the status instead of setting it and the gate returns it from `__nyancc_xcall` (a C function can return only one word: it would stay a context word there, or return the status and the value through the argument block); (4) `Code.Func` could expose a `(T, uintptr)` entry to Go callers. Nothing else (the ladder, landing, entries, phase one, the gate's try) depends on where the status lives.
