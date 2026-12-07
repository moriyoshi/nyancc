# Real-world code survey (2026-12-07, round 2 2026-12-08)

What nyancc does with real C, and how large the stack frames of its objects are. The frame data decided how to treat frames over 4 KiB in `ContextExternal` objects before nyanjit probed them (it does now; see "Recommendation").

## Inputs

| Code | Version and source | Check |
|---|---|---|
| SQLite amalgamation | 3.54.1, `sqlite-amalgamation-3540100.zip` from sqlite.org | SHA3-256 `92281c86e2957f9b9305890f9ac04204caa7b677cc868dc326d942689df28e30` (equals the published value) |
| PostgreSQL | 17.12, `postgresql-17.12.tar.bz2` from ftp.postgresql.org | SHA-256 `9cf136a703d8ee2f83465c43be4e9e8e7930c82b0bfba13be7e2537be769ac55` (equals the published `.sha256`) |
| zlib, libpng, libjpeg, lcms2 | the copies bundled in Wine 11.22 `libs/` (local, not pristine) | none; xml2 there is Windows-configured (`win32config.h`) and was dropped; `zutil.c` needs a `gzguts.h` the copy lacks |

Postgres was configured out of tree (`configure --without-readline --without-zlib --without-icu --without-openssl`), then `make -C src/backend generated-headers` and the generated sources (`gram.c`, `scan.c`, `bootparse.c`, `repl_gram.c`, `syncrep_gram.c`, `jsonpath_gram.c`, `guc-file.c`, `fmgrtab.c`, `kwlist_d.h`, `pg_config_paths.h`). Nothing else was built with gcc.

## Method

Round 1 (2026-12-07 morning) needed a scratch shim; round 2 (this one, 2026-12-08) removed it by fixing nyancc. The command now is

```
nyancc -c -target arm64|amd64 -std=gnu23 -D_GNU_SOURCE \
       -idirafter /usr/include/aarch64-linux-gnu -idirafter /usr/include \
       -I<generated> -I<src/include> -o X.o X.c
```

(`-idirafter`: nyancc's headers first, glibc for the rest; `-isystem /usr/include -isystem /usr/include/aarch64-linux-gnu` works as well and makes glibc's headers win, see below). Nothing else: no scratch header, no empty `stdc-predef.h`. amd64 objects were compiled against the arm64 glibc `bits/` headers (no x86 glibc headers on the host), so record layouts that come from glibc differ slightly from a real amd64 build.

Postgres `pg_config.h` (generated on this arm64 host by gcc) had edits in the scratch build directory in round 2, because nyancc implemented none of what they select (the built-in ones are removed again in round 3 below; `HAVE_COMPUTED_GOTO`, `HAVE_SPINLOCKS`, `PG_INT128_TYPE`, `ALIGNOF_PG_INT128_TYPE` and `USE_ARMV8_CRC32C_WITH_RUNTIME_CHECK` remain): `HAVE__BUILTIN_BSWAP16/32/64`, `_CLZ`, `_CTZ`, `_POPCOUNT`, `_CONSTANT_P`, `_FRAME_ADDRESS`, `_OP_OVERFLOW`, `_TYPES_COMPATIBLE_P`, `_UNREACHABLE` (no `__builtin_*`), `HAVE_GCC__ATOMIC_INT32_CAS`, `_INT64_CAS` and `HAVE_GCC__SYNC_*` (no `__atomic_*` and `__sync_*` builtins), `HAVE_COMPUTED_GOTO` (no `&&label`), `HAVE_SPINLOCKS` (follows from the atomics), `PG_INT128_TYPE`, `ALIGNOF_PG_INT128_TYPE` (no `__int128`), `USE_ARMV8_CRC32C_WITH_RUNTIME_CHECK` (ARM CRC intrinsics). Two earlier edits are gone: `HAVE__STATIC_ASSERT` (its expression form is a statement expression, now supported) and `#define restrict __restrict` (the keyword alias works).

