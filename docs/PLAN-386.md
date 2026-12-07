# Plan: full 386 support (survey and design, 2026-12-08)

## Status (2026-12-09, the JIT on GOARCH=386 delivered)

The compiler and the JIT run as a `GOARCH=386` Go process (Go 1.27.4): `CompileProgram`, `CompileFunction`, `Program.Call`, `RunMain`, typed Go entries, `go_abi` functions with Go call-outs (`extern "Go"`), VLA and `alloca`, `setjmp`, `getcontext` and `makecontext`, the unwind chain with `try`, `raise` and clean-ups, `long double` (x87), thread-local storage, hosted libc (stdio, string, math through libm, C11 threads, `exit`), large automatic frames. Nothing needed a new NyanJIT API or an edit of NyanJIT. Bao b19ac68 (linux/386) is in go.mod: `-emit-syso -target 386 -sysroot <i386 sysroot>` writes a `.syso` package with scalar entries (int, long long, float, double, pointers as `uintptr`, static state) that builds with `GOARCH=386 CGO_ENABLED=0` and runs under qemu-i386 (`TestEmitSysoPackage386`); record and variadic entries are refused (`not yet supported on 386`); Go assembly output (`-emit-go-asm`) is still amd64/arm64 only. The 386 test binaries (`GOARCH=386 CGO_ENABLED=0 go test -c`) run under qemu-i386 (QEMU 10 of the nyanjit scratch, sysroot from `scripts/i386-sysroot.sh`) and natively on vienne (below).

### What changed

