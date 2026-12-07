# nyancc command line

`nyancc` follows the gcc and clang command line closely. The parser is our own (`cli.go`, table driven, no `flag` package) and is exported so an embedding program can reuse it:

```go
cfg, inv, err := nyancc.ParseArgs(os.Args[1:])   // *Config, *Invocation, *OptionError
opts, search := cfg.UnitOptions("a.c", warn)      // SourceOptions for one file on disk
```

`Config` (`config.go`) is the single source of truth for how a unit is compiled (target, standard, environment, ABI, macros, include search, feature flags, warning policy, diagnostics, limits). `Invocation` holds the driver-only part: mode, inputs, output, program arguments, link, `-M` and emit options. `Config.Args()` writes a Config back as arguments (`ParseArgs` of them gives an equal Config). `Config` will move with the frontend (docs/PLAN-frontend-library.md).

## Modes

| Command | What it does |
|---|---|
| `nyancc [options] a.c ... [-- arg ...]` | Compile and run `main` in this process (JIT). `argv[0]` is the first input. nyancc specific: gcc would link `a.out`. |
| `-c` | One relocatable object per input, `<input base>.o` in the current directory (like gcc), or `-o FILE` for a single input, `-o -` for standard output. |
| `-o FILE` (no `-c`) | Compile and link a Linux executable with the system compiler driver (`-cc`). |
| `-E` | Preprocess only (see below), to standard output or `-o FILE`. |
| `-fsyntax-only` | Compile fully and discard the object (there is no cheaper check yet). |
| `-M`, `-MM` | Write the Makefile rule instead of compiling (implies `-E`). |
| `-MD`, `-MMD` | Compile (`-c`, `-o`, `-fsyntax-only`) and write the rule to `-MF FILE`, else `<output or input base>.d`. |
| `-emit-raw`, `-emit-object`, `-emit-go-asm PKG`, `-emit-go-decl PKG`, `-emit-go-layout PKG`, `-emit-syso PKG DIR` | nyancc specific outputs (unchanged; see `--help`). `-emit-object` writes one object for all inputs to standard output and does not combine with `-o`. |

`-S` is rejected: nyancc has no assembly output (`-c` for an object, `-emit-go-asm` for Go assembly). A command with `-c` and `-E`/`-fsyntax-only` follows the latter (as gcc); `-c` with `-emit-*` is an error.

`--` ends the options. With no input before it, the rest are inputs (gcc); otherwise they are the program's arguments (run mode only, an error elsewhere). `-` is standard input (name `<stdin>`). `@file` reads arguments from a file: white space separates, `'...'` and `"..."` group, a backslash quotes the next character, files nest up to 16 deep; an unreadable `@file` stays a literal argument. Not expanded after `--`.

`-o -` writes to standard output. A missing `-o` operand is an error, `-ofile` and `-o file` both work.

## Exit status and messages