Frames: nyanjit's compile API exposes no frame size today (`Unit.FrameTable` is only designed, nyanjit `cfi-20261207`), so prologues were decoded: `aarch64-linux-gnu-objdump -d` (`sub sp, sp, #imm [lsl #12]`, pre-indexed `stp/str [sp, #-N]!`, `mov x16, #imm; sub sp, sp, x16`) and, for amd64, a scratch Go tool using `debug/elf` and `golang.org/x/arch/x86/x86asm` (`sub rsp, imm`, `push`). nyancc places functions that use `setjmp`/unwind scopes in the section `nyancc_text`; `go tool objdump` reads only `.text` and decodes those as garbage, so it must not be used for them (the tool reads the symbol's own section). The tools live in the survey scratch directory, not in the product. Counting: one entry per source function (its entry, `$body$` and `$frame$` symbols summed); the nyancc runtime library symbols (`$nyancc$lib$*`, `c:*`, `$N$name` with N>0) are dropped, and a `(name, frame)` pair seen in several objects (static inline helpers) counts once.

## What compiled

| Code | arm64 | amd64 |
|---|---|---|
| SQLite 3.54.1 amalgamation, `SQLITE_OS_OTHER=1 SQLITE_THREADSAFE=0 SQLITE_OMIT_LOAD_EXTENSION SQLITE_OMIT_WAL SQLITE_OMIT_AUTOINIT`, bundled headers only (`-std=c23`) | compiles (1.5 s) | compiles |
| SQLite, default configuration (unix VFS, threads, WAL, extensions), `-std=gnu23`, glibc headers through `-idirafter` or `-isystem`, no `-D_GNU_SOURCE` (SQLite defines `_XOPEN_SOURCE 600` itself) | compiles (1.9 s) | compiles (2.1 s) |
| PostgreSQL 17.12 backend, `src/common`, `src/port` (845 files; excluded: OpenSSL, GSSAPI, LLVM JIT, libpq, Windows, SIMD variants, include-only fragments `regc_*.c`, `like_match.c`, contrib `levenshtein.c`, Unicode tables, standalone tools) | 844 of 845 | 835 of 845 (844 with `-U__x86_64__ ...`) |
| zlib | 13 of 14 | 13 of 14 |
| libpng | 14 of 14 | 14 of 14 |
| libjpeg | 42 of 42 | 42 of 42 |
| lcms2 | 21 of 21 | 21 of 21 |

The zlib, libpng, libjpeg and lcms2 rows are those of round 1 (not rerun).

The Postgres `gram.c` (`base_yyparse`), `scan.c`, `fmgrtab.c`, `ExecInterpExpr` and `heap_page_prune_and_freeze` all compile. Each file takes 0.1 to 0.5 s.

### Round 2: what each step bought (Postgres file set, arm64 / amd64 files compiled)

Each row is a complete run of the 845 files with the nyancc built after that step; "shim" is the round-1 scratch tooling.

| Step | Change | arm64 | amd64 | Tooling still needed |
|---|---|---|---|---|
| 0 | round 1 baseline | 841 | 832 | `posix_extra.h` and empty `stdc-predef.h` in `-isystem`, `HAVE__STATIC_ASSERT` off |
| 1 + 2 | `<time.h>` clocks and the POSIX/GNU names in the bundled headers (feature test macro rule) | 841 | 832 | empty `stdc-predef.h` only |
| 3 + 5 | compiler-owned `<stdc-predef.h>`, glibc's `FILE`, `siginfo_t`, `struct sigaction`; `__uint128_t`; `SIGPWR`; function pointer to `void *` | 844 | 835 | none |
| 4 | statement expressions, `HAVE__STATIC_ASSERT` and `restrict` edits dropped | 844 | 835 | none |
| final | the same, with the temporary `large-frame` check (landed and removed 2026-12-08, see "Recommendation"): `createdb` was refused on arm64 | 843 (844 without the check) | 835 | none (`-Wno-error=large-frame` while the check existed) |
| final, `-isystem` form | glibc's headers win over the bundled ones (arm64 only) | 843 (the same two files) | not run | none |

Step 1 and 2 alone did not change the counts: the shim had already declared those names; what changed is that the shim is gone. Step 3 removed `stdc-predef.h`, and step 5 fixed `reloptions.c`, `fmgr.c` and `pmsignal.c`.

### Round 3: GNU built-ins (2026-12-08)