* **The Builders' native values take the target's width (NyanJIT stage 3, 2026-12-09).** `Symbol`, `ParamNative`, `ConstNative(uint64)`, `StackData` addresses, `FrameAddress`, `ReturnAddress` and the checkpoint operands are width-neutral (`ir.NativeWidth`): 32 bits when the program is lowered for 386, 64 elsewhere, on any host. The lowering keeps its C values at the fixed word of the target and meets the native ones at a cast: `addressWord` narrows a native value (`CastUnsigned` to the word), `checkpointOperand` makes a word native (`CastNative`); address operands, atomics, call targets and call arguments take either form. `foldNativeCasts` (lower_word.go) rewrites the cast of a native symbol, stack address, frame address or return address into a fixed-width copy of its source after `Finish`, because NyanJIT lowers a same-width cast as a register copy (reproducer in the journal). Removed: `installWords386` (the retyping of checkpoint operands, frame and return addresses and symbols) and the width cases of `callSlot`, `loadNativeWord` and `storeNativeWord`. Syscall operands stay 64-bit values (`Syscall` takes only 64-bit operands).
* **JIT plumbing for 386** (`program.go`, `lower_outbound.go`, `lower_long_double386.go`, `native_binding.go`, `tls_*`): the outbound call adapter and the x87 helpers as foreign templates; the entry of a function that returns a record or a `long double` (`sretWrapper386`, `ldWrapper386`) bound in front of its body; a Go entry is not made for a record, long double or variadic function (a managed body has no frame address; such a function stays callable from C), `go_abi` calls between functions and to Go call-outs; native data and thread-local images with 4-byte addresses; the pthread-key TLS runtime with word cells and `Call` with 32-bit results; hosted libc, libm and `exit` through purego's fakecgo; C11 threads with the i386 `mtx_t`/`cnd_t` layouts; the unwind chain's code-range table keeps 64-bit words (`rword` in `library/unwind.c`).
* **Large frames**: `native_frame_linux_386.s` is the probing trampoline (the amd64 one's cdecl twin) and `frameEntry386` the entry that gives the body the address of the function's own incoming words (`framePacked`, in place of `FrameAddress`), so a function with more than the inline limit of automatic storage works (80 KB buffers, huge aggregates by value).
* **Fail-stops**: a 64-bit target in a 386 process on the JIT, Go assembly and `.syso` paths (`newHostableTarget`: the programs embed the process's layouts; `-c` and freestanding `-o` now emit for any target from a 386 process, `newObjectTarget`), Go assembly and the Go layout check (`newGoOutputTarget`), `raise`/`try` in `go_abi` functions (the 8-byte-word context of `library/unwind.c`), Go ABI calls with records, `CallWithRecords` and `CallVariadic`, complex arithmetic, atomic aggregates, `<fenv.h>` and the bundled math units that call it, the C23 printf/scanf fallbacks.
* **Front-end/library fixes found on the way**: `nullptr_t` took 8 bytes (`Target.withLayout` ignored `CNullptr`), `library/stdlib.c` typed `size_t` as `unsigned long`, `threads_library.go` compared with LP64 types, `hostedMainTemplates` built a 64-bit `argv` type, the freestanding VLA helper's `Syscall` operands, `testdata/unwind_safe/inconsistent.c` had no i386 `mprotect` number.

### Results

* vienne (native x86, WSL2, i386 glibc, `~/nyancc386jit`): the root package (630 tests, one process each: 456 pass, 173 skip, none fail) and `cmd/nyancc` (123: 57 pass, 65 skip); vienne amd64 (`scripts/remote-amd64-test.sh`): root and cmd PASS; arm64: `go test ./...` passes.
* 2026-12-09 (native values, NyanJIT stage 3): qemu-i386 root 630 and cmd 123, vienne native i386 root 630 and cmd 123, vienne amd64 root and cmd, arm64 `go test ./...`: all green.
* qemu-i386: the root package (632 tests, one process each): all pass or skip with a reason (`ilp32_host_test.go`, the `ilp32HostSkips` map; `skipOnILP32Host(t)` is the first line of each skipped test): LP64-only expectations, doubles through a 32-bit `uintptr`, the fail-stops above. `cmd/nyancc` (123 tests): all pass or skip. The differential fuzzers skip because their model and oracle are LP64 and the host gcc is the build machine's.
* arm64 and amd64 output: `scripts/object-identity.sh` on the two library files changed for 386 (`library/unwind.c`, `library/stdlib.c`): 596 outputs identical (the Go-assembly error text of `testdata/i386/context.c` names a different built-in per run, map order).

### Remaining

Go assembly for 386, `.syso` entries that take records or are variadic, `go_abi` raise/catch, records in Go ABI calls, `CallWithRecords`/`CallVariadic` (packed entries for the 386 convention: the adapter of `adapter386Code` and `layout386` have what is needed), complex, atomic aggregates, fenv, the C23 fallbacks, `TestSetjmpBuiltinBails` and `TestSignalSafetyRun` (not investigated), large frames in `abi.Go` managed bodies.

## Status (2026-12-08, first slice delivered)

The first slice of section 6 is implemented and verified: `nyancc -ffreestanding -nostdlib -target 386 -cc cc32 -o prog prog.c` links a static ELF32 executable that runs correctly under `qemu-i386` 8.2.2 on the arm64 host and natively on real x86 hardware (vienne, WSL2, kernel 6.6.87); `nyancc -c -ffreestanding -target 386` writes ELF32 REL objects (`EM_386`) that `readelf`, `x86_64-linux-gnu-objdump -d` and `ld -m elf_i386` accept and that link with gcc `-m32` objects in both directions. What the slice covers and rejects is in docs/IMPLEMENTATION_DEFINED.md ("386 (ILP32) code generation"); the tests are `cmd/nyancc/i386_linux_test.go` (differential programs in `testdata/i386/`, compared with the output of the same sources built by `gcc -m32 -O0 -msse2 -mfpmath=sse`), `object_elf_ilp32_test.go`, `freestanding_headers_test.go` and `arch_switch_audit_test.go`. The toolchain is installed without root by `scripts/i386-sysroot.sh` (cross cc32 and binutils from the amd64 cross packages, `libc6-dev-i386-cross`, `libc6-i386-cross`, `lib32gcc-13-dev-amd64-cross`).

### Per stage

| Stage | State |
| --- | --- |
| S0 tooling and baseline | Done. `scripts/i386-sysroot.sh`; the six test-compile errors fixed (build tags on `fuzz_replay_test.go`, `program_gnu_builtin_test.go` and `program_gnu_builtin_misc_test.go`, which need the JIT's libc symbols, `uintptr(1)<<62` spelled `^uintptr(0)>>2+1`, the 4 GiB mapping test tagged out of 32-bit builds). `GOARCH=386 go vet ./...` and `go test -c` of the root, `cmd/nyancc` and the front end pass **with the bao patch of stage 7 applied to a scratch copy** (`-modfile`): the module cache copy of bao still fails to build for 386 (below). |
| S1 headers and library C | Partly. `<stddef.h>`, `<stdint.h>`, `<limits.h>`, `<inttypes.h>` and every `size_t` typedef spell their types, limits, widths, `INTn_C` suffixes and `PRI`/`SCN` modifiers with `__NYANCC_*` macros derived from the `Target` (`headerMacros`, `internal/frontend/predefined_macros.go`); on the LP64 targets they expand to what the headers said before (objects byte-identical), and they match gcc `-m32` (`testdata/i386/headers.c`). Not done: the hosted structure layouts (`FILE`, `sigset_t`, `siginfo_t`, `ucontext_t` (a static assertion fails on 386), `mtx_t`, `struct tm`, ...), `jmp_buf`, `struct __nyancc_rec`, the per-architecture system call numbers and `Elf32_Phdr` in the library C, the `ULL` constant in `context.c`. `wchar_t` is `int` (glibc i386: `long`). |
| S2 word-width refactor | Partly, by the plan's fallback. The gate is removed for the ELF object emitters only (`newObjectTarget`; `newIntTarget` still rejects the JIT, Go assembly and `.syso`). New helpers in `lower_word.go` (`wordBits`, `wordConst`, `symbol`, `addressWord`, `callTarget`, `loadWord`, `storeWord`) are the identity on the LP64 targets. Converted: function and symbol addresses, stack addresses (`installStackAreas`), pointer arithmetic, record and object copies, the `__nyancc_syscall` stub, the memory helpers, bounds. Every two-way architecture choice was audited (below). Not converted: everything the slice rejects (unwind records, `jmp_buf`, VLA, atomics, TLS, `long double`). |
| S3 call ABI | Done for scalars, `long long`, `float`, `double`, records by value and as results (callee-pop), variadic callees and calls, narrow arguments, more than eight arguments; see the ABI section of docs/IMPLEMENTATION_DEFINED.md. Not done: `long double` and `_Complex` arguments and results, variadic functions that return a record. N2 (callee-pop in NyanJIT) was not needed. |
| S4 ELF32 writer, link | Done for `-c` and freestanding `-o`: ELFCLASS32, `EM_386`, `Elf32_Sym`/`Elf32_Rel`, `R_386_32` (immediates, data words, literal-pool and table addresses), `.note.GNU-stack`, freestanding `_start` (`int $0x80`, `exit_group`), driver (`-m32 -no-pie`, `EM_386` in `executableObjectInfo`). Not done: TLS (the accessor and the freestanding thread pointer), hosted linking, `R_386_PC32`/`PLT32` (not needed: calls go through absolute slots). |
| S5, S6, S7 | Not started (setjmp and contexts, JIT on GOARCH=386, Go assembly and `.syso`). |
| S8 tests | The 386 programs, the cross-ABI matrix, the header comparison and the audit exist; the existing suite is unchanged. The fuzzers do not know 386. |

### New findings

* **Signed compares at the Builder's native width.** `Builder.Compare` sign-extends a narrower signed operand to 64 bits (`builder/predicate.go:59`), so on a 386 target built from a 64-bit host every signed `int` comparison is a 64-bit register-pair comparison: correct, about four instructions more. Together with the `Symbol` pairs this is the cost of the fallback; N1 removes both. It blocked nothing.
* **A 32-bit address works through the Builder** (`normalizeAddress` widens it in `LoadBits`/`StoreBits`), so the pointer fallback is not "zero-extended 64-bit pointers" as the plan proposed: C pointers, addresses, symbols and stack addresses are 32-bit values in the IR, and only three places widen: call targets, `Atomic*` (rejected), and `Syscall` arguments. `OpStackAddress` and `OpFrameAddress` need 32-bit width on 386 targets (the lowering rejects 64), so `installStackAreas` and `installWords386` retype the placeholders the Builder creates at 64 bits (a `CastUnsigned` to the same width that follows is accepted as an identity). `Symbol` stays 64-bit in the Builder; a 32-bit one is a `mov r32, imm32` and a 64-bit one a `Reloc386WideImmediate` pair, both handled by the writer.
* **The canonical frame address is the first stack argument on 386.** `OpFrameAddress` at 32 bits gives `ESP + 4` at entry, which is where a function that cannot declare its words (variadic, records by value, more than eight arguments) reads them. Variadic definitions need no register save area. N1 as asked ("`FrameAddress()` on a 64-bit Builder is `ErrBackendLimit`") is worked around by the same retyping.
* **The callee-pop of the hidden result pointer cannot be left to NyanJIT.** A generated entry copies the function's words, calls the body and returns with `ret $4`; the call side uses one adapter (`adapter386Code`, 38 bytes) that pushes an image of the words and restores `ESP` from `EBP`, so no per-call callee-pop (N2) is needed. A gcc caller compiled with `-O1` (no frame pointer) notices a missing `ret $4` at once (`TestI386CrossABI` loops 200,000 record returns).
* **`ld -m elf_i386` and RELA** (E2): not run; the writer emits REL, which `ld` accepts (all links here use it).
* **qemu-i386 8.2.2 is sufficient** (E6, for these programs): all differential and cross-ABI programs (`int $0x80` system calls, `rep movsd`, SSE2 arithmetic, `fldl` returns) run; nothing needed QEMU 10. Hosted (glibc) programs run with `QEMU_LD_PREFIX` set to the sysroot from the script (`gcc32 ... && qemu-i386 ./a.out` prints `hi 4 4` for `sizeof(long)` and `sizeof(time_t)`: **`time_t` is 4 bytes in glibc 2.39's i386 headers**, decision D4).
* **IA32 on vienne** (E5): works; the WSL2 kernel executes static and glibc 32-bit ELF directly (`uname -a`: 6.6.87.2-microsoft-standard-WSL2). The 30 test executables (the nyancc and the gcc build of each of ten programs, the eight cross-ABI combinations, the first demonstration program and the argument test) gave the recorded output on real hardware.
* **Reloc386Literal is not produced by nyancc yet.** Float constants and switch tables do not use NyanJIT's literal pool or jump tables in external code (constants are built in registers, switches are compare chains), so the code-base relocation path of the writer is covered by a unit test (`TestELF386Relocations`) rather than by a program; N3 is not needed until nyancc uses `FSin` or `OpJumpTable`.
* **i386 glibc structure sizes** (E1, partly): `sizeof(time_t)` 4. The rest (`FILE`, `sigset_t`, `ucontext_t`, ...) are still to be measured with `gcc32` and the `-isystem` sysroot headers when S1 continues.
* **`-fsyntax-only` and 386**: it now runs the lowering, so it reports `not yet supported on 386:` for what the code generator rejects, as it does for the other targets' limits.
* **nyanjit needs**: N1 (target pointer width in the Builder) is not blocking and would remove the 64-bit compare and symbol pairs; N2 was worked around by the adapter and the entry; N3, N4 untouched; N5: confirmed by use (non-PIC `mov r32, imm32` with `Reloc386Immediate` works in `ContextExternal` code, which is what the linker relocates). The bao 386 build errors need the patch of stage 7 in the user's module: the four sites are `linuxelf/translate.go:750` (`n == int(^uint32(0))` becomes `uint64(n) == 0xffffffff`), `symedit/archive.go:271` and `:342` (`uint64(size) > 0xffffffff`, `uint64(offset) > 0xffffffff`) and `translate/dylibunwind.go:296` (`uint64(n) == 0xffffffff || uint64(off)+4+uint64(n) > uint64(len(b))`).

### Audit of two-way architecture choices

`TestArchitectureChoices` parses the root package and lists every `if` on `arch == "amd64"|"arm64"` and every `switch` without a 386 arm or an error default: 36 functions. Each is in `archChoiceTriage` with the reason 386 cannot reach it (it takes the 386 path first, is rejected earlier, or its output is not generated for 386); a new choice fails the test until it is triaged. The silent fall-through hazards that were reachable and were fixed: `scalarCallABI`, `newELFObject`, `addPointer`, `addTLSAccessor`, `objectAddress` (TLS), `beginFenvRound` (amd64 constants), `longDoubleRuntime`, the va_arg path, the freestanding entry and TLS helpers, the library selection (allow-list in `linkObjectUnits`).

### Remaining risks

Silent wrong code is possible where the lowering still uses native-width idioms that the audit cannot see (`ConstNative`, `Load64` in code the slice does not reach: unwind records, `jmp_buf`, VLA, TLS accessors, Go ABI, `long double`); each is behind an explicit rejection, and `check386Function` and `reject386Types` are the gates to extend when a stage lifts one. Library units other than the string functions are rejected rather than compiled, because their LP64 assumptions are unreviewed (`library/c23_scanf_core.c` and `c23_wscanf_core.c` do not even parse on 386: "expected a type specifier"). The comparison is with gcc at `-O0` for values and `-O1` for the caller of the cross-ABI test, so ABI details gcc's own callers never exercise (more than 64 bytes of `alignas`, a `__attribute__((regparm))` callee, `fastcall`) are untested.

### Recommended next slice

S5/S2 steps 4 and 5 for the pieces the examples most need, in this order: (1) hosted linking and the glibc structure layouts (S1 rest, E1), so a program can `printf` through libc: `time_t`, `FILE`, `sigset_t`, `struct tm`, `errno`, and `-no-pie` hosted `-o`; (2) `long double` through x87 helpers (S3 rest; the 12-byte layout is already modelled); (3) TLS (`R_386_TLS_LE`/`IE` for executables, `set_thread_area`, `Elf32_Phdr`); (4) setjmp/longjmp and the unwind chain; (5) NyanJIT N1, then the JIT on GOARCH=386 (S6). N1 first if run time of 386 output matters.


## Status (2026-12-08, hosted slice delivered)

`nyancc -target 386 [-isystem DIR] -cc gcc32 -o prog prog.c` (hosted, dynamically linked, `-no-pie`, glibc i386 `crt1.o`/`libc`) and `nyancc -c -target 386` of hosted translation units work. Verified under qemu-i386 8.2.2 (arm64 host, sysroot of `scripts/i386-sysroot.sh`) and natively on vienne (WSL2 Ubuntu 24.04 with gcc-multilib): seven differential programs (`testdata/i386/hosted/{stdio,stdlib,math,time,signal,varargs,atomics}.c`: formatted output of int, long long, double, strings, `snprintf`, `sscanf`, files, `qsort` and `bsearch` with nyancc comparators called by glibc, `strtol` family including `0b` and 32-bit range, `strtod`, `getenv`, `atexit` order and unflushed stdout at exit, argv, exit status, libm through the i386 `st(0)` result convention, `time_t` of 32 bits with `strftime`, `mktime`, `gmtime_r`, `signal`/`raise`/`sigaction`/`sigprocmask`, `vsnprintf` and `vprintf` forwarding a nyancc `va_list`, wide printf, lock-free atomics of 8 to 64 bits) print the same bytes and exit with the same status as the same sources built by `gcc -m32 -O0 -msse2 -mfpmath=sse`; the cross-ABI test links nyancc and gcc objects in all four combinations (structures by value, `long long`, `double`, variadics, a glibc `qsort` calling back into nyancc and a nyancc function called back by gcc code).

### What changed

* **glibc i386 layouts** (`testdata/i386/layout.def`, `layout_glibc.def`, `layout_gen.c`; test `TestI386HostedLayout`): 50 types and 45 members of the bundled headers (`FILE` 148, `fpos_t` 12, `sigset_t` 128, `siginfo_t` 128, `struct sigaction` 140, `struct tm` 44, `struct timespec` 8, `struct lconv` 56, `fenv_t` 28, `stack_t` 12, `mcontext_t` 88, `ucontext_t` 364, `jmp_buf` 156, `mtx_t` 24, `cnd_t` 48, `mbstate_t` 8, `div_t`/`ldiv_t`/`lldiv_t`, `time_t`/`clock_t`/`off_t`/`ssize_t`/`pid_t` 4 and the rest) and 38 types and 17 members that only glibc's own headers declare (`struct stat` 88, `struct stat64` 96, `struct dirent`, `struct timeval`, `pthread_*_t`, `struct termios`, `struct sockaddr_in`, ...) are compared with what `gcc -m32` prints for glibc's headers. The ucontext, signal, stdio, threads and fenv headers got ILP32 arms (`__ILP32__`), `jmp_buf` has glibc's size (the contents stay unimplemented).
* **`wchar_t` is `long` on 386** (settled by experiment: `gcc -m32 -dM -E` gives `__WCHAR_TYPE__ long int`; the first slice's note that it is `int` here was the implementation, not gcc). `Target.WCharLong` (internal/frontend) and the header macro `__NYANCC_WCHAR_LONG__`; `L'a'`, `L"..."` and `WCHAR_MAX` follow. `max_align_t` stays the 16-byte record of every target: gcc `-m32` gives 48 bytes (`long long`, `long double`, `__float128`) with alignment 16; only the alignment is compared.
* **Hosted link**: no driver change was needed beyond what the first slice had (`-m32 -no-pie`, `-Wl,--eh-frame-hdr`, `-pthread -lm`): the `$slot$name` pointer slots with `R_386_32` against libc names link as they are, data symbols (`stdout`, `stderr`) resolve through COPY relocations created by `ld`, `errno` through `__errno_location`. Calls reach libc through the slots, so the object has no `R_386_PLT32`/`PC32`; `.rel.eh_frame` has `R_386_PC32`.
* **Bundled library units for 386** (`hosted386Libraries` in `object_library.go`): `c23_printf`, `c23_scanf`, `c23_wscanf`, `c23_strto` (made ILP32-correct: the saturation limit is the type's, behind `__ILP32__` so the LP64 build is textually unchanged), `time`, `stdlib`, `stdbit`, `memalignment`, `memset_explicit`, `stdatomic`, `signal_state` (i386 system call numbers, an 8-byte signal set), plus the string functions. Not compiled for 386: `signal` (the run-time async-signal-safety guard of `library/signal.c` needs thread-local storage: on 386 `signal` and `sigaction` are glibc's, the compile-time handler check still runs), `unwind*`, `setjmp`, `context`, `c23_uchar` (TLS), `complex` (complex arguments), the math units (glibc's libm is used, as on every target for functions without a bundled unit), `exit`, `fromfp`.
* **Atomics on 386** (lowering): loads, stores, exchange, compare-exchange, fetch-ops, compound assignment, flags and fences of lock-free objects of 8, 16, 32 and 64 bits (the 64-bit ones through NyanJIT's `CMPXCHG8B` loops). The `Atomic*` operations take the word address as it is (stage 3 of NyanJIT accepts 32-, 64-bit and native addresses); pointer `fetch_add` scales by the element size (gcc's stdatomic.h adds bytes: the differential test does not compare it). Atomic aggregates (the `__atomic_*` runtime library) are rejected.

### Experiments and answers

* `sizeof(wchar_t)` 4, type `long`; `max_align_t` 48 bytes at alignment 16 under gcc 13 `-m32` (nyancc: 16 and 16); `fenv_t` is 28 bytes on i386 (no `__mxcsr`), not 32; `mtx_t` 24; glibc's i386 `stat` is the 88-byte one (`stat64` 96 is used only with `_FILE_OFFSET_BITS=64`); `time_t` 4.
* A user unit that includes glibc's i386 headers (`-isystem sysroot/include`: glibc's `stdio.h` then wins over the bundled one) links with the bundled library units only if `struct _IO_FILE` is the same type: `__pad5` is `size_t` (unsigned int on i386), `_offset` is `long long`.
* Argument evaluation order differs between gcc (right to left) and nyancc; the differential programs never print two operands that depend on each other in one call.
* `QEMU_LD_PREFIX` must name the sysroot's `usr/i686-linux-gnu` for dynamic executables (the test sets it).

### Facts for the next slice (long double and TLS; not implemented here)

`long double` (checked with `gcc32 -S`): x87 80-bit, 12 bytes at alignment 4 (`sizeof` 12, record member alignment 4); an argument is three stack words pushed high word first (`pushl 52(%esp)` three times), and so is a variadic one (`printf("%Lf", x)` takes 12 bytes); a result is returned in `st(0)`; conversion to int uses `fnstcw`/`fldcw` round-toward-zero around `fistpl`. glibc's `printf` family reads it with `va_arg(ap, long double)`, so `%Lf`/`%Lg` need no helper on the nyancc side beyond passing the 12 bytes. NyanJIT has no long double: the amd64 `c:x87:*` byte-literal helpers (`long_double_runtime.go`) are the model; on 386 they can use the same x87 opcodes with 32-bit addressing, and the frame-table row of a hand function is `handFrame("386", ...)` as for `adapter386Code`.
TLS (checked with `gcc32 -O1 -fno-pic -S`): a non-PIC executable reads `__thread int tv` as `movl %gs:0, %eax; addl $tv@ntpoff, %eax`, a `R_386_TLS_LE` (type 17) relocation at the `add` immediate against the TLS symbol (`R_386_TLS_LE_32`, 34, is the positive-offset variant). `%gs:0` holds the thread pointer, which glibc sets for the main thread before `main` (no `set_thread_area` is needed in a hosted program; a freestanding one has no thread pointer at all and needs `set_thread_area` and its own TLS block). `__tls_get_addr` (and `R_386_TLS_GD`, which needs the GOT register) is not needed for an executable. An accessor like the amd64 and arm64 `$tls$name` functions is `65 a1 00 00 00 00` (mov eax, gs:0), `05 imm32` (add eax, imm with the reloc), `c3`, called through its pointer slot; `objectAddress` already routes thread-local objects through `$slot$` accessors. The pieces to change: `elfObject.addTLSAccessor` (386 arm), the `unsupported386("thread-local storage")` in `objectAddress`, `.tdata`/`.tbss` and `STT_TLS` symbols for ELF32 (the sections exist), `freestanding_tls.c` (`Elf64_Phdr`), the TLS-using library units (`signal.c`, `unwind*.c`, `c23_uchar.c`), then `bindSignalLibrary` can apply to 386.

### Reusable helpers for the next agent

`scripts/i386-sysroot.sh` (the `ccbin/gcc32` hosted `-m32` wrapper with the sysroot, `cc32`, `ld32`, `readelf32`, `objdump32`, `nm32`; `--env` exports `QEMU_LD_PREFIX`); `cmd/nyancc/i386_hosted_linux_test.go` (`i386HostedTools`: hosted gcc, sysroot include, `QEMU_LD_PREFIX`, native fallback; `nyancc`, `gccBuild`, `run32`; the layout differential generator that turns the oracle's output into per-line static assertions), `cmd/nyancc/i386_linux_test.go` (`i386Tools`, `execute`, the freestanding helpers), `testdata/i386/hosted/*.c`, `testdata/i386/layout*.{c,h,def}`. A one-off loop for a new program: build with `nyancc -target 386 -cc gcc32 -o x x.c`, the oracle with `gcc32 -std=gnu2x -w -O0 -msse2 -mfpmath=sse -fno-pic -no-pie -o y x.c -lm`, run both with `qemu-i386` and `QEMU_LD_PREFIX` set, compare.

### Remaining risks and recommendation

Not yet supported on 386 (explicit `not yet supported on 386:` errors, tests in `TestI386HostedRejections`): `long double`, complex, thread-local storage, VLA and alloca, setjmp and contexts, the unwind chain (`try`, `[[nyancc::unwind]]`, the bundled unwind-safe `qsort`), cleanup and defer, `go_abi`, atomic aggregates, the JIT, Go assembly and `.syso`. Risks: the 64-bit compare and symbol pairs of the fallback (N1) cost code quality, not correctness; the signal run-time guard is absent on 386 (documented); `threads.h` types have the right layout but no thread program ran (`thrd_create` links against glibc but is untested); hosted programs with glibc-only headers need `-isystem` of the i386 headers (nyancc has no default include path on any target). Recommended next: long double (x87) and TLS together (they share the hand-written-code and relocation machinery), then setjmp/unwind (S5), then N1.

## Status (2026-12-08, long double and thread-local slice delivered)

`long double` (x87, 12 bytes at alignment 4) and `_Thread_local` work on 386, hosted and freestanding; details in docs/IMPLEMENTATION_DEFINED.md "386 (ILP32) code generation".

### What changed

* **long double**: `lower_long_double386.go` (x87 helpers `c:x87:386:...` as byte-literal cdecl functions with call frame tables through `hand386`; the call side `callLongDouble386`; `ldWrapper386`, the entry of a function that returns a long double: it gives the body a hidden result pointer plus a pointer to its own argument words and loads `st(0)`); `adapter386Code(x87 bool)` stores `st(0)` for calls that return one; `layout386`/`layout386Body` (argument layout, `x87` flag); constants (12 bytes), negation, comparison (the integer compare of amd64 with a 16-bit high word) and `zeroPredicate` adapted to the 12-byte value; static data initialisation (`internal/frontend/constant_address.go` wrote 16 bytes: the storage size now). The amd64 x87 helpers got `.eh_frame` tables (`longDoubleAMD64Frame`); the amd64 and arm64 code is otherwise byte-identical (`scripts/object-identity.sh`: 206 outputs identical, 14 amd64 outputs differ in `.eh_frame` and `.rela.eh_frame` only, arm64 none).
* **TLS**: `addTLSAccessor` 386 arm (`65 a1 00000000; 05 imm32 (R_386_TLS_LE); c3`), `objectAddress` calls the accessor through its slot; `freestanding_tls.c` has an ELF32 `Phdr` and variant II for 386; the 386 startup entry calls `__nyancc_freestanding_tls_init` first (`exit_group(127)` on failure); `freestandingTLSHelpers386` (`mmap2` and `set_thread_area` as machine code with call frame tables); `signal.c` and `c23_uchar.c` allowed on 386 and `bindSignalLibrary` applies (hosted). The ASU instrumentation (`signal_runtime.go`) built LP64 pointer and `unsigned long` types and 8-byte table offsets: it now uses the target's (a real bug on 386, found by the guard test: a pointer argument was 64 bits).

### Results

* Hosted differential against `gcc -m32 -O0 -msse2 -mfpmath=sse` (qemu-i386 and vienne natively): `longdouble` (116 lines, `%La` and `%.20Lg`), `longdouble_rand` (6000 random operands, checksums of + - * / negation, comparisons, conversions to and from float, double and every integer type), `tls` (four pthreads), cross-ABI `ldcross` and `tlscross` (all four gcc/nyancc combinations), freestanding `longdouble` (2348 lines) and `tls` (known values; gcc has no startup for it). New non-differential tests: `TestI386FreestandingTLS`, `TestI386HostedSignalGuard`, `TestI386HostedUchar`.
* Facts: gcc folds `(long double)(double)(long long)x` to `(long double)x` at -O0 (nyancc rounds through double, as C says); glibc's `isnan` and `isinf` on long double return raw values (65535), only the truth value is comparable.

### Remaining

VLA/alloca, setjmp/contexts/unwind chain, the JIT, Go assembly and `.syso`, N1; complex types (including `_Complex long double`), atomic long double, FENV_ACCESS; dynamic TLS models. Recommended next: VLA/alloca, then setjmp and the unwind chain (S5: `unwind*.c` and `setjmp.c` carry LP64 assumptions and thread-local state that now has a runtime), then N1 and the JIT.

## Status (2026-12-08, VLA, alloca, setjmp, contexts and the unwind chain delivered)

Everything in the title works on 386, hosted and freestanding, and nothing needed a new NyanJIT primitive. Verified under qemu-i386 8.2.2 on the arm64 host and natively on vienne (WSL2, kernel 6.6.87, `~/nyancc386v`): the VLA, `alloca`, `setjmp`, context and unwind programs of `testdata/i386/` print the bytes that the oracle prints (gcc `-m32` for VLA, `alloca`, `setjmp` and contexts; nyancc's own amd64 or arm64 build for the unwind chain, which gcc does not have). Tests: `cmd/nyancc/i386_vla_linux_test.go` (`TestI386VLADifferential` freestanding and hosted, `TestI386VLAMixed`, `TestI386VLAAllocatorCounts`, `TestI386VLAFailStop`, `TestI386VLAObjectSymbols`), `i386_jump_linux_test.go` (`TestI386SetjmpDifferential`, `TestI386SetjmpHosted`, `TestI386ContextDifferential`, `TestI386ContextHosted`, `TestI386UnwindDifferential`), the cross-ABI program `hosted/vlacross_*.c` in `TestI386HostedCrossABI`, and `unwind_i386_linux_test.go` in the root package, which runs the existing case tables of the unwind chain, `-funwind-longjmp` and the contexts (77 programs, hosted, linked against the i386 glibc: 70 run, 7 are skipped with a reason in `i386Skips` or because they run in the JIT's child process) on 386.

### The checkpoint-primitive experiment (part B was feasible)

`zz_checkpoint386_experiment_test.go` was a Go program that builds `Checkpoint`, `Resume`, `CheckpointStart`, `FrameAddress` and `ReturnAddress` with a 64-bit-host Builder and lowers them for `compile.TargetSpec{Architecture: "386"}` in `ContextExternal` (deleted after the run; the whole of it was a `nyanjit.NewBuilder()`, `ParamBits(64)` operands and `compile.Lower`). Results: `Checkpoint`, `Resume` and `CheckpointStart` with 64-bit operands lower without error (NyanJIT docs/ir.md, 4.9: "a 64-bit operand built by a 64-bit emitting process for 386 counts by its low 32 bits"; the Builder itself rejects 32-bit operands: `Checkpoint: operand value 0 has width 32 (want native width): nyanjit: invalid function`). `FrameAddress` and `ReturnAddress` fail exactly as the first slice found, `OpFrameAddress at value 2 has 64 bits on 386: nyanjit: function exceeds backend limits` (and the same text with `OpReturnAddress`); the retyping of `installWords386` fixes both (it now also takes `OpReturnAddress`), and the value is narrowed with `addressWord` right where it is made, because a call that takes it records the argument width at the call (`lower longjmp: instruction 14 (OpCallC): Signature argument 3 (kind 0, 64 bits) does not describe a 32-bit argument: ir: invalid program` before that). So N1 is not needed for any of this; it would only remove the casts (`nativeAddress`) around the checkpoint operands.

### What changed

* **VLA and `alloca`** (`lower_vla.go`, `object_vla.go`): the code is written in the word helpers of `lower_word.go` (`loadWord`, `storeWord`, `wordConst`, `callTarget`), identical on the LP64 targets (`scripts/object-identity.sh`: 596 outputs, every one byte-identical with `-fno-asynchronous-unwind-tables`). The block header is two words (8 bytes on 386). The freestanding helper `c:vla:posix_memalign` is built with word parameters and calls `mmap2` (192) and `munmap` (91); the `ebp` argument of `mmap2` and the sign-extended `-errno` result work through the Builder's `Syscall`. A function with a VLA or an `alloca` block and a call registers an unwind record on 386, as on the other targets, so a `raise` or `-funwind-longjmp` frees its blocks.
* **The unwind chain** (`lower_unwind.go`, `internal/frontend/unwind_scope.go`): `recordLayout` gives the offsets of `struct __nyancc_rec` and `struct __nyancc_try` (the 64-bit offsets halved); the helper declarations of `planUnwind` use `unsigned long` instead of `size_t` (they are the same type on LP64, not on ILP32, where the library defines `unsigned long` and the declarations conflicted at link time).
* **Library C** (`setjmp.c`, `context.c`, `unwind.c`, `headers/setjmp.h`, `headers/ucontext.h`): the i386 system call numbers, a 32-bit magic, the word type `jword` of the chain state, 8-byte kernel masks in `unsigned long long`, the `AT_RANDOM` guard of an i386 jump buffer, the 4-byte alignment of records and try frames, a saturating `hi + SPAN / 16` (a 32-bit stack can end within 64 MiB of the top of the address space: **found only natively on vienne**, qemu's guest stack is at 0x40800000), and `NYANCC_I386_FREESTANDING` (plain objects instead of thread-local ones). Every LP64 edit is behind `#ifdef __ILP32__` so that the 64-bit builds keep their code.
* **Library selection** (`object_library.go`): `setjmp.c`, `unwind.c`, `unwind_thread_stub.c`, `context.c`, `signal_state.c` for freestanding images (`freestanding386Libraries`) and `setjmp.c`, `unwind.c`, `unwind_thread.c`, `unwind_thread_stub.c`, `unwind_safe.c`, `context.c` for hosted ones.

### What is verified

VLA of every size on both sides of the 256-byte frame buffer, `long long` and `double` elements, 2-D and 3-D arrays, VLA parameters, `sizeof` and `typeof` of a VLA, a pointer to a VLA, VLA in loops with `break`, `continue`, `goto` and `return`, recursion, `alloca` of 0 to 3 MB, `__builtin_alloca_with_align` up to 1024, structure and `double` VLAs, a variadic function with a VLA, a function that returns a record and uses a VLA, a 12 KB array beside a VLA, a VLA beside a function that is called from gcc code (cross-ABI) and calls back; the counts of allocator calls (small blocks never reach it, every other block is freed on every exit including `goto` and `return` out of a scope); fail-stop messages; `setjmp` returning values, `longjmp` across 30 frames, 50,000 jumps in a loop, a jump out of a VLA scope, nested buffers, `sigsetjmp` masks (hosted), libc's `longjmp` on a nyancc buffer (interposition), nyancc's `longjmp` out of glibc's `qsort`, a stale buffer, a glibc buffer, a junk buffer; `getcontext`/`setcontext` loops, `makecontext` with six arguments, coroutine ping-pong, a context that recurses and switches from deep frames, floating-point state across switches, signal masks, a finished context, a small stack, a jump across contexts, a context that nyancc did not fill in, threads (hosted); `try`, `catch`, `raise`, `reraise`, nested try, `break` and `continue` in a try, cleanups in several frames with a VLA and an `alloca` block, `defer`, the bundled unwind-safe `qsort` with a raising comparator; all the cases of `unwindCases`, `longjmpCases` and `contextCases` (77, 70 run) except those that depend on `long` being 64 bits or that run in the JIT (`i386Skips`).

### Remaining risks and nyanjit needs

* The 386 backend limits the stack areas of one frame to 16 KiB ("386 spill storage needs N words (stack areas), limit 4096"). A function with a 12 KB buffer and a VLA works; two 16 KB context stacks as locals do not (the `threads-run-their-own-coroutines` case is skipped for this). A request for NyanJIT: probed large frames for 386 stack areas, as for the other targets (docs/frame-tables.md, stack probes).
* The resume key and the magic are 32 bits (the word); a program that can write a `jmp_buf` guesses with probability 2^-32. Documented as a limit, not hidden.
* A freestanding image has one thread of control: threads made with raw `clone` are not supported (as on the 64-bit targets).
* The signal handler guard (`library/signal.c`) is not part of freestanding images on any target.

### Recommended next slice

N1 (target pointer width in the Builder) for code quality; the JIT on GOARCH=386 (S6), which can now use the same lowering for VLA, `alloca`, jumps and the unwind chain (the JIT's `unwind.c` variant is `NYANCC_RANGES_TABLE`, with 64-bit magic constants `0x6a616f72616e6765UL` that need the same ILP32 treatment); Go assembly and `.syso` (S7).

Status of the survey below: written before the first slice; the "Status" section above says what has been implemented since. Every claim has a
file and line (nyancc paths are relative to the repository, nyanjit paths are
under `../nyanjit`), or is marked **UNVERIFIED** with the experiment that would
settle it. Experiments I ran during the survey are marked **[ran]**; their
scratch programs are under the session scratchpad and are not in the tree.

Scope (from the request): ELF32 relocatable objects (`-c -target 386`), linked
executables (`-o`, hosted and `-ffreestanding -nostdlib`), the JIT on GOARCH=386
hosts (`CompileProgram`), Go assembly (`-emit-go-asm`) and `.syso`.

## 0. Summary

* The front end is already 386-aware: `frontend.TargetFor("386")` models ILP32
  (`internal/frontend/target.go:160-176`), the predefined macros derive from the
  data (`predefined_macros.go:45-140`), and the layout is hand-checked
  (`target_model_test.go:54-118`). It was never compared with gcc `-m32`
  because the host had no multilib (journal 2026-12-08). **[ran]** it can be
  now: see section 2.
* Code generation is rejected in one place (`lowering.go:78-80`), but behind it
  the root package assumes a 64-bit word in about 420 places (section 1), and
  every architecture switch is a two-way `amd64`/`arm64` choice, many with an
  `else` that would silently treat 386 as arm64 (section 1.7).
* The "LP64 integer constants compared with `==`" problem is much smaller than
  feared: the root package names `frontend.TargetLong`/`TargetULong`/
  `TargetLongLong` in 9 non-test lines of 6 files (section 1.2). The real
  blast radius is the pointer-width idioms (`Load64`, `ConstBits(64, ...)`,
  `ConstNative`, hand-computed 8-byte offsets) and the per-architecture
  machine-code helpers.
* nyanjit's 386 backend is much further along than the README suggests: **[ran]**
  64-bit multiply, divide, `MulHigh`, variable 64-bit shifts, u64<->f64
  conversions, 64-bit atomics, C calls with double arguments and results all
  lower and encode for `-target 386` from an arm64 host (section 2). What it
  cannot do from a 64-bit host is take 32-bit pointers in the Builder, and
  that is the first blocker (request N1).
* `GOARCH=386 go build ./...` fails only inside the bao module (3 packages,
  4 sites); with those patched in a scratch copy **[ran]** the whole nyancc tree
  builds, and the root test package fails to compile at 6 lines of tests
  (section 5.1). The fix for bao is given exactly in section 4, stage 7.
* The tool chain to verify every stage on this arm64 host already exists
  **[ran]**: the amd64 cross gcc installed by `scripts/amd64-sysroot.sh`
  (`~/.cache/nyancc-amd64`, gcc 13.3 and binutils 2.42) compiles `-m32`,
  disassembles i386, and `ld -m elf_i386` links static executables that
  `/usr/bin/qemu-i386` runs (a hand-made `_start` exited with 42). Hosted
  linking needs the i386 libc development files, which Ubuntu ports ship as
  arm64 packages `libc6-dev-i386-cross` and `libc6-i386-cross`
  (`apt-cache policy` shows 2.39-0ubuntu8cross1 candidates).

Recommended order: S0 tooling, S1 headers and library C, S2 word-width
refactor (needs N1), S4 ELF32 writer and freestanding link (the first slice,
section 6), S3 call ABI, S5 setjmp/unwind/signals, S6 JIT, S7 Go assembly and
syso, S8 tests throughout. Total estimate: 24 to 33 agent-rounds (section 4).

## 1. Inventory

Counts are from `grep` over the non-test `*.go` of the root package (the 480
`.go` files of the root, 359 of them `_test.go`) unless stated.

### 1.1 Generation is rejected at one gate

* `lowering.go:78-80` `newIntTarget` returns "386 is unsupported by the LP64 C
  integer model" for `386` and for an empty architecture on a 386 host. It is
  called by every emitter (`object.go:84`, `go_assembly.go:70`, `syso.go`,
  `program.go`).
* `lowering_test.go:75` asserts the rejection; it must flip.
* `object_elf.go:77-86` `newELFObject`: only `amd64` and `arm64`.
* `go_assembly.go:74-75`: "supports amd64 and arm64 only".
* `fenv_library.go:11`: `arch != "amd64" && arch != "arm64"` returns early.
* Note: the front end models six architectures, but the whole code generator
  (objects, Go asm, hosted/freestanding glue, library) is two-architecture.
  386 would be the third generated architecture, and riscv64/loong64/ppc64le
  stay out of scope.

### 1.2 Integer-model constants (the "100 files" hypothesis)

Measured, and smaller than assumed:

| Name | root non-test | root test | `internal/frontend` non-test |
| --- | --- | --- | --- |
| `TargetLong` | 6 lines, 5 files | 4 lines, 3 files | 4 lines |
| `TargetULong` | 5 lines, 4 files | 1 line | 2 lines |
| `TargetLongLong` | 1 line | 0 | 3 lines |
| `TargetIntType` | 18 lines, 8 files | 14 lines | pervasive, correct on both models (int is 4 bytes on 386) |
| `TargetUInt` | 8 lines, 4 files | 3 lines | |

Root sites that must become target-relative (all of them have a `Target`
method that returns the identical value on the six LP64 targets, because
`withLayout` is a no-op there: `internal/frontend/target_types.go:7-21`):

* `lower_long_double.go:96,98` (cast helper type), `lower_atomic.go:149`,
  `lowering.go:1071` (pointer index conversion to `TargetLong`: must become
  `PtrdiffType()`), `lower_storage.go:125`,
  `signal_runtime.go:140,148,293`, `threads_library.go:20,59,62,68`
  (`mtx_t`, `cnd_t`, `timespec` built from `TargetLong`/`TargetLongLong`).
* Frontend: `predefined_macros.go:25-27` (suffix chosen from `Rank`),
  `pointer_expr.go:65`, `integer_spike.go:11-15` (the package-level LP64
  values, kept as the LP64 base for `withLayout`).

Mechanism for S2: replace each with `frontend.TargetFor(arch).Long()` etc.
(already exist: `target_types.go:61-92`); on LP64 the value is bit-identical,
so struct `==` on `CType` keeps working, and the six existing targets change by
zero bytes. The `==` hazards that remain are comparisons between a type built
by the parser and one built from the package-level constant, e.g.
`pointer_expr.go:65` (`base == TargetUInt`), which are fine because `int` has
the same width in both models; a repo-wide `grep -n '== frontend.Target'`
pass is part of S2's definition of done.

### 1.3 Word-width idioms in the root package (the real blast radius)

`intLowerer` carries only `architecture string` (`lowering.go:532-536`), no
`Target`, no word size. Everything below assumes the 64-bit word:

| Idiom | Non-test lines (files) | Notes |
| --- | --- | --- |
| `b.Load64` / `b.Store64` used as "load a pointer / word" | 161 | e.g. `lower_storage.go:244`, `lower_unwind.go:117-197`, `go_abi_unwind.go:72-222`, `object_vla.go:110-125`, `lower_frame_storage.go:62-63`, `go_assembly_aligned.go:58-124` |
| `b.ConstNative(...)` (the width of the **emitting** process, so wrong when cross-compiling) | 129 (26 files) | lowering 55, emitters 53, `tls_runtime*.go` 20 |
| `b.ConstBits(64, ...)` | 34 | `lower_storage.go:136,151,199,563` (sizes, counts, alignment masks), `object_vla.go:103-105` (`mmap` failure `^4094`) |
| `ir.Instruction{Bits: 64}` / `ir.Scalar(64)` | 11 (6 files) | `lower_storage.go:222-223` hard-codes `OpStackAddress` at 64 |
| hand-computed 8-byte field offsets (`+ 8`, `16+8*i`, `offsetAddress(x, 8)`) | 89 (29 files) | `go_abi_unwind.go:218-220` (`goTryTags+8*i`), `object_vla.go:111,125`, `lower_unwind.go:191` (`UnwindRecordState + 8`), `lower_float.go:68` (long double high word at +8) |
| `uint64(...Size())`-style size to constant | 1 | `lower_storage.go:136` |
| `ParamNative` / `ParamBits(64)` | 16 | `program_main.go`, `tls_runtime_reap_linux.go` |
| `unsafe.Pointer(` / `uintptr(` conversions of host addresses | 14 / 64 (19 files) | JIT-only code; these are the host's own width, correct on a 386 host |

Root test files: 12 use `binary.LittleEndian.*64`, 86 mention `uintptr`/
`unsafe.Sizeof` (fine on a 386 host, wrong when they describe the target).

Why 64-bit values are not simply left in place on 386 **[ran]**: the root
`Builder` accepts a 64-bit address on a 386 target (nyanjit uses the low word),
so a pointer carried as a zero-extended 64-bit value produces correct code
(`ptr64` case, 150-byte function) but every pointer add becomes an SSE pair
sequence (`movd/punpckldq/paddq`). A 32-bit pointer is rejected on a 64-bit
host: `b.ParamBits(32)` then `b.Load32(p)` gives `Load32: nyanjit: invalid
function` (`builder/memory_api.go:57-60` accepts only `NativeBits` or 64).
That is request N1. Without N1 a correct but slow first slice is possible
(section 6, "fallback slice").

### 1.4 Layouts shared between Go lowering and bundled C

These are LP64 layouts written twice (a Go constant and a C struct) and must
become per-target:

* `internal/frontend/unwind_scope.go:25-29`: `UnwindRecordSize = 128`,
  `Self = 8`, `Headp = 32`, `Resume = 48`, `State = 72`, `UnwindTryResume = 32`,
  mirroring `struct __nyancc_rec` in `headers/stdunwind.h` (40 LP64 lines).
  Make them functions of the `Target` word size (or have the front end derive
  them from the struct layout it already computes: preferred, one source of
  truth).
* `headers/setjmp.h:15-28`: ten `unsigned long long` slots plus `__reserved[27]`
  (binary128) or `[13]` (x87) chosen from the **long double** macros (a proxy
  for architecture); 386 needs its own size and an `#else #error` branch today.
  nyancc's `jmp_buf` is its own format (it says so at `setjmp.h:2-6`), so the
  386 size is a free choice; i386 glibc's is 156 bytes (UNVERIFIED, take it from
  the `libc6-dev-i386-cross` headers if a drop-in size is wanted).
* `headers/ucontext.h:57-98`: `struct __nyancc_mcontext` with 64-bit slots and
  `_Static_assert(sizeof(ucontext_t) == 968 ...)` per architecture; `makecontext`
  arguments `long long __args[6]`. 386 needs its own assert (glibc i386
  `ucontext_t` size: UNVERIFIED; take from the dev package).
* `lower_jump.go:120-127` `ucontextRecordOffset` is a two-way `switch`.
* `library/signal_state.c`, `library/context.c`, `library/setjmp.c`,
  `library/unwind.c`: `unsigned long long` for pointers and
  `(unsigned long long)h` casts (e.g. `unwind.c:777-1085`); correct but wasteful
  on ILP32, and every cast to a pointer needs an `(uintptr_t)` hop to avoid a
  size-mismatch diagnostic.
* `record sizes handed to the JIT/object emitters`: `abiResultSize = 80`,
  `vaCaptureReturn = 8` (`abi_records.go:10-14`): amd64 register images.

### 1.5 ABI planning and machine-code helpers (arch-specific code)

These files exist only for amd64 and arm64; 386 needs its own or a shared
stack-only variant:

| File (lines) | What it is | 386 analogue |
| --- | --- | --- |
| `abi_records.go` (198), `abi_record_x86_64.go` (136), `abi_record_aarch64.go` (79) | classify structs and complex by SysV/AAPCS64 eightbytes; `classifyRecord(arch, typ)` at `abi_records.go:56-80` returns a pieces list | i386: every aggregate is in memory (stack) and every return is hidden pointer; scalars are stack words: a much simpler `abi_record_i386.go` (about 60 lines). Complex float/double and `long double` return in `st(0)` or in memory (below). |
| `outbound_call_x86_64.go` (150), `outbound_call_aarch64.go`, `lower_outbound.go` (268) | hand-assembled adapter taking (target, packed argument slots, ...) used for calls with aggregates, > 6/8 arguments, floats mixed with large frames | i386 adapter: copy packed words to the outgoing area, `call`, then place EAX:EDX, `st(0)` (float, double, `long double`) into the result slot. About 100 lines using `i386.NewByteAssembler(abi.StackPlatform)`. |
| `variadic.go` (237), `variadic_entry_x86_64.go` (109), `variadic_entry_aarch64.go` | register-save area for variadic *definitions* (callee side) and `va_arg` | i386 has none: `va_list` is `char *` into the caller's stack words (`target.go:32` `VaListPointer` already exists); `va_start` = address of the first anonymous stack word. `lower_va.go:79,98`, `lower_va_record.go:25,34,109,111` branch on amd64/arm64 only. |
| `long_double_runtime_x86_64.go` (x87 `FLDT/FSTPT` blobs), `long_double_runtime.go`, `lower_long_double.go` | long double as hand-coded x87 helper functions with the SysV `(dst, a, b)` pointer convention | 386 helpers with cdecl stack arguments; 12-byte object (`target.go:155`), so `Load64`+`Load64(+8)` of 16 bytes (`lower_float.go:66-70`, `lower_long_double.go:15-34`) must become 8 + 2 (+ padding). |
| `object_freestanding_entry.go:17-70` | hand-assembled `_start` for amd64 and arm64 (argc/argv from the initial stack, call `main`, `exit_group`) | 386 `_start` (i386 initial stack layout is the same shape; `INT 0x80`, number 252). |
| `object_freestanding_tls_helpers.go:17-21`, `library/freestanding_tls.c` | `arch_prctl`/`TPIDR_EL0`-style thread pointer setup; reads `Elf64_Phdr` (`freestanding_tls.c:6-16`: `unsigned long` fields in LP64 order) | 386: `set_thread_area` (syscall 243) and the `Elf32_Phdr` layout (`p_type,p_offset,p_vaddr,p_paddr,p_filesz,p_memsz,p_flags,p_align`: a different field order). |
| `object_go_gateway_frame_*.go`, `object_go_gateway_registers.go` (Go ABIInternal register gateways) | Go-to-C bridging for ABIInternal | not needed: Go 386 has no register ABI (ABI0 only). Go entries on 386 map to `OpCallGo` stack words (nyanjit `docs/ir.md:296-311`, README:352). |
| `native_frame_linux_*.s`, `outbound_large_linux_*.s`, `native_frame_other.go` | assembly trampolines that probe pages for large frames | `native_frame_other.go` returns 0 (no probing); 386 needs `native_frame_linux_386.s` or rely on nyanjit's stack probes (landed 54501b6, `frame_limit.go` check, README says frames up to 1 MiB are probed). |
| `fenv_library.go`, `lower_fenv.go`, `lower_flt_rounds.go:17,29` | rounding-mode access: x87 CW / SSE MXCSR on amd64 | 386: x87 CW **and** MXCSR (both, because the baseline is SSE2); `fenv_t` is 32 bytes on i386 glibc (UNVERIFIED). |
| `atomic_library*.go`, `lower_atomic*.go` | `__atomic_*` runtime through libatomic | 64-bit atomics on 386 are native (`LOCK CMPXCHG8B`, nyanjit parity table `docs/backend-parity.md:333-334`), so libatomic should not be needed up to 8 bytes; `Target.AtomicLockFree` must be 8 for 386 (today 8 by default for unknown arch, `target.go:~150`; check it stays 8). |

### 1.6 Emitters

| Area | Evidence | Work |
| --- | --- | --- |
| ELF writer | `object_elf.go:62-110` (sections built with `elf.Section64`, `elf.Sym64`, `elf.Rela64`, `ELFCLASS64` at 342, `appendELF` generic over 64-bit records at 267-275, `Sym64Size`, `addPointer` at 151-156 chooses `R_X86_64_64`/`R_AARCH64_ABS64`) | ELF32 header, `Sym32`, `Rel32`; i386 uses SHT_REL with implicit addends (binutils' i386 backend reads REL; RELA input is **UNVERIFIED**, experiment E2). Section symbols and the `.data.rel.ro` slot section (`object_elf.go:92`) need review: 386 non-PIC code uses direct absolute relocations. |
| Symbol loads | `object.go:199-253`: nyanjit's fixed-size `mov r, imm64` is **rewritten to a GOT load** with `R_X86_64_GOTPCREL` (amd64) or ADRP+LDR (arm64) | 386 cannot do that in place (a GOT load needs a PIC base register). Keep `mov r32, imm32` and emit **`R_386_32`** (`Reloc386Immediate`, nyanjit `instruction.go:304`; FORMS.md:45 "mov r32, imm32 with a Reloc386Immediate relocation"), i.e. non-PIC objects linked `-no-pie` (statically for freestanding, `-no-pie` for hosted). `Reloc386WideImmediate` (low/high pair) and `Reloc386Literal` (code-base absolute: SSE2 literal pool, jump tables; `NeedsCodeBase`, `instruction.go:307-327`) map to `R_386_32` against the function symbol plus addend written in the instruction bytes. **[ran]** a `Call(abi.C, Symbol("sin"), ...)` template reports `Relocations() = [{Symbol: sin, Offset: 25, Encoding: 2 (Reloc386Immediate)}]`, and the 32-bit-only encodings of the other forms are listed in `FORMS.md`. |
| TLS accessor | `object_elf.go:163-203`: amd64 general dynamic (`R_X86_64_TLSGD` + `__tls_get_addr@PLT`), arm64 TLSDESC | i386 general dynamic needs `%ebx` = GOT (`call __x86.get_pc_thunk.bx; add $_GLOBAL_OFFSET_TABLE_` + `R_386_TLS_GD` + `R_386_PLT32`), or `R_386_TLS_LE`/`IE` for executables. Decision D6. |
| Executable linking | `cmd/nyancc/executable.go:50-110`: picks `driver` (`cc` for the host arch, else `x86_64-linux-gnu-gcc`/`aarch64-linux-gnu-gcc` by map at line ~54), passes `-nostdlib -static -no-pie -Wl,-e,<start>`; `executableObjectInfo` maps `EM_X86_64`/`EM_AARCH64` back to `arch` (line ~108) | add `"386": "x86_64-linux-gnu-gcc -m32"` style driver (or `ld -m elf_i386` directly for freestanding) and `EM_386`; hosted needs `-m32 -no-pie` and i386 libc start files (stage S4). |
| Go assembly | `go_assembly.go:74-75,268-350`: symbol-load patching and `writeGoAssemblyBytes` (BYTE directives for amd64, WORD for arm64), `goAssemblyWorkspace` (`LEAQ`/`ADDQ`) | 386 uses BYTE; workspace setup `LEAL`/`ADDL`/`ANDL` with `$work-N(SP)`; the signature/ABI0 frame logic in `go_assembly_signature.go` hard-codes pointer size 8 (`:19`) and `int` widths (`:42-47`). |
| `.syso` | `syso.go:101-195` builds an ELF64 object then runs **bao** (`baobuild.Run`, `Target: "linux/" + arch`, line 172) | bao's `bao build` platform table lists linux/arm64, amd64, loong64, ppc64le only (`bao@v0.0.9/README.md:133-136`); `bao objcopy` handles ELF32 (`docs/symbol-edits.md:14-18`) but Linux/386 translation is **not** a supported target. A syso for 386 needs a bao feature (decision D3). PureGo on linux/386 is "Tier 2, no struct by value" (`purego@v0.12.0-alpha.2/README.md:45`), no CGO flag needed there. |
| Go bindings | `go_native_bindings.go`, `go_native_aggregate.go:146,148`, `go_native_variadic.go:79,214`, `syso_aggregate.go:84-158` branch on `amd64`/`arm64` | 386 variants (all arguments are stack words; aggregates by value are not supported by PureGo on 386, so reject them). |

### 1.7 Architecture switches (count by file, non-test)

`case "amd64"`, `case "arm64"`, `== "amd64"`, `== "arm64"`: about 100 lines in 41
files; the heaviest are `go_assembly.go` (9), `abi_records.go` (9), `fenv_library.go`
(6), `lower_outbound.go` (5), `variadic.go` (4), `lower_va_record.go` (4),
`lower_long_double.go` (4), `go_assembly_signature.go` (4), `config.go` (4).
Plain string mentions: `"amd64"` 65 lines in 37 files, `"arm64"` 55 in 32,
`"386"` only 4 lines in 2 files (`config.go:409,465`, `lowering.go:79`).

Risk (R1 below): many are `if x == "amd64" { ... } else { arm64 path }`, for
example `lower_va.go:79,98` (`signedOffset := l.architecture == "arm64"`),
`lower_outbound.go:168`, `object.go:174,297`. Adding 386 without converting
them to exhaustive `switch` statements with a `default: error` sends 386
down the arm64 branch. S2's first commit should do that conversion with
no behaviour change (a vet-style grep gate is in the definition of done).

### 1.8 Library C (`library/*.c`, 4,615 lines) and bundled headers (`headers/`)

Library: no inline asm (good), every OS access through
`__nyancc_syscall(long, ... x6)` (`context.c:28`, resolved by nyanjit
`OpSyscall`, which on 386 is `INT 0x80` and takes up to 6 arguments plus the
number, `docs/ir.md:311`). Per-architecture system call numbers are chosen by
the **long double macro** as a proxy for the architecture
(`context.c:42-58`, same block in `setjmp.c:39-55`, `unwind.c`,
`signal_state.c`; 14+14+14+12 `NYANCC_SYS_*` definitions): binary128 means
arm64, anything else means amd64. A 386 build would silently use amd64
numbers (an `#else` that should be an error). 386 numbers (Linux i386 table;
UNVERIFIED against the kernel headers, to be checked by the S1 test): write 4,
exit_group 252, tgkill 270, rt_sigprocmask 175, rt_sigaction 174, getpid 20,
gettid 224, getrandom 355, set_thread_area 243, mmap2 192, munmap 91,
nanosleep 162.

Other library LP64 points: `freestanding_tls.c:6-60` (`Elf64_Phdr`, `unsigned long` as word),
`context.c:60` magic `0x6a616f7563747878UL` (64-bit constant: truncates in
ILP32, must be `ULL`), `unwind.c` and `setjmp.c` (`unsigned long long`
pointers), `c23_strto.c` (21 `long` uses: `strtol` family with `long` as 32 bit),
`c23_scanf_core.c` (11), `c23_wscanf_core.c` (10), `math_*.c` (16 to 30 `long`
each, mostly `long double`/`lround` families), `stdbit.c`, `time.c`.

Headers (54 LP64-bound lines in `stdint.h`, 48 `math.h`, 40 `stdunwind.h`, 28
`stdlib.h`, 24 `ucontext.h`, 20 `stdatomic.h`, 17 `setjmp.h`, 13 `stdio.h`, 11
`limits.h`, 8 `tgmath.h`, 7 each `wchar.h`/`stdbit.h`, 6 `time.h`/`complex.h`):

* `stddef.h:6-7` `typedef unsigned long size_t; typedef long ptrdiff_t;`
  (on i386 gcc and glibc these are `unsigned int`/`int`); `stdint.h:15-32`
  `typedef long int64_t` ... `long intptr_t`, `intmax_t`; the Go/frontend side
  already has the exact kinds (`SizeKind`, `Int64Kind`, ... in `Target`) and the
  platform macros `__SIZE_TYPE__`, `__INT64_TYPE__`, `__INTPTR_TYPE__`,
  `__INTMAX_TYPE__`, `__WCHAR_TYPE__` (`predefined_macros.go:120-135`). Fix:
  spell the headers with those macros; **zero change for the LP64 targets** (the
  macro expands to `long`), and no new frontend work.
* limits/inttypes/stdint macros (`LONG_MAX`, `SIZE_MAX`, `INT64_C`, `PRId64`,
  `PRIdPTR`...): use `__LONG_MAX__`/`__SIZEOF_*__`-driven definitions.
* hosted glibc structures that headers copy member for member:
  `stdio.h:9-58` (`struct _IO_FILE` 216 bytes, `_G_fpos_t`: i386 has 148 and a
  different member list), `signal.h:17-30,83,175` (`sigset_t` is
  `unsigned long __val[16]`: i386 needs `[32]`; `siginfo_t`, `sigaction`
  with `sa_restorer`), `time.h:16-17` (`clock_t`, `time_t`: see D4),
  `__nyancc_timespec.h`, `threads.h`/`threads_library.go:55-70` (`mtx_t` 40
  bytes LP64 / 24 on i386, `cnd_t` 48 / 48, `thrd_t`/`tss_t` widths),
  `locale.h`, `wchar.h` (`mbstate_t`), `fenv.h` (`fenv_t`, `fexcept_t`),
  `stdlib.h` (`div_t`, `ldiv_t`, `lldiv_t`, `RAND_MAX`, `MB_LEN_MAX`).
  These are the ABI of the glibc a hosted program links against; they have to be
  reproduced from the i386 glibc headers (available in `libc6-dev-i386-cross`).
* `float.h`: `LDBL_*` for x87 12-byte (already modelled by the amd64 x87 branch
  `__NYANCC_LONG_DOUBLE_X87__`, but `LDBL_MAX` etc. do not depend on the 4
  trailing padding bytes; `sizeof` does).
* `stddef.h:9` `max_align_t` is `alignas(16)`; the i386 psABI says
  `_Alignof(max_align_t) == 16` with gcc, 4 for the ABI minimum: keep 16
  (`Target.MaxAlign = 16`, `target.go:~172`).

### 1.9 Tests

* `358` root `_test.go` files (plus 97 in `internal/frontend`, 22 in
  `cmd/nyancc`); `runtime.GOARCH` appears in 60 of them, the literal `"amd64"` in
  78, `"arm64"` in 80, `"386"` in 6 (all front end or layout:
  `target_model_test.go`, `predefined_macros_test.go`, `go_layout_check_linux_test.go:338-367`).
  Test files that need a C compiler as oracle: 18 with `exec.Command` and
  `cc`/`gcc` (e.g. `fuzz_diff_test.go`, `object_linux_test.go`,
  `cmd/nyancc/executable_test.go`, `go_layout_check_linux_test.go`).
* **[ran]** `GOARCH=386 go test -c .` (with the bao fix, below): 6 compile
  errors, all in tests: `fuzz_replay_test.go:49-50` (`runCorpus` defined in an
  arch-tagged file), `program_alloca_linux_test.go:386` and
  `program_vla_linux_test.go:243` (`uintptr(1) << 62`),
  `program_gnu_builtin_test.go:20,226` (`libcSymbols` tag, `1 << 62` as
  `uintptr`). So the Go tests are 386-buildable after small edits.
* Scripts: `scripts/amd64-sysroot.sh` (arm64 host: amd64 libc + cross gcc without
  root), `scripts/remote-amd64-test.sh` (vienne via ssh). Neither knows 386.

## 2. nyanjit capability matrix for 386

Sources: `../nyanjit/README.md:12,284,312,330,352,421-424`, `docs/ir.md`,
`docs/backend-parity.md`, `compile/*386*`, `backend/target/i386/FORMS.md`.
"[ran]" are my experiments with a scratch module (`replace` to `../nyanjit`,
host arm64, `compile.NewTarget(compile.TargetSpec{Architecture: "386"})`,
`ContextExternal`, `abi.C`, `abi.StackPlatform`).

| Need | nyanjit today on 386 | Gap for nyancc |
| --- | --- | --- |
| Baseline CPU | i686 + SSE2 required (README:12,284); FP values live in XMM | semantic difference to gcc `-m32` default (x87, `FLT_EVAL_METHOD 2`, **[ran]** `gcc -m32 -dM -E` shows `__FLT_EVAL_METHOD__ 2`); nyancc gets `FLT_EVAL_METHOD 0` (SSE) like gcc `-msse2 -mfpmath=sse`. Document in IMPLEMENTATION_DEFINED.md; oracle flags `-msse2 -mfpmath=sse`. |
| 32-bit integer ops | native | none |
| 64-bit integer ops (value = register pair) | **[ran]** `Mul`, `Div`, `DivSigned`, `MulHigh`, `Add`, `ShiftRightBy` (variable count) all lower; 826-byte function for four 64-bit ops, no libgcc call | none. Cost model: pairs; fine for `long long`. |
| u64 <-> double | **[ran]** `FFromUnsigned`, `FToUnsigned` (64-bit) lower (131 bytes each) | none |
| Atomics | 8/16/32 inline, 64-bit `LOCK CMPXCHG8B` loop (`backend-parity.md:333-334`); **[ran]** `AtomicAdd` on 64 bits lowers | `Target.AtomicLockFree` must stay 8 |
| Pointer = 32-bit IR value from a 64-bit host | **no**: **[ran]** `ParamBits(32)` + `Load32` → `nyanjit: invalid function`; checks in `builder/memory_api.go:57-60,104-107`, `builder/builder.go:798,821`, `builder/checkpoint.go:25`, `builder/frame_values.go:15` all compare with the *process* `NativeBits` or 64 | **N1** (blocking for the efficient design) |
| `OpStackAddress` width | "32 or 64, the target's pointer width" (`ir.md:272`), lowering checks against the target (`ir.md:279`) | nyancc builds it at 64 (`lower_storage.go:222-223`); on 386 must be 32 |
| `OpCheckpoint`, `OpReturnAddress`, `OpFrameAddress` | native width = **target**'s 32 on 386 (`ir.md:402,427-430`); **[ran]** `FrameAddress()` on an arm64-host Builder → `OpFrameAddress at value 0 has 64 bits on 386: ErrBackendLimit`; `Checkpoint` with a constant key is rejected by design (key must be loaded at run time) | **N1** again (a 386 target built from a 64-bit host cannot build these); `setjmp` and `-funwind-longjmp` depend on them |
| C call lowering | cdecl stack words; narrow args one word, 64-bit two words, low first (README:352); float result via x87 `ST(0)` then moved to XMM (`FORMS.md:528-543`, `OpX87Result`); **[ran]** `Call(abi.C, sin, double → double)` encodes with one `Reloc386Immediate` | argument-count limit for entries is 8 (`abi.MaxArgumentsFor("386") = 8`, `backend/abi/preflight.go:18-23`; nyancc already routes bigger calls through its own adapters, so same design applies) |
| Struct return (hidden pointer) | not modelled | **N2**: i386 callee pops the hidden pointer: **[ran]** gcc `-m32 -S` of `struct b fb(int)` ends with `ret $4`, and the caller after `call g@PLT` does `addl $36, %esp` for 16 bytes pushed (net 12): a plain cdecl `CallC` with the pointer as an extra argument leaves ESP 4 bytes wrong. nyancc's adapters can compensate, but a per-call "callee pops N bytes" in `abi.CallEffect`/`Signature` would remove the adapter for the common aggregate case. |
| Aggregates by value (args) | not modelled (words only) | adapters (own code) or N2' (an `abi.Word` kind of "N bytes in memory"): own adapter is acceptable |
| Variadic callee (definition) | `...` is just stack words | nyancc-side `va_start` |
| Variadic call | cdecl, no `AL` convention | none |
| `long double` | none in nyanjit (x87 only for FP results of 32/64 bits) | nyancc-side helpers (x87 blobs) |
| Syscalls | `INT 0x80`, number + 6 args, result sign-extended (`ir.md:311`) | none; `__nyancc_syscall` works |
| TLS (`%gs`) | none in IR | nyancc-side: `set_thread_area` plus segment loads in a hand-made accessor; or call `___tls_get_addr` |
| Stack probes / big frames | landed 54501b6 (README lines on `StackPolicy`; 386 native frames max 240 bytes in `ContextNative` README:671) | none for objects; JIT `ContextNative` 240-byte budget affects `Code.Call`-entered code |
| Relocations in objects | `Reloc386Immediate`, `Reloc386WideImmediate`, `Reloc386Literal` (code-base, `NeedsCodeBase`), `Template.Bytes` returns `ErrCodeBaseRequired` for literal-pool loads (README:723) | non-PIC `R_386_32`; code-base relocations must be turned into symbol+addend relocations at object emission (E3) |
| CFI / `FrameTable` | approved design (cfi-20261207) incl. 386 | needed only for unwinders other than nyancc's own (`.eh_frame` for gdb/backtrace); not blocking |
| Hardened/`Harden` | 386 supported | none |
| Go calls / Go-ABI entries | ABI0 stack words, adjacent narrow words packed (README:352, ir.md:309); multi-results: SSA pipeline `ErrBackendLimit` on 386, baseline engine works (`ir.md:309`) | the root `Func.Floats`/ABIInternal register assumptions in `go_abi*.go` and `object_go_gateway_*` are amd64/arm64 only |
| `ParamNative`/`ConstNative` from a 64-bit host for a 386 target | "native values retain their declared process width" and call addresses are narrowed (TODO.md:687-695 fixed) | nyancc must stop using them for target-width values (S2) |

### nyanjit requests (go through the nyanjit session)

* **N1 (blocking for a good design).** A Builder whose pointer width is the
  *target's*, regardless of the emitting process. Observable: **[ran]** on arm64,
  `b.ParamBits(32); b.Load32(p)` is invalid, and `FrameAddress()`,
  `Checkpoint(...)`, `ReturnAddress()` build 64-bit values that a 386 target
  rejects. nyancc builds programs with `NewBuilder()` then `Finish()` and patches
  the sealed program (`lower_storage.go:207-228`), so `NewBuilderFor` (which
  already takes the `Target`) is not enough by itself; a width parameter on the
  unbound builder is needed. Proposal for approval (no signature is added by
  this survey): an unbound constructor taking the pointer width, for example
  `nyanjit.NewBuilderWidth(pointerBits uint8) *Builder`, under which
  `ParamNative`/`ConstNative`/`NativeBits`-dependent address checks, `Symbol`,
  `Checkpoint*`, `ReturnAddress`, `FrameAddress` and stack areas use that width.
  Reproducer: the `ptr32` case above (`exp1/main.go` in the scratchpad; a
  five-line test: `ParamBits(32); Load32; Return` on `Architecture: "386"`).
* **N2.** Callee-pop of the hidden struct-return pointer, per call (i386 psABI
  on Linux). Reproducer: call `fb` above with an extra pointer argument through
  `CallC`; the stack pointer after the call is 4 bytes too high compared with
  gcc's caller (check with `unitReport.StackBytes()` or a counted `push`). Also
  useful for `stdcall`/`fastcall` consumers; but optional, because the nyancc
  adapter can restore ESP itself.
* **N3 (nice to have).** Expose `Reloc386Literal` data (TargetOffset is
  already there) so an object writer can emit `R_386_32` against its own
  function symbol; confirm the 5 bytes immediate offset convention for
  `Reloc386WideImmediate`. Reproducer: any 386 function using a float constant
  in `ContextExternal`: `Template.Bytes(nil)` returns `ErrCodeBaseRequired`.
* **N4 (nice to have).** `compile.FrameTable` (approved cfi-20261207) for 386
  so executables have `.eh_frame` for debuggers.
* **N5 (confirm only).** `ContextExternal` 386 code may contain absolute
  `mov r32, imm32` with relocation only (no GOT/PIC base): confirmed by
  `FORMS.md:45`; state officially that 386 external code is non-PIC, or add a
  PIC mode (not requested now).

## 3. Design decisions that shape the stages

1. **Word width becomes data.** `intLowerer` (and every helper that builds
   IR) obtains `word := frontend.TargetFor(arch).Sizeof(ScalarPointer)*8` once.
   New methods on `intLowerer`: `wordConst(v)`, `loadWord(addr)`, `storeWord(addr,v)`,
   `wordBits()`. The hundreds of `Load64`/`Store64`/`ConstNative` sites that mean
   "pointer or `size_t`" migrate to them; the ones that mean "64-bit data"
   (a `long long`, a `double`, a `uint64_t` timestamp) stay at 64. This is a
   mechanical but wide change; the guard is the existing golden tests (byte
   identical objects for amd64/arm64 before and after: `TestZZDiff`-style,
   compare `-c` output of the whole `testdata` corpus pre/post).
2. **Pointer representation on 386:** 32-bit IR values (needs N1). Fallback
   until N1 lands: 64-bit zero-extended pointers with 32-bit memory accesses;
   correct, slow, and used only for the first slice.
3. **Integer model:** no change to `CType` identity; replace named LP64 constants
   by `Target` accessors (1.2). No new exported API.
4. **Layout parity:** i386 `_Alignof(long long) == 4` (struct member, `ScalarLongLong {8,4}`),
   but gcc's `__alignof__(long long)` is **8** (the preferred alignment; **[ran]**
   `_Static_assert(__alignof__(long long)==4)` fails with gcc -m32). The front
   end already caps `_Alignof`; `__alignof__` for GNU mode must stay distinct
   (GNU built-ins are in gnu23 only). Add to the layout fuzz.
5. **Object model:** non-PIC i386 ELF32 (`R_386_32`, `R_386_PC32`, `R_386_PLT32`
   for calls through symbols if nyanjit emits direct calls, `R_386_TLS_*`).
   Hosted executables link `-no-pie` (D6); shared objects and `.syso` need PIC
   and are a later decision.
6. **C ABI on 386 (Linux psABI):** all arguments on the stack, right to left;
   `char`/`short` promoted by the callee side in practice (caller extends to 32
   bits); struct and union arguments copied on the stack with 4-byte alignment;
   struct returns always in memory through a hidden first argument that the
   callee pops (`ret $4`, **[ran]** confirmed with gcc); `float`/`double` returned
   in `st(0)`; `long double` in `st(0)` (80-bit) and as an argument 12 bytes on
   the stack; `long long` in EDX:EAX; `_Complex float` in EDX:EAX, other complex
   in memory (UNVERIFIED: check with gcc -S in S3); `va_list` is `char *`; stack
   16-byte aligned at the call (gcc ≥ 4.5 default `-mpreferred-stack-boundary=4`).
   nyancc already implements by-value aggregate calls through its adapters, so the
   i386 version is a smaller sibling (no register classification).

## 4. Staged plan

Estimates are in "agent-rounds": one focused implement plus verify session of
this agent, including the journal entry. Ranges include one review fix-up.

### S0 Tooling and baseline (0.5 to 1 round)

* Add `scripts/i386-sysroot.sh` modelled on `scripts/amd64-sysroot.sh`: download
  `libc6-i386-cross`, `libc6-dev-i386-cross` (arm64 ports packages), plus
  libgcc `lib32gcc-13-dev-i386-cross` if it exists (UNVERIFIED name; `apt-cache
  search i386-cross`), extract without root.
  *Done when*: `eval "$(scripts/i386-sysroot.sh --env)"` gives `QEMU_LD_PREFIX`,
  a `cc32` wrapper (`x86_64-linux-gnu-gcc-13 -m32 --sysroot=...`) and
  `objdump32`.
* A tiny Go disassembler check tool is **not** needed: the host has
  `x86_64-linux-gnu-objdump -d` (reads `elf32-i386`, **[ran]**) and
  `golang.org/x/arch@v0.32.0` is in the module cache as a fallback.
* Fix the 6 test-compile errors (1.9) in a no-behaviour-change commit: build
  tags, `uint64` constants.
* Verification: `GOARCH=386 go vet ./... ` blocked only by bao until D3 is
  decided; use the scratch `-modfile` replace shown in 5.1 meanwhile.
* Needs user: none (no installs on vienne). The bao patch is only a local scratch copy.

### S1 Headers and library C portability (2 to 3 rounds)

Work: spell `size_t`, `ptrdiff_t`, `wchar_t`, `intN_t`, `intptr_t`, `intmax_t`,
`int_fast*`, limits and format macros from the existing predefined macros;
replace the "long double means architecture" system call macro blocks by one
`__nyancc_sysnum.h`-style header selected on `__x86_64__`/`__aarch64__`/`__i386__`
with a final `#error`; parametrise `struct __nyancc_rec`, `jmp_buf`, `ucontext_t`,
`FILE`, `fpos_t`, `sigset_t`, `siginfo_t`, `mtx_t`/`cnd_t`, `time_t`/`clock_t`
by `#if __SIZEOF_POINTER__ == 4`; fix the 64-bit constants in the library;
`Elf32_Phdr` in `freestanding_tls.c`; derive `UnwindRecord*` from layout.
*Verify*: (a) `nyancc -fsyntax-only -target 386 -ffreestanding` of every header
and `-c -target 386` of each `library/*.c` unit **after S4's writer exists**; until
then compile the library with `-fsyntax-only` and `-E` (these only need the
front end), (b) for each hosted struct, a `_Static_assert(sizeof(X) == N)` where
N is produced by `x86_64-linux-gnu-gcc -m32 -I<i386 libc dev include>` printing
`sizeof/offsetof` (needs S0's dev package), run through qemu-i386, (c) the six
existing targets: the whole test suite and golden object comparison unchanged
(headers expand to the same tokens: compare `-E` output pre/post for 4 targets,
this is a one-liner diff), (d) `go test -run 'TestAudit.*Headers|TestStandardHeaders'`.
*Risks*: hosted structs not matching glibc i386 by accident; a header that is
`#include`d by the library but is also LP64-hosted glibc.
*Needs user*: D4 (`time_t` width), D1 (installing the i386 dev packages locally
is a download into `~/.cache`, like the amd64 one; no root).

### S2 Word-width refactor of the lowering (4 to 6 rounds; requires N1 for the efficient path)

Order of commits (each byte-identical for amd64 and arm64):
1. Convert the amd64/arm64 two-way branches to exhaustive switches with a 386 stub
   that errors (1.7). Guard: grep gate in a test
   (`TestNoSilentArchFallthrough`: fails on `else` after a bare `== "arm64"`
   is hard; instead enumerate by a list of functions and assert they return
   the explicit 386 error). 0.5 round.
2. Add `intLowerer.word` helpers and thread the `frontend.Target` (one
   `frontend.TargetFor` per lowerer). Migrate pointer/word sites in lowering
   (`lower_*.go`: 55 `ConstNative`, ~90 `Load64/Store64`, 29 `ConstBits(64)`).
   2 rounds.
3. Migrate runtime-helper builders in emitters (`object_vla.go`, `object_memory.go`,
   `go_assembly_aligned.go`, `go_abi_unwind.go`, `tls_runtime*.go`:
   53 `ConstNative`, 53 `Load64/Store64`). 1 round.
4. Replace the `frontend.TargetLong/ULong/LongLong` uses by target accessors
   (1.2) and fix the four layout offsets that depend on the long double size
   (12 bytes: `lower_float.go:66-70`, `lower_long_double.go`, `long_double_runtime.go`). 0.5 round.
5. Parametrise `UnwindRecord*` and every hand-written offset that mirrors a C
   struct (`go_abi_unwind.go:218-220` goTry layout, `lower_unwind.go`,
   `signal_runtime.go`). 1 round.

*Verify per commit*: (i) `go build ./... && go vet`; (ii) golden comparison:
for every file in the test corpus (`testdata/`, `docs/REAL-WORLD.md` set not
needed) emit `-c` for amd64 and arm64 before and after and `cmp` the bytes
(script in scratch, one `taskset`-pinned run); (iii) JIT tests on this arm64 host
(`go test -run 'TestProgram|TestLowering'` narrow, per CLAUDE.md memory rules);
(iv) after N1: new unit test lowering `int f(int *p){return *p+1;}` for `-target 386`
and checking `objdump32` output has no SSE pair instructions (32-bit adds).
*Definition of done*: `-c -target 386` succeeds for the S1 library and the first
slice program (section 6) once S4's writer exists; zero diff on the six existing
targets; `grep -n 'ConstNative' lower_*.go` returns only 64-bit-data sites.
*Risks*: R2, R3 below. *Needs user*: approve N1's signature.

### S3 Call ABI on 386 (3 to 4 rounds)

* Scalar C calls and C entries through nyanjit `CallC`/`Call` with signature words:
  1 round (including `char`/`short` extension, `long long` pairs, `float`/`double`
  stack words, `double` result via `st(0)`: all provided by nyanjit).
* `abi_record_i386.go`: aggregate arguments and returns (hidden pointer,
  callee-pop), `_Complex` return conventions (check with gcc `-S`), the outbound
  adapter and the callee-side entry for functions that take aggregates; variadic
  definitions (`va_start`/`va_arg` with pointer `va_list`) and variadic calls with
  aggregates/`long double`/`double` mix: 2 rounds.
* `long double` arithmetic helpers with cdecl convention, conversions to/from
  integers (x87 `FILD/FISTP`; unsigned 64-bit special case as in
  `longDoubleAMD64Cast`), `st(0)` returns: 1 round.
*Verify*: for each case compile the same C with nyancc (`-c -target 386`) and with
the oracle `cc32` into two objects, link them with a driver `main.c` compiled by
the oracle, and run under `qemu-i386` both ways (nyancc callee/gcc caller, gcc callee/nyancc caller). The
differential harness exists for amd64/arm64 (`fuzz_diff_test.go`,
`program_sysv_mixed_boundary_linux_test.go`); S3 adds an i386 table of call shapes.
Include a stack-balance check: call 1000 times a function returning a struct
(catches the `ret $4` hazard, a leak of 4 bytes per call crashes quickly).
*Definition of done*: the call-shape matrix (scalars 1..9 arguments, mixed `long
long`/`double`/`float`/pointer, struct sizes 1..40, union, `_Complex`, `long
double`, variadic `printf` with every kind) passes both directions.
*Needs user*: N2 approval (optional).

### S4 ELF32 objects, `-c`, freestanding and hosted executables (3 to 4 rounds)

* ELF32 writer: header, `Sym32`, REL sections (`R_386_32`, `R_386_PC32`,
  `R_386_PLT32`, data pointer `R_386_32`), `.note.GNU-stack`, TLS accessor, GOT-free
  symbol loads (1.6). Generalise `appendELF`'s type set. 1.5 rounds.
* Freestanding `_start`, `set_thread_area`, `Elf32_Phdr` TLS init,
  `EmitFreestandingExecutableObjectUnits` for 386; `executable.go` driver and
  `EM_386` mapping, `-Wl,-m,elf_i386`. 1 round.
* Hosted link: `cc32 -m32 -no-pie` with the i386 sysroot, `-lm -pthread`,
  `-latomic` if needed (should not be: native 8-byte atomics). 1 round.
*Verify*: `readelf -h/-S/-r` and `objdump32 -dr` on the output;
`ld -m elf_i386` links; `qemu-i386` runs; `file` says "ELF 32-bit LSB". For
hosted, `QEMU_LD_PREFIX` = sysroot from S0. **[ran]** the freestanding link and
run already works with hand-made objects, so only the nyancc side is new.
E2 (REL vs RELA acceptance by `ld -m elf_i386`) decides the section type:
if RELA is accepted keep the writer unified, else REL. *Definition of done*:
`nyancc -ffreestanding -nostdlib -target 386 -o a.out hello.c` and the hosted
`printf` hello run under `qemu-i386`; the S3 harness links; readelf shows no
`R_X86_64` leftovers.

### S5 setjmp, ucontext, unwind chain, signals (2 to 3 rounds)

* setjmp/`__nyancc_sigsetjmp`/longjmp: needs `Checkpoint`/`Resume` with 32-bit
  native width (N1) and the 12-byte record (`ir.md:408`: 3 native words);
  `jmp_buf` layout from S1; `lower_jump.go:120-127` offsets.
* getcontext/swapcontext/makecontext (`CheckpointStart`, needs a 4 KiB guard
  on stacks per the nyanjit stack-probe rules) and `ucontext_t` glibc size.
* Unwind chain: registration records (S2 step 5), `__nyancc_chain_*` bounds, `.eh_frame` not
  required (nyancc's own chain), `-funwind-longjmp` interposition of libc's
  `longjmp` via `dlsym(RTLD_NEXT)` on i386 glibc (symbol versions: `longjmp@GLIBC_2.0`
  is the plain one; check, UNVERIFIED).
* Signals: kernel `sigaction` layout on i386 (`rt_sigaction` uses `struct
  kernel_sigaction` {handler, flags, restorer, mask 8 bytes}, restorer required:
  `sa_restorer` with a `rt_sigreturn` stub: `mov $173,%eax; int $0x80`), async-signal-safety
  analysis passes (`signal_safety.go`) are generic.
*Verify*: the existing executable tests under `cmd/nyancc/*executable_linux_test.go`
(setjmp, unwind, longjmp interposition, cleanup, signal safety) ported to 386 by
table, run under qemu-i386 (note: QEMU user-mode signal delivery and
`set_thread_area` are supported; asynchronous `SIGSEGV` translation differs
slightly: tests that rely on a fault inside a handler may need real hardware
(vienne), flag them).
*Needs user*: if the i386 `rt_sigreturn` trampoline or ucontext tests misbehave
under QEMU, an OK to run on vienne WSL (needs IA32 emulation: see E5).

### S6 JIT on GOARCH=386 (2 to 3 rounds)

* `CompileProgram` on a 386 process: `ConstNative` is the right width there,
  so most of S2 already makes it work; remaining: `native_frame_other.go`
  returns 0 (page probing helper missing for 386), `hosted_library.go` uses
  PureGo `Dlsym` (linux/386 is Tier 2, no struct-by-value: nyancc does its own
  aggregates), `tls_runtime*.go`, `program_main.go:164` entry glue, `unwind_ranges.go`,
  atomics, `signal_runtime.go`.
* Running: a `GOARCH=386` Go test binary on the arm64 host under `qemu-i386`, using
  nyanjit's `nyanjit-qemu` skill (`../nyanjit/.agents/skills/nyanjit-qemu/run.sh 386 BIN`,
  sysroot `todo-continue-20261106/sysroot-i386`, QEMU 10 binaries in
  `review-staged-20261106/qemu10/usr/bin/`; host `qemu-i386` is 8.2.2 and also
  works, nyanjit documents 386 runs).
* Because the 386 Go test binary needs bao to build: apply the bao fix or use the
  scratch replace (5.1).
*Verify*: `GOARCH=386 go test -c -o x.test . && run.sh 386 x.test -test.run
'TestProgram(Basic|Calls|Varargs|Struct)'` shard by shard (never the whole
suite; the shard approach in `nyanjit-qemu` SKILL.md applies); expect slowness
(emulation), so keep bounds and run detached.
*Definition of done*: the JIT subset of the call-shape matrix (S3) and the
frozen "hello" corpus pass under qemu-i386; `CompileProgram` of the examples in
`README` works on a 386 process.
*Risks*: R6 (Go runtime on qemu-i386), QEMU user-mode limits for `mmap` of
executable pages (nyanjit already does this on 386 tests).

### S7 Go assembly and `.syso` on GOARCH=386 (2 to 3 rounds; bao work separate)

* `-emit-go-asm`: 386 wrapper emission (`go_assembly.go:74,268-350`,
  `go_assembly_signature.go` pointer size 4, `int` as 4 bytes in Go ABI0 frames,
  `float32/64` slots, 64-bit results as two words), `go_assembly_tls.go:151`,
  `go_assembly_foreign.go:170`; entries run on the goroutine stack with
  `NOSPLIT` frames limited to 240 bytes on 386 (README:671), so the existing
  "large-frame" check (`frame_limit.go`, decodes amd64/arm64 prologues only,
  TODO.md:30) needs a 386 prologue recogniser or nyanjit's `FrameTable`.
  Verify with `go vet` of the generated package for `GOARCH=386` (the
  `go_layout_check_linux_test.go:338-367` precedent) and a qemu run of a tiny package
  test.
* `.syso`: **bao**. Exact current failures (module `github.com/moriyoshi/bao v0.0.9`):
  `GOARCH=386 go build ./...` fails with
  `linuxelf/translate.go:750:24: constant 4294967295 overflows int`,
  `symedit/archive.go:271:12` and `:342:14` (`0xffffffff` compared with `int`),
  `translate/dylibunwind.go:296:11` (same constant). **[ran]** A scratch copy
  with these patched builds all of bao for 386 and the whole nyancc module.
  Correct fix is to keep the arithmetic unsigned, not just to cast, because on a
  32-bit `int` a length field of `0x80000000` and above becomes negative and slips
  past `n > len(b)-off-4`:
  `translate.go:739-751`: `n := uint64(binary.LittleEndian.Uint32(b[off:]))`,
  `if n < 4 || n == 0xffffffff || n > uint64(len(b)-off-4)`, `off += int(n) + 4`;
  `archive.go:271,342`: `uint64(size) > 0xffffffff`, `uint64(offset) > 0xffffffff`;
  `dylibunwind.go:296`: `n := uint64(...)`, `if n == 0xffffffff || uint64(off)+4+n > uint64(len(b))`.
  Beyond compiling, bao has no `linux/386` build target (README:133-136), so a
  386 `.syso` needs a bao feature; D3.
*Definition of done*: `go vet`/`go build` with `GOARCH=386` of a generated
Go-assembly package; qemu test of one function; syso only if D3 says yes.
*Needs user*: D3 (bao edits, in the user's own module, not in this repository: I
only report the exact patch), and whether `.syso` for 386 is required.

### S8 Test suite parametrisation and fuzzers (2 rounds, spread over S1 to S6)

* Replace the architecture literals in tests by the target under test where
  they mean "target" (60 files use `runtime.GOARCH` and 78/80 name amd64/arm64 literally);
  add `//go:build` splits (`linux && (amd64 || arm64 || 386)`) as needed. A
  helper `testTargets()` returning the targets that can run on this host
  (native, qemu amd64/386 via `QEMU_LD_PREFIX`) already half exists in
  `scripts/amd64-sysroot.sh`.
* Layout oracle: `target_model_test.go` compares 386 to hand-derived values
  (`:54-118,207`); now compare to `x86_64-linux-gnu-gcc-13 -m32 -ffreestanding
  -nostdinc -fsyntax-only` with `_Static_assert` (**[ran]**: works without any
  32-bit libc, and prints `sizeof(long double)==12`; note the `__alignof__`
  quirk of 3.4). This is the cheapest, highest-value first test (S1).
* gcc oracle for run-time behaviour needs `-m32` libc (S0 packages) for hosted;
  freestanding differential tests need only `-m32 -ffreestanding -nostdlib` plus
  a small `_start` and write syscalls, which **[ran]** link and run; use
  `-msse2 -mfpmath=sse` to match nyanjit's FP.
* Fuzzers: `fuzz_diff_test.go`, `audit_fuzz_*` run the host compiler as oracle;
  add a `-target 386` mode that compiles generated programs with `-m32` and runs
  both under qemu-i386.
* Test cost: emulated 386 is 5 to 20 times slower than native arm64; the suite
  must be sharded (the mandatory memory and `systemd-run` limits of this host
  apply).
* Not verified: vienne WSL real-hardware runs (no ssh used in this survey). To
  check IA32 emulation there (needed only if the user wants real hardware runs):
  E5 below, needs the user's OK; installing `gcc-multilib`/`libc6-dev-i386` on
  vienne needs explicit OK.

## 5. Evidence and experiments

### 5.1 Experiments run (all read-only for the repositories)

* **E-build386 [ran]**: `GOARCH=386 GOOS=linux CGO_ENABLED=0 go build ./...`
  with the bao module replaced by a patched scratch copy (`-modfile` in the
  scratchpad, nothing edited in the repo or the module cache): builds clean,
  including `-gcflags=-e`. `go test -c .` then reports exactly the 6
  test-only errors of 1.9.
* **E-nyanjit386 [ran]** (scratch module, `exp1/main.go`): table in section 2.
  Highlights: `ptr64`: ok, 150 bytes; `ptr32`: `Load32: nyanjit: invalid
  function`; `mul64/div64`: ok, 826 bytes; `u64->f64`, `f64->u64`,
  `atomicadd64`, `shift64var`: ok; `callc double`: Template shows
  `Reloc386Immediate` at offset 25 for `sin`; `checkpoint` with a constant key is
  refused by design; `FrameAddress` on 64-bit builder: `ErrBackendLimit`.
* **E-gcc32 [ran]**: `~/.cache/nyancc-amd64/cc/root/usr/bin/x86_64-linux-gnu-gcc-13
  -m32 -ffreestanding -nostdinc -S`: ABI facts of 3.6 (`ret $4`, `st(0)`
  returns, `FLT_EVAL_METHOD 2`, `sizeof(long double) = 12`, vararg `fv` reads
  `8(%esp)`); `ld -m elf_i386` and `/usr/bin/qemu-i386` run a static `_start`.
* **E-apt [ran]**: `apt-cache policy` lists `libc6-dev-i386-cross` and
  `libc6-i386-cross` 2.39-0ubuntu8cross1 for arm64.

### 5.2 Experiments still to run (each cheap)

* **E1** i386 glibc struct sizes from the dev package: `sizeof` and `offsetof`
  of `FILE`, `fpos_t`, `sigset_t`, `siginfo_t`, `struct sigaction`, `ucontext_t`,
  `jmp_buf`, `mtx_t`, `cnd_t`, `fenv_t`, `struct tm`, `struct timespec`,
  `time_t` (default 32-bit), `off_t`. After S0.
* **E2** does `ld -m elf_i386` accept a RELA section from a hand-made object
  (REL vs RELA, 1.6)? Craft with the Go ELF writer in a scratch test, link with
  the cross ld. 20 minutes.
* **E3** `Reloc386Literal` handling: lower a float-constant function in
  `ContextExternal`, inspect `Template.Relocations()` (relocation list, any
  TargetOffset), decide the symbol+addend encoding (N3).
* **E4** i386 `_Complex` return conventions and struct-by-value stack alignment:
  `gcc -m32 -S` of the call-shape matrix (S3 step 0).
* **E5** vienne IA32 emulation: on WSL2 `cat /proc/sys/kernel/` is not enough;
  the check is "run a static i386 binary", i.e. copy the `s32` binary from E-gcc32
  (a 700-byte exit(42) program) and execute it; on WSL2 with a recent kernel it
  works, with WSL1 or `ia32_emulation=off` it prints "Exec format error". Not
  done (no ssh allowed in this survey).
* **E6** `GOARCH=386` Go test binary of nyanjit on qemu-i386 8.2.2 vs the QEMU 10
  binaries in nyanjit's scratch: nyanjit documents 386 as working under QEMU 10
  (`nyanjit-qemu` skill); verify 8.2.2 before relying on `/usr/bin/qemu-i386`.

## 6. Recommended order and first slice

Order: **S0, S1(headers/layout oracle first), S2 steps 1-4 with the fallback
pointer representation, S4 writer + freestanding link (first slice), N1, S2
efficient path, S3, S5, S6, S7, S8 continuously.** Rationale: the layout oracle and the
header work prove the front end with no code generator; the writer proves the
object path early; the pointer-width change is the most invasive and is best
done after an end-to-end result exists to regress against.

### Minimal first slice (visible result in about 4 rounds)

Goal: `nyancc -ffreestanding -nostdlib -target 386 -o prog prog.c` runs under
`qemu-i386` and prints a result computed with `int`, `long long`, `double`, a
struct (copied and returned through a pointer), and a variadic callee;
`nyancc -c -target 386` objects pass `readelf` and `objdump32`.

Steps (fallback pointer representation, no nyanjit change):
1. S0 (script, test fixes).
2. S1 minimal: only `stddef.h`, `stdint.h`, `stdarg.h`, `limits.h`, `stdbool.h`
   made ILP32 clean (no library C needed for a freestanding program that makes
   system calls through `__nyancc_syscall`... which is a library function: the
   slice calls the `syscall` built-in or an `extern long __nyancc_syscall()`
   provided by nyanjit `OpSyscall`; check how `exit.c` ties it).
3. S2: gate removal, `intLowerer.word`, 64-bit zero-extended pointers
   (`ParamBits(64)`) with `Load32`/`Store32` for memory-resident pointers, plus the
   exhaustive-switch commit for the paths touched; arithmetic on `long long` is
   native pair code.
4. S4: ELF32 `-c` writer (REL, `R_386_32`, `R_386_PC32`), `_start`, freestanding
   link with `x86_64-linux-gnu-gcc -m32 -nostdlib -static` or direct `ld -m elf_i386`.
5. S3 subset: scalar arguments, `long long`, `double` through nyanjit; struct
   return via hidden pointer (nyancc-side caller adapter, ret-4 handled by
   adapter); varargs callee through `va_list` as pointer.

Verification: `readelf -h` says `ELF32`, `Intel 80386`; `objdump32 -dr` shows
`R_386_32` and no `rex`/SSE-pair sequences beyond `long long` arithmetic;
`qemu-i386 ./prog` exit code and output; byte-identical `-c` output for amd64
and arm64 for the whole corpus; a differential run against `cc32 -m32 -O1
-msse2 -mfpmath=sse` on the same file.

What blocks it today: (1) `lowering.go:78-80` (trivial), (2) the ELF writer is
ELF64/RELA only (`object_elf.go:62-110,342`), (3) no 386 `_start`, (4) the
word-width idioms of section 1.3, (5) nyanjit cannot build 32-bit pointer
values from a 64-bit host (N1; the slice uses the slow fallback).

## 7. Decisions needed from the user

* **D1** i386 development packages: download `libc6-dev-i386-cross`,
  `libc6-i386-cross` (arm64 ports packages, no root, into `~/.cache`, like the
  amd64 script). I assume yes; say if not.
* **D2** vienne: use it for real-hardware i386 runs? Needs OK, and `gcc-multilib`
  or `libc6-dev-i386` installation needs explicit approval. Without it QEMU
  covers everything but asynchronous-signal timing.
* **D3** bao: (a) apply the 4-site fix above to the user's bao module (I will not
  edit it, only report); (b) decide whether `.syso`/`bao build` for linux/386 is wanted
  (a bao feature: platform table, ELF32 translation, PureGo on 386 with no struct by value).
* **D4** `time_t`/`off_t` width on 386: glibc's default (32-bit time_t, `_TIME_BITS=32`:
  ABI compatible with a distro libc, Y2038 limited) versus 64-bit (needs
  `_TIME_BITS=64` and the `__*time64` symbols, glibc >= 2.34). Default
  proposal: match glibc's default ABI, add the 64-bit variant later.
* **D5** nyanjit requests N1 (blocking, please approve the constructor signature in
  its session before S2 step 2), N2 (optional), N3, N4.
* **D6** object model: non-PIC objects linked `-no-pie`/static, TLS via `R_386_TLS_LE/IE`
  for executables and a GD accessor for objects; no `-fPIC` and no shared libraries
  on 386 in this plan. Say if shared objects must be supported (needs a nyanjit PIC
  mode: the `Reloc386Immediate` loads are absolute).
* **D7** FP semantics: SSE2 baseline (FLT_EVAL_METHOD 0) accepted as an
  implementation-defined difference from gcc's default 386 ABI; and `long
  double` computed in x87 helpers (80-bit) as on amd64.
* **D8** `__alignof__(long long)` GNU quirk (8 versus `_Alignof` 4): mimic gcc
  exactly in gnu23 mode, or document the difference.
* **D9** scope: confirm riscv64/loong64/ppc64le generated output remains out of
  scope, and that a 386 `-fsyntax-only`/`-E` front-end-only path stays supported
  as it is today.
* No new exported identifier is planned by S0-S8 other than possibly none in
  nyancc; if `-target 386` needs a `Config` field, present the signature first
  (project rule).

## 8. Top risks

1. **R1** Silent fall-through of 386 into arm64 branches in `if amd64 {...} else {...}`
   code (1.7): a wrong-code risk without a diagnostic. Mitigation: S2 step 1.
2. **R2** The pointer-width refactor touches about 420 lines across about 45 files; a
   missed `Load64` that means "pointer" reads 8 bytes where 4 exist: a
   data-dependent corruption, not a compile error. Mitigation: a lowering-time
   assertion `loadWord` width vs `Target`, a grep gate, and 386 tests that run
   both directions with canaries next to every pointer.
3. **R3** N1 not available or delayed: the fallback (64-bit zero-extended pointers) is correct but
   slow and cannot build `setjmp`/`FrameAddress`; the project would have two pointer
   representations for a while.
4. **R4** Struct-return callee-pop (`ret $4`) and `st(0)` returns in hand-made adapters:
   a stack imbalance kills the process at a later, unrelated call. Mitigation: the
   1000-call balance test in S3.
5. **R5** Hosted ABI structs (`FILE`, `sigset_t`, `siginfo_t`, `ucontext_t`, `fenv_t`,
   `mtx_t`, `time_t`) copied from glibc's headers: size mismatches are silent until
   libc writes past an object. Mitigation: E1 and a `_Static_assert` per type
   generated from the dev headers.
6. **R6** QEMU user-mode fidelity and speed for 386 (signals, `set_thread_area`, atomics
   `CMPXCHG8B`, self-modifying/ JIT code with `mprotect`): some tests may need real
   hardware (vienne) or will be too slow; the Go runtime under qemu-i386 is heavy.
7. **R7** gcc `-m32` default x87 FP (`FLT_EVAL_METHOD 2`, extended intermediate precision) versus
   nyanjit SSE2: differential tests disagree on `float` expressions unless the oracle is
   run with `-msse2 -mfpmath=sse`; `long double` and `-ffp-contract` still differ in places.
8. **R8** Non-PIC only: hosted executables must link `-no-pie`; distro toolchains default
   to PIE, and no shared object or `.syso` can be produced (bao also lacks linux/386).
9. **R9** Library C portability beyond layout: `unsigned long`/`long long` mixes
   (`c23_strto.c`, scanf, unwind chain pointers cast to `unsigned long long`) can hide
   ILP32 bugs only visible at runtime; also 64-bit constants like the context magic.
10. **R10** Cost: the plan touches nearly every subsystem; a long period where the tree
    supports 386 only partly (objects but no JIT, no syso). Mitigation: keep 386 behind
    the `newIntTarget` gate per capability (`-c` first), documented status in
    IMPLEMENTATION_DEFINED.md.

## 9. Totals

| Stage | Rounds |
| --- | --- |
| S0 tooling | 0.5 to 1 |
| S1 headers and library C | 2 to 3 |
| S2 word-width refactor | 4 to 6 |
| S3 call ABI | 3 to 4 |
| S4 ELF32, link | 3 to 4 |
| S5 setjmp/context/unwind/signal | 2 to 3 |
| S6 JIT on 386 | 2 to 3 |
| S7 Go asm (syso excluded) | 2 to 3 |
| S8 tests and fuzzers | 2 (spread) |
| Reviews and fix-ups | 3 to 4 |
| **Total** | **about 24 to 33** (first slice about 4 to 5) |