Option errors print `nyancc: error: <message>`. Status 1: unrecognized or unsupported option (`unrecognized command-line option '-foo'`, with `; did you mean '-bar'?` for a near miss), a compile error, an unreadable input. Status 2: misuse (missing operand, no input files, conflicting options); it also prints `Try 'nyancc --help'`. Compile diagnostics keep the existing `nyancc: file:line:col: message` form (the library's text); there is no gcc-style `error:` label on them and `-fdiagnostics-*` other than `-fdiagnostics-color` is not accepted.

## Options

Status: **honoured**, **ignored** (accepted, no effect, documented here), **rejected** (error).

| Option | Status | Notes |
|---|---|---|
| `-c`, `-o`, `-E`, `-fsyntax-only`, `-x c`, `-x none`, `-` | honoured | `-x` other languages rejected; `-x` is validated but every input is C (so `-x none` is a no-op) |
| `-S` | rejected | no assembly output |
| `-D N[=V]`, `-DN`, `-U N`, `-UN`, `-undef`, `--define-macro`, `--undefine-macro` | honoured | command-line order; docs/IMPLEMENTATION_DEFINED.md "Predefined macros" |
| `-I`, `-iquote`, `-isystem`, `-idirafter`, `--include-directory`, `-nostdinc`, `-include FILE` | honoured | quoted: current file's directory, `-iquote`, `-I`, `-isystem`, nyancc headers, `-idirafter`; angle brackets skip the first two. `-include` file is looked up in its own directory, not the include path, and included before line 1 after the macro options. `-I-` not supported. `--sysroot` does not add header directories. Headers found under `-isystem`, `-idirafter` or in nyancc's own set are system headers: they may redefine a macro with a different replacement list (the new one wins, silently, as in gcc; glibc's `<math.h>` and nyancc's `<float.h>` both define `INFINITY`), while the same redefinition in other files is an error. `#include <stdc-predef.h>` is a no-op wherever a copy is found (compiler-owned, as in gcc). |
| `-std=c23`, `c2x`, `iso9899:2024`, `gnu23`, `gnu2x` (and `--std=`) | honoured | `gnu23` enables the GNU extensions nyancc implements: named variadic macro parameters (`rest...`), the alternate keywords (`__inline__`, `__restrict`, `__signed__`, `__const`, `__volatile__`, `__typeof__`, `__alignof__`, `__extension__` dropped), zero-length arrays (`T x[0]`, a flexible array member), a flexible-array structure as the last member of a structure, extra `;` between external declarations, statement expressions `({ ...; value; })`, the implicit conversion between a function pointer and `void *` (warning `function-pointer-to-void`) and the layout-only `__int128_t`/`__uint128_t`; `c23` rejects them. `c23` defines `__STRICT_ANSI__` (as gcc), `gnu23` does not; together with `_GNU_SOURCE`, `_DEFAULT_SOURCE`, `_POSIX_C_SOURCE` and `_XOPEN_SOURCE` it decides which POSIX and GNU names the bundled headers declare (docs/IMPLEMENTATION_DEFINED.md, "Feature test macros"). With glibc's headers (`-isystem /usr/include -isystem /usr/include/<triple>`) use `gnu23`: Linux's uapi headers need it |
| `-std=c89`...`c17`, `c2y`, `gnu89`...`gnu17`, `-ansi` | rejected | the frontend implements C23 only; it does not pretend |
| `-ffreestanding`, `-fhosted` | honoured | default hosted, except `-emit-raw` (freestanding) |
| `-fucontext-no-sigmask`, `-funwind-longjmp`, `-fblunt-setjmp-memory` | honoured | |
| `-fasynchronous-unwind-tables`, `-funwind-tables`, `-fno-asynchronous-unwind-tables`, `-fno-unwind-tables` | honoured | call frame information (`.eh_frame`) of ELF objects (`-c`, `-emit-object`, `-o`, the Go system-stack object; arm64, amd64 and 386): on by default as in gcc on Linux, so `backtrace()`, `_Unwind_Backtrace`, gdb and perf walk through nyancc frames; the `-fno-` forms leave the section out, the plain forms turn it on again, the last one on the command line wins. nyancc's tables are exact at every instruction, so the four spellings mean the same. `-o` also asks the linker for `--eh-frame-hdr` (hosted and `-nostdlib`). No effect on `-emit-go-asm`, `-emit-raw` and `-emit-syso`, which never carry the section. docs/IMPLEMENTATION_DEFINED.md, ".eh_frame" |
| `-fsigned-char`, `-funsigned-char` (and `-fno-unsigned-char`, `-fno-signed-char`, their opposites) | honoured | plain `char` signedness for the sources of this command; the last one wins, as in gcc. Default per target: unsigned on arm64, riscv64, ppc64le; signed on amd64, 386, loong64. Honoured in every mode (run, `-c`, `-o`, `-emit-*`); `__CHAR_UNSIGNED__`, `CHAR_MIN`, `'\xe9'` and every `char` conversion follow it. The bundled library is not affected. docs/IMPLEMENTATION_DEFINED.md, "Plain char" |
| `-fmax-include-depth=N` | honoured | default 100 |
| `-fmax-source-bytes=N` | honoured | nyancc specific; default 256 MiB per source file |
| `-fdiagnostics-color[=auto\|always\|never]`, `-fno-diagnostics-color`, `-fcolor-diagnostics`, `-fno-color-diagnostics` | ignored | stored in `Config.Color`; output is never colored |
| `-target T`, `-target=T`, `--target=T`, `--target T` | honoured | `arm64`, `amd64`, `386` (alias `i386`, `i686`; `-c` objects and `-o` executables, freestanding (`-ffreestanding -nostdlib`) or hosted against glibc's i386 libc (`-no-pie`, `-cc` a `gcc -m32` driver, `-isystem` glibc's i386 headers for the POSIX headers nyancc does not bundle); docs/IMPLEMENTATION_DEFINED.md "386 (ILP32) code generation"; `long double` (x87), `_Thread_local`, VLA/`alloca`, setjmp, the context functions and the unwind chain (`try`, clean-up, `defer`, `-funwind-longjmp`) work, hosted and freestanding; the JIT and the Go outputs are rejected with `not yet supported on 386`), `riscv64`, `loong64`, `ppc64le`, or a GNU triple (`aarch64-linux-gnu`, `x86_64-pc-linux-gnu`, `riscv64-unknown-linux-gnu`, `loongarch64-linux-gnu`, `powerpc64le-linux-gnu`, `i686-...`); a non-Linux OS or unknown architecture in a triple is rejected. Only with a mode that does not run the program (as before). |
| `-abi c\|go`, `-abi=go` | honoured | |
| `-w` | honoured | no warnings |
| `-W<name>`, `-Wno-<name>`, `-Werror`, `-Wno-error`, `-Werror=<name>`, `-Wno-error=<name>` | honoured | stable names: `cpp` (#warning), `deprecated-declarations`, `unused-result` (nodiscard), `backslash-newline-at-eof`, `pragmas`, `nyancc-extension`, `try-unreachable-catch`, `function-pointer-to-void` (GNU: function pointer converted to or from `void *`, -std=gnu23 only). A promoted warning is printed as `error: ... [-Werror=name]` and fails the command before any output is written. |
| `-Wall`, `-Wextra`, `-Wpedantic` and every other unknown `-W...` / `-Wno-...` | ignored | every warning nyancc has is on already; unknown names are not an error (gcc does the same for `-Wno-*`) |
| `-pedantic`, `-pedantic-errors` | ignored / honoured | adds no warnings; `-pedantic-errors` makes `nyancc-extension` an error |
| `-Wl,a,b`, `-Xlinker x`, `-l`, `-L`, `-static`, `-nostartfiles`, `-nodefaultlibs`, `-rdynamic`, `-pie`, `-no-pie`, `-s`, `-cc DRIVER`, `-sysroot`/`--sysroot=` | honoured with `-o` | passed to the link driver in command-line order; ignored with `-c`, `-E`, `-fsyntax-only`; an error in run and `-emit-*` modes |
| `-nostdlib` | honoured with `-o` | static freestanding executable; ignored with `-c`: the object has no `_start` glue, use `-o`. With `-target 386` it needs `-cc` (or a multilib `cc` on amd64 hosts): the link step is `cc -m32 -no-pie -static -nostdlib` |
| `-shared`, `-static-pie`, `-symbolic` | rejected | |
| `-Wa,...` | ignored | no assembler |
| `-Wp,...` | rejected | |
| `-O`, `-O0`..`-O3`, `-Os`, `-Og`, `-Ofast`, `-Oz` | ignored | one optimization level |
| `-g`, `-g0`..`-g3`, `-ggdb`, `-gdwarf-N`, any `-g...` | ignored | no debug info |
| `-m64`, `-march=`, `-mtune=`, `-mcpu=`, `-mabi=` | ignored | `-m64` is what nyancc generates |
| `-m32`, `-mx32`, `-m16`, any other `-m...` | rejected | |
| `-pipe`, `-pthread`, `-Qunused-arguments` | ignored | `-pthread` is added to a link anyway |
| `-v`, `--version`, `-version`, `--help`, `-h`, `-dumpmachine`, `-dumpversion` | honoured | `-v` prints the version on stderr and goes on |
| `-M`, `-MM`, `-MD`, `-MMD`, `-MF`, `-MT`, `-MQ`, `-MP` | honoured | rule per input; headers are the files read through `#include` (not `#embed`); the embedded nyancc headers are not listed; `-MM`/`-MMD` leave out `-isystem`/`-idirafter` files; `-MG` ignored |

`-f` options accepted and ignored (each also as `-fno-...`): `strict-aliasing`, `wrapv`, `common`, `omit-frame-pointer`, `pic`, `PIC`, `pie`, `PIE`, `stack-protector[-all\|-strong\|-explicit]`, `exceptions`, `function-sections`, `data-sections`, `ident`, `builtin`, `plt`, `semantic-interposition`, `lto`, `fat-lto-objects`, `delete-null-pointer-checks`, `math-errno`, `fast-math`, `inline`, `inline-functions`, `caret-diagnostics`, `show-column`, `stack-clash-protection`, `cf-protection`, `strict-overflow`, `trapping-math`, `keep-inline-functions`, `merge-constants`, `unroll-loops`, `tree-vectorize`, `pipe`; with a value: `visibility=`, `lto=`, `cf-protection=`, `debug-prefix-map=`, `stack-protector-*`, `max-errors=`, `message-length=`, `tls-model=`, `stack-check=`. Rejected: `-ftrapv`, `-fopenmp`, `-fsanitize=*`, `-fprofile-*`, `-fshort-enums`, `-fpack-struct`. Any other `-f...` is an unrecognized option.

Inputs: C sources of any file name. Objects, archives, shared libraries, assembly and C++ files (`.o .a .so .s .S .cc .cpp .cxx .C .m`) are rejected unless `-x c` came first; linking existing objects is not supported.


## Differences from gcc and clang

- No `-c`/`-o`: the program runs in-process; there is no implicit `a.out`.
- `-emit-*` and `-layout`, `-cc`, `-ld`, `-linux-system-library`, `-go-system-stack`, `-abi` are nyancc's own.
- `-E` prints tokens without line markers (like `gcc -E -P`): one output line per source line of the first token that changed it, a space where the source had one, inside a macro expansion or where two tokens would fuse; comments are gone; `#pragma` lines are not kept. It is meant for reading and for `-M`, not for feeding another compiler.
- `-MT` replaces the default target as in gcc, `-MQ` also escapes `$`.
- Warnings are all on; `-Wall` and friends do not add any, and the name list above is nyancc's, not gcc's. `-Werror` fails the command after compiling, before output is written (gcc also does not leave an object).
- Accepted-but-ignored options are listed here; nothing else is silently ignored.
- `-D` of a name the standard forbids (`__STDC_VERSION__`) is an error, not a warning.
- Source names in diagnostics and `__FILE__` are `source/<basename>` (TODO.md).