The GNU built-ins (`__builtin_*`, `__atomic_*`, `__sync_*`, `__has_builtin`; docs/IMPLEMENTATION_DEFINED.md, "GNU built-ins") remove the `pg_config.h` edits that only existed because they were missing. Same 845 files, same command (`-std=gnu23 -D_GNU_SOURCE -idirafter ...`), serial runs of one binary; "before" is that binary with the scratch `pg_config.h` of round 2, "after" restores the lines named.

| Configuration | arm64 | amd64 |
|---|---|---|
| before: all scratch edits | 843 | 835 |
| after: `HAVE__BUILTIN_BSWAP16/32/64`, `_CLZ`, `_CTZ`, `_POPCOUNT`, `_CONSTANT_P`, `_FRAME_ADDRESS`, `_OP_OVERFLOW`, `_TYPES_COMPATIBLE_P`, `_UNREACHABLE`, `HAVE_GCC__ATOMIC_INT32_CAS`, `_INT64_CAS` and `HAVE_GCC__SYNC_*` restored; `HAVE_SPINLOCKS` still off | 843 (the same two files) | 834 (`createdb` only, see below; 835 with `-Wno-error=large-frame`) |
| after, and `HAVE_SPINLOCKS` restored too | 463 | 454 |
| SQLite 3.54.1 default configuration, `-std=gnu23`, glibc headers through `-idirafter` | compiles (1.4 s) | compiles (1.4 s) |

What the restored lines do: the `HAVE__BUILTIN_*` ones are used (`c.h`, `pg_bitutils.h`, `common/int.h` use `__builtin_clz`, `ctz`, `popcount`, `bswap*`, `*_overflow`, `constant_p`, `types_compatible_p`, `unreachable`, `frame_address`), and `pg_bitutils.c` and every file including them compile. `HAVE_GCC__ATOMIC_*` and `HAVE_GCC__SYNC_*` are accepted but not used: `src/include/port/atomics.h` and `storage/s_lock.h` select their gcc paths with `#if defined(__GNUC__) || defined(__INTEL_COMPILER)`, so without `__GNUC__` the built-ins are never reached.

- `createdb` on amd64 exceeded the 4096-byte frame limit of the temporary check (6,136 bytes, was 4,024): `HAVE__BUILTIN_CONSTANT_P` makes Postgres' `MemSet` take its inline-loop arm for constant lengths (each expansion is a block with its own locals; nyancc does not share frame slots between sibling blocks). The same code under gcc folds the test away. It compiled with `-Wno-error=large-frame`. It is the one file that regressed and is a consequence of the built-in being exact, not of its lowering.
- Restoring `HAVE_SPINLOCKS` loses 382 (arm64) and 391 (amd64) files at `s_lock.h:729`: `#error PostgreSQL does not have native spinlock support`. Spinlocks, and the atomics header with them, need `__GNUC__`. Defining `__GNUC__` (tried with `-D__GNUC__=12`) is a cascade of its own: glibc's headers then use `__attribute__((mode(...)))` (`sys/types.h:164`), which nyancc does not implement; `-D__INTEL_COMPILER=1` reaches the Postgres atomics headers and stops at `pg_attribute_aligned` (defined only under `__GNUC__`, `generic-gcc.h:108`) on arm64 and at the inline assembly `__asm__` of `arch-x86.h:114` on amd64. So the next blockers for the atomics are, in order: `__GNUC__` (a decision; see TODO.md), the `mode` attribute, `__asm__`, and (arm64) the `isb` spin-delay assembly of `s_lock.h`.
- Still edited in the scratch `pg_config.h`: `HAVE_COMPUTED_GOTO` (`&&label`, `goto *p`), `PG_INT128_TYPE` and `ALIGNOF_PG_INT128_TYPE` (`__int128` arithmetic), `USE_ARMV8_CRC32C_WITH_RUNTIME_CHECK` (ARM CRC intrinsics), `HAVE_SPINLOCKS`.

### Blockers

Postgres files remaining after round 2, with the first diagnostic:

| Files (arm64 / amd64) | Blocker | Kind |
|---|---|---|
| 0 / 9 | `include file "emmintrin.h" not found` (`jsonapi.c`, `wchar.c`, `tidstore.c`, `bgworker.c`, `procarray.c`, `predicate.c`, `backend_status.c`, `ascii.c`, `snapmgr.c`; `port/simd.h` selects SSE2 on `__x86_64__`) | no x86 intrinsic headers; design note below; workaround verified: `-U__x86_64__ -U__x86_64 -U__amd64__ -U__amd64` makes all nine compile (simd.h then takes the portable path) |
| 1 / 1 | `pg_get_line.c`: `setjmp invocation in an invalid context` for `if (p && sigsetjmp(...) != 0)` | by design (7.13.1.1 allows `setjmp` only as a whole controlling expression or compared with a constant); a source change (`if (p) { if (sigsetjmp(...)) ...`) fixes it |

Fixed in round 2 (round-1 blockers, in the ranked order): `clock_gettime` and the other POSIX/GNU names (118 files), statement expressions (11+), the missing-declaration group (30+), function pointer to `void *` (`reloptions.c`, `fmgr.c`), `SIGPWR` (`pmsignal.c`; `prctl` comes from glibc's `<sys/prctl.h>`), `stdc-predef.h`.

Round-1 friction, in ranked order (each would block every Postgres file; counts are first diagnostics over the 861 files of the first run, before any fix). All of it is fixed now except where said:

1. 236 files: `conflicting typedef of "sigset_t"` between nyancc's `<signal.h>` and glibc's `bits/types/sigset_t.h` (fixed, below).
2. 204 files: `expected ',' or ')' in macro parameter list` for GNU named variadic macro parameters (`MEMBERS...`) in Linux's `<linux/stddef.h>`, reached through `<sys/stat.h>` (fixed).
3. 118 files: `unknown identifier "clock_gettime"`: POSIX `<time.h>` (`clock_gettime`, `CLOCK_*`, `nanosleep`) was missing from nyancc's bundled `<time.h>` (fixed in round 2).
4. About 55 files: a structure whose last member is a flexible-array structure (`FormData_pg_index` and other catalog rows; GNU extension) (fixed).
5. 20 files: a stray `;` at file scope after a macro-generated declaration (`ts_locale.h`) (fixed).
6. 15+ files: GNU alternate keywords: `__signed__` (Linux `<asm-generic/int-ll64.h>`), `__restrict` (Postgres `restrict` macro), `__inline__`, `__const__`, `__typeof__`, `__extension__` (fixed).
7. 11+ files: GNU statement expressions `({ ... })` (Postgres `StaticAssertExpr`); supported in round 2.
8. glibc `<stdio.h>`/`<syslog.h>` `__gnuc_va_list` (2 files; fixed in `<stdarg.h>`), glibc `siginfo_t` clash with nyancc's (fixed), zero-length arrays `T x[0]` in `<bits/fcntl-linux.h>` (all files that include `<fcntl.h>`; fixed).
9. Library gaps in the bundled headers, one file each to a handful: `strlcpy`/`strnlen`/`strchrnul`/`explicit_bzero`/`strsignal`/`strerror_r` (GNU `char *` form), `popen`, `fseeko`, `unsetenv`, `isascii`, `realpath`, `random`, `locale_t` and `*_l` functions.
10. `__attribute__` works (the older `TODO.md` note was stale).

## Fixes made (small, with tests)

All GNU extensions are enabled only by `-std=gnu23` (`SourceOptions.GNU`, set by `Config.Apply`); strict `-std=c23` still rejects them (`gnu_extensions_test.go` runs each probe in both modes).

- Named variadic macro parameters (`#define f(a, rest...)`).
- Alternate keywords `__signed`, `__signed__`, `__const`, `__const__`, `__volatile`, `__volatile__`, `__inline`, `__inline__`, `__restrict`, `__restrict__`, `__typeof`, `__typeof__`, `__alignof`, `__alignof__`; `__extension__` is dropped.
- Zero-length arrays `T x[0]` (treated as a flexible array member).
- A flexible-array structure as the last member of a structure.
- A stray `;` between external declarations.
- Headers (all modes): `<signal.h>` and `<ucontext.h>` share glibc's guards and names for `sigset_t` (`__sigset_t`, `__sigset_t_defined`) and `siginfo_t` (`__siginfo_t_defined`), so either header may come first; `<stdarg.h>` defines `__gnuc_va_list`.

### Round 2 (2026-12-08)

Same rule: GNU only with `-std=gnu23`. Details and the rules are in docs/IMPLEMENTATION_DEFINED.md ("GNU extensions", "Feature test macros", "glibc's own headers").

- Bundled `<time.h>`: `clockid_t`, `timer_t`, `struct itimerspec`, `CLOCK_*` (Linux values), `TIMER_ABSTIME`, `clock_gettime`, `clock_getres`, `clock_settime`, `clock_nanosleep`, `nanosleep`, `timer_*`, `asctime_r`, `ctime_r`, `strptime`, `tzset`, `tzname`; the library calls are bound to glibc through the hosted declaration list, which is now compiled with `_GNU_SOURCE`.
- POSIX and GNU names in `<string.h>`, `<stdio.h>`, `<stdlib.h>`, `<locale.h>`, `<ctype.h>`, `<wchar.h>`, `<wctype.h>`, by glibc's feature test macro rule (`headers/__nyancc_features.h`): strict `-std=c23` sees only the ISO names and now defines `__STRICT_ANSI__`; `-std=gnu23` is glibc's default (POSIX 2008 plus BSD and SVID: `strlcpy`, `explicit_bzero`, `tm_gmtoff`); `_GNU_SOURCE` adds `strchrnul`, `strerror_r` (GNU form), `strtod_l` and friends.
- glibc interplay: `<stdc-predef.h>`, `<setjmp.h>` and `<ucontext.h>` are compiler-owned; macros may be redefined by system headers (glibc `INFINITY`); `FILE`, `fpos_t`, `siginfo_t`, `struct sigaction`, `struct tm` match glibc member for member; `__int128_t` and `__uint128_t` exist as layout-only types for `<asm/sigcontext.h>`; `SIGIO`, `SIGPOLL`, `SIGPWR`, `SIGSTKFLT`.
- Statement expressions `({ ...; value; })` (`internal/frontend/stmt_expr.go`, `lower_stmt_expr.go`).
- A function pointer converts implicitly to and from `void *` with the warning `function-pointer-to-void` (gnu23 only).

### x86 intrinsic headers: design note

Postgres includes `<emmintrin.h>` only from `src/include/port/simd.h` (`#if defined(__x86_64__)`); it uses `__m128i` as `Vector8` and `Vector32` and nine intrinsics: `_mm_set1_epi8`, `_mm_set1_epi32`, `_mm_loadu_si128`, `_mm_or_si128`, `_mm_cmpeq_epi8`, `_mm_cmpeq_epi32`, `_mm_min_epu8`, `_mm_subs_epu8`, `_mm_movemask_epi8`. Nine of the 845 files reach it (amd64 only; on arm64 `__ARM_NEON` is not defined, so the portable branch is taken). Supporting it for real needs a 16-byte vector type (`__attribute__((vector_size(16)))`, element-wise operators, `__builtin_ia32_*` lowering to nyanjit vector operations or SSE2 encodings): a type kind in the front end, the vector operations in the lowering and nyanjit support for 128-bit values. That is a feature of its own, not trivial, so it is not done. A scalar `emmintrin.h` (a struct of 16 bytes with the nine functions as loops) would make Postgres compile and run correctly but slowly, and would give programs that use other intrinsics (`_mm_add_epi32`, `_mm_shuffle_epi8`, ...) a misleading header, so it is not recommended either.

`#define USE_NO_SIMD` is Postgres' own fallback for targets without SIMD, but it is not reachable from outside: `simd.h` tests `__x86_64__` first and includes the header before it looks at `USE_NO_SIMD`. The supported workaround, verified on all nine files, is to compile the file set as a target that has no SIMD branch: `-U__x86_64__ -U__x86_64 -U__amd64__ -U__amd64` (platform macros can be undefined, `-undef` would also drop `__linux__` and the data model macros). The objects are then the portable code, which is the same code the arm64 build runs. Inline x86 code in Postgres (`s_lock.h`, `arch-x86.h`) is already off here through `HAVE_SPINLOCKS` in `pg_config.h`.

## Frame sizes

Bytes of the stack adjustment in the prologue (saved registers, spill slots, locals, outgoing area). Median and p99 are over source functions; the Postgres amd64 file set has 13 fewer files than arm64.

| Code, target | functions | median | p99 | max | > 1 KiB | > 2 KiB | > 4 KiB | > 8 KiB | > 64 KiB |
|---|---|---|---|---|---|---|---|---|---|
| SQLite (reduced config), arm64 | 2,405 | 64 | 672 | 2,272 | 8 (0.33%) | 1 (0.04%) | 0 | 0 | 0 |
| SQLite (reduced config), amd64 | 2,405 | 40 | 760 | 2,456 | 8 (0.33%) | 1 (0.04%) | 0 | 0 | 0 |
| SQLite (default config), arm64 | see note | 64 | 640 | 2,336 | 8 (0.30%) | 1 | 0 | 0 | 0 |
| SQLite (default config), amd64 | see note | 40 | 648 | 2,520 | 8 (0.30%) | 1 | 0 | 0 | 0 |
| PostgreSQL 17.12, arm64 | 19,274 | 64 | 1,088 | **5,408** | 242 (1.26%) | 19 (0.10%) | **1 (0.01%)** | 0 | 0 |
| PostgreSQL 17.12, amd64 | 18,779 | 40 | 1,088 | 4,024 | 249 (1.33%) | 18 (0.10%) | 0 | 0 | 0 |
| zlib, arm64 / amd64 | 93 / 94 | 48 / 32 | 544 / 536 | 544 / 536 | 0 | 0 | 0 | 0 | 0 |
| libpng, arm64 / amd64 | 530 / 545 | 48 / 40 | 1,248 / 1,224 | 1,952 / 1,656 | 11 | 0 | 0 | 0 | 0 |
| libjpeg, arm64 / amd64 | 437 / 427 | 80 / 72 | 1,056 / 768 | 2,144 / 2,192 | 5 / 4 | 1 | 0 | 0 | 0 |
| lcms2, arm64 / amd64 | 1,087 / 1,091 | 48 / 40 | 1,408 / 1,368 | 1,408 / 1,496 | 17 | 0 | 0 | 0 | 0 |

The default-configuration SQLite counts are per emitted symbol (2,683 arm64, 2,715 amd64).

`sqlite3VdbeExec` compiles on both targets: 2,272 bytes (arm64) and 2,456 bytes (amd64) in the reduced configuration, 2,336 and 2,520 in the default one. Postgres: `createdb` 5,408 (arm64) and 4,024 (amd64); `PostgresMain` 832 (arm64); `ExecInterpExpr`, `heap_page_prune_and_freeze` and `base_yyparse` 224 / 216 bytes plus a large local area (see below); `core_yylex` 336 / 328; `exec_simple_query` 320.

### Largest frames

SQLite (arm64 / amd64): `sqlite3VdbeExec` 2,272 / 2,456; `sqlite3RunParser` 1,632 / 1,624; `sqlite3Pragma` 1,488 / 1,432; `sqlite3Update` 1,312 / 1,504; `sqlite3GenerateConstraintChecks` 1,296 / 1,264; `renderLogMsg` 1,296; `sqlite3_str_vappendf` 1,168 / 920; `sqlite3Select` 1,152 / 1,320; `sqlite3WhereCodeOneLoopStart` 1,008 / 1,208; `sqlite3Insert` 976 / 952. These have no large arrays: the frames are spill slots and saved registers of functions with hundreds of live values (the opcode loop, the parser actions).

Postgres arm64 (amd64 in brackets where it differs by more than 10%):

| # | Function | Bytes | Why |
|---|---|---|---|
| 1 | `createdb` | 5,408 [4,024] | spill slots: about 60 locals and call temporaries; its only arrays are two 16-element `Datum`/`bool` arrays; contains `PG_TRY` (`sigsetjmp`, every local lives in memory) |
| 2 | `parseNodeString` | 2,560 | one `if` chain over about 200 node types with their locals |
| 3 | `BeginCopyTo` | 2,384 [2,592] | spills |
| 4 | `replication_yyparse` | 2,352 | bison tables on the stack (`yyssa`, `yyvsa`) |
| 5 | `syncrep_yyparse` | 2,352 | same |
| 6 | `ATAddForeignKeyConstraint` | 2,208 | spills |
| 7 | `ExecuteTruncateGuts` | 2,192 | spills |
| 8 | `AggregateCreate` | 2,176 | spills |
| 9 | `writeTimeLineHistoryFile` | 2,160 | two `char path[MAXPGPATH]` (1,024 each) |
| 10 | `RemovePgTempFilesInDir` | 2,160 | `char rm_path[MAXPGPATH * 2]` |
| 11 | `ReplicationSlotDropPtr` | 2,128 | two `char[MAXPGPATH]` |
| 12 | `walkdir` | 2,128 | `char subpath[MAXPGPATH * 2]` |
| 13 | `OpenTemporaryFileInTablespace` | 2,112 | `char[MAXPGPATH]` arrays |
| 14 | `RemovePgTempRelationFiles` | 2,112 | same |
| 15 | `RemovePgTempRelationFilesInDbspace` | 2,112 | same |
| 16 | `RelationCacheInitFileRemoveInDir` | 2,112 | same |
| 17 | `pgarch_archiveDone` | 2,096 | same |
| 18 | `RelationCacheInitFilePreInvalidate` | 2,080 | same |
| 19 | `set_pglocale_pgservice` | 2,080 | same |
| 20 | `AlterSubscription` | 2,016 | spills |

The 2,000 to 2,200 byte group is the `MAXPGPATH` arrays: nyancc keeps locals up to 2,048 bytes in the frame and moves the area of a function whose locals exceed that into a probed block reserved by a trampoline (`lower_frame_storage.go`), so arrays can never make an unprobed frame larger than about 2 KiB plus spills. 115 Postgres functions (arm64) use that probed area (`BufferSync`, `ProcessUtilitySlow`, the bison parsers with their 8 KiB stacks, `XLogDecodeNextRecord`...); their body frame is small (176 for `BufferSync`), the area is probed, and the numbers above do not count it.

### Frames above 4 KiB

Out of about 22,000 distinct functions (Postgres 19,274, SQLite 2,405, the four libraries 2,100) on arm64 exactly one has a frame over 4 KiB (`createdb`, 5,408 bytes, 0.005%); on amd64 none does (the largest is 4,024, 72 bytes under). Nothing is over 8 KiB. The frame limit nyanjit itself applies in foreign code is one page, so this is where nyancc's spill-heavy code sits.

## Recommendation

The data is the "few" case: one function in about 22,000 (and in no function of SQLite, zlib, libpng, libjpeg or lcms2) exceeds 4 KiB, and large arrays never contribute because nyancc moves them into the probed area. Rejecting would break one real Postgres function on arm64 (`createdb`), and then only until the nyanjit probes landed.

Implemented, then removed (2026-12-08): option B, a named diagnostic `large-frame` (an error by default, `-Wno-error=large-frame`, `-flarge-frame-limit=N`) that decoded the arm64 and amd64 prologues of the emitted objects; it rejected `createdb` on arm64 (5,408 bytes) and nothing else. nyanjit then landed stack probes for every frame over 4,096 bytes in all contexts (commit 54501b6), which made the check moot, and it was deleted with its flag. `createdb` now compiles by default on both targets; its arm64 prologue probes at `sp - 4080` (`str xzr, [x17]`) before the single `mov sp, x17` (docs/IMPLEMENTATION_DEFINED.md).

Not recommended: A with a warning as the final default: a warning for one function in 22,000 is too rare to be read, and the failure it guards against (a frame that jumps over the guard page) is a silent memory-safety hole.

## Reproduce

`nyancc` (a build of cmd/nyancc), the sources and the configured Postgres tree are in the survey scratch directory; the loop (one `nyancc -c` per file of the list, first diagnostic into a TSV), the prologue decoders and the statistics script are there too and are not part of the repository. The commands are the ones of "Method". Round 2 ran the file set five times (steps 1 and 2, 3 and 5, 4, the final `-idirafter` and the final `-isystem` form).
