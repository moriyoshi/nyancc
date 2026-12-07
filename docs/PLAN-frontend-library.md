# Plan: publishing the frontend as an embeddable library

Status: proposal (2026-12-07); phases 1 to 4 are done (section 10). Phases 5 and 6 are not started. Decisions needing the user are marked **[decide]**.

## 1. Goal and non-goals

Goal: a Go module path that other programs import to preprocess, parse and type-check C23 (N3220) and read the result, without pulling in the code generator, the JIT, the Go-assembly and ELF emitters, the C runtime library or purego.

Uses it must serve:

- tools: binding generators (`extern "Go"`/cgo replacement), linters, formatters, symbol indexers, layout checkers (`GoLayoutCheck` already exists on the backend side);
- IDE/LSP servers: diagnostics with positions, macro expansion notes, hover types;
- compilers and analyzers: use nyancc's front end with a different backend (the nyancc backend itself is the first customer);
- tests and fuzzers: constant evaluation, layout queries, differential checks.

Non-goals (for the first release): a stable AST for every statement and expression form; round-trip source rewriting (tokens drop white space, comments are not kept); incremental parsing; a C++ front end.

## 2. Where the code stands

- One flat package `nyancc` of about 180 non-test files. About 70 import nyanjit, bao or purego; the front-end files do not (`preprocessor.go`, `parser.go`, `unit_parser.go`, `declarator.go`, `declaration_specifiers.go`, `constexpr.go`, `constant_*.go`, `unit_symbols.go`, `typeof.go`, `embed.go`, `c_type.go`, ...). The seam exists at file level.
- Everything the front end produces is unexported: `ppToken`, `cType`, `intExpression`, `intFunction`, `intObjectDecl`, `intTranslationUnit`, `cMember`, `constexprValue`. The lowering reads those fields directly (about 100 files).
- The public API (`CompileProgram`, `EmitObject`, `LowerSource`, ...) goes from source to code in one call. There is no "parse and stop" entry.
- Target knowledge is a string (`architecture`) plus package-level `targetIntType` (`integer_spike.go`) and a few other package variables (39). The sizes used by the front end are the target's, but the model is the 64-bit little-endian family; 386 does not build yet (TODO).
- Diagnostics are `error` values with "file:line:col: message" text; warnings go to a callback (`intTranslationUnit.warn`, `SourceOptions.Warning`). Macro-expansion notes are text.
- Headers: `StandardHeaders()` returns an `fs.FS` with the embedded freestanding headers; hosted library sources live in `library/` and are compiled with the program.

## 3. Target shape

```
nyancc/                      module root (backend + driver; keeps working)
  frontend/                  NEW, public: what an embedder imports
    cparse/                  Parse(sources, Config) (*Unit, Diagnostics)
    ctypes/                  Type, Member, Layout queries
    cpp/                     preprocessor-only API (tokens, expansion, includes)
    cconst/                  constant-expression values (int, float, complex)
  internal/frontend/...      the implementation, moved from the root package
  internal/lower/...         lowering, unwind, go_abi, emitters (stay private)
```

Module layout **[decide]**:

- A. One module, `nyancc/frontend/...`. Simple, but importing it pulls go.mod's requirements (nyanjit, bao, purego, x/sys, x/text) into the embedder's module graph even though the build excludes them. Go's module pruning keeps this cheap for go 1.17+ users but `go mod tidy` and vulnerability scanners still see them.
- B. Two modules: `nyancc/frontend` (requires only x/text) and `nyancc` (the compiler, requires the frontend). Cleanest for embedders, costs a `replace` during development and two version streams. Recommended, because the nyanjit `replace` already forces a workspace-style setup, so the cost is paid once.

Recommendation: B, with a `go.work` in the repo for development.

## 4. The public API (first cut)

Smallest useful surface, all in `frontend/cparse` unless noted:

```go
type Config struct {
    Target   Target            // arch, OS, char signedness, sizes; from an enum + overrides
    Std      Standard          // C23 (default); later C17 with a flag
    Hosted   bool
    Macros   []Macro           // -D/-U, ordered
    Include  []fs.FS           // search roots, in order; the embedded headers are one
    Warn     func(Diagnostic)  // nil: collected into Result
    Limits   Limits            // tokens, include depth, memory; defaults on
}

func Parse(ctx context.Context, name string, src []byte, cfg Config) (*Unit, error)

type Unit struct {
    Diagnostics []Diagnostic
    // read-only views
    Symbols   []Symbol                 // functions, objects, typedefs, enumerators, tags
    Lookup(name string) (Symbol, bool)
    Functions() iter.Seq[*Function]
    Macros()   []MacroDef              // final macro table, with positions
    Tokens()   []Token                 // preprocessed tokens with expansion chain
}

type Diagnostic struct {
    Severity Severity; Code string; Message string
    Pos Position; Notes []Note       // "in expansion of macro X", "previous declaration"
}
type Position struct { File string; Line, Col int; Offset int }
```

`frontend/ctypes`:

```go
type Type interface { Kind() Kind; Size() int64; Align() int; String() string; ... }
// Kinds: Void, Bool, Int(width, signed, rank), BitInt(n), Float(binary32/64/80), Complex,
//        Pointer, Array(len or VLA), Func(params, result, variadic), Record(struct/union, members, bitfields),
//        Enum(underlying, constants), Typedef, Atomic, Qualified
type Member struct { Name string; Type Type; Offset int64; BitOffset, BitWidth int; Align int }
```

Layout (size, alignment, member offsets, bit-field placement) is the first thing embedders want and is already target-correct and fuzzed against gcc, so it is the headline feature.

`frontend/cpp`: `Preprocess(name, src, cfg) (Tokens, error)`, token kinds, spelling, positions, expansion stack. Needed for tools that do not want the parser.

Statements and expressions: first release exposes function **signatures, declarations, types, constants, attributes** and the **list of calls/uses** per function, not a general statement AST. Reason: `intExpression` is a lowering-shaped tree (resolved registers, call sites, unwind scopes). Exposing it would freeze it. A faithful AST is phase 5 and is additive.

Attributes: standard `[[...]]` and `[[nyancc::...]]` are returned as `Attribute{Namespace, Name, Args []Token}` on declarations; the frontend validates the standard ones and the nyancc ones through a registered table so another backend can add its own namespaces.

## 5. Work phases

Each phase ends with the full suite green on arm64 and the amd64 run on vienne, and the root package still building.

1. **Carve the seam (no behaviour change).** Move the front-end files into `internal/frontend` as package `frontend` with exported names for the cross-package surface only where the lowering needs them. Mechanically: the lowering gets accessor methods on `cType`, `intFunction`, `intExpression`; fields stay unexported where possible. This is the largest and riskiest step (about 100 call sites); do it in slices (types, then constants, then declarations, then expressions) with the tests moving alongside. Test-only access uses `export_test.go`.
2. **Remove global state.** Fold `targetIntType` and the 39 package variables into a `Target`/`Session` value passed by the caller, so two units for two targets can be parsed in one process and in parallel (embedders will do this; the LSP case needs it). Add a race-detector test parsing amd64 and arm64 units concurrently. Replace `os.Getenv` reads in the front end (the blunt-setjmp one is lowering, so only check).
3. **Target model.** `Target` as data (sizes, alignments, char signedness, wchar, long double format, bit-field and packing rules, predefined macros from the in-progress `-D`/platform-macro work). Cover all six backend targets plus 386 (frontend only, since the 386 backend does not build); that unblocks 32-bit layout checks for embedders.
4. **Public API v0.** `frontend/cparse`, `ctypes`, `cpp`: signatures, declarations, types, constants, attributes, diagnostics with codes and notes, token and macro views. The compiler's own entry points switch to calling `cparse` plus lowering, so the API is used in production from day one. Document under `docs/` and add `Example` tests (go doc runnable).
5. **AST for statements and expressions** (optional, additive): a separate tree built from the front end's output, positions on every node, no lowering fields. Decide after v0 feedback.
6. **Stabilize and publish.** Tag `frontend/v0.1.0` (Go: v0 = no compatibility promise), CI for `go vet`, `staticcheck`, `go test -race`, an API check (`apidiff`) against the previous tag, and a fuzz job (parse arbitrary bytes must never panic or hang; the existing round-3 to 5 fuzzers keep running through the new API). Promote to v1 only after one release cycle with an external user.

## 6. Cross-cutting requirements

- **Safety on untrusted input.** Embedders will feed arbitrary sources: every limit (tokens, include depth, expansion size, nesting, memory per token, recursion) must come from `Config.Limits`, never panic, and honour `context.Context` cancellation inside the preprocessor and parser loops. The known quadratic cases (TODO.md) become documented limits first, fixes later. Add a byte-level fuzzer for `Parse` and for `Preprocess`.
- **Determinism.** Same input, config and include set gives byte-identical diagnostics and symbol order; no map-iteration order in output.
- **Includes.** Only `fs.FS` roots, no direct disk access (the sandbox model exists: `validIncludePath`); the `#include "../x.h"` decision in TODO.md **[decide]** belongs here: recommendation is to allow `..` that stays inside a declared root.
- **Diagnostics as data.** Stable codes (`E0123`) next to the text, because the text is what changes most; suppression and severity mapping by code.
- **Positions.** Byte offset plus line/column in code points or bytes (UTF-8 source) **[decide]**; recommend bytes plus line, with a helper for columns, like `go/token`.
- **Backends.** The compiler consumes the same API, so a second backend is possible; nyanjit-specific data (register hints, unwind scopes) stays out of the public types.
- **Docs and examples.** A "write a struct-layout dumper in 30 lines" example and a "list the exported functions of a header" example in `example_test.go`; `docs/IMPLEMENTATION_DEFINED.md` becomes the reference for the target model.
- **Licensing.** Apache-2.0 already; `NOTICE` for the frontend module lists only x/text.
- **Naming and import path.** The module path is `nyancc` today (no host). Publishing needs a real path, e.g. `github.com/moriyoshi/nyancc` and `github.com/moriyoshi/nyancc/frontend` **[decide]**, and a rename pass like the jao one.

## 7. Risks

| Risk | Mitigation |
|---|---|
| Phase 1 breaks lowering subtly | Move slice by slice; the 247 s root suite plus fuzzers after each slice; no semantic edits in the same commit as moves. |
| Public types freeze a shape that lowering later needs to change | Public types are separate read-only views built from the internal ones; the internal ones stay free to change. |
| Layout or constant-evaluation differences between targets are not verified on real hardware | Run the layout fuzzer on vienne (amd64) and under QEMU for the others; the amd64 fuzz comparison is already hash-only per TODO, so isolating mismatches is a prerequisite for claiming "target-correct". |
| 386 front end untested | Mark 386 as "layout only, experimental" until the backend builds. |
| Untrusted-input hardening is bigger than estimated | The limits work is front-loaded in phase 2/4 and fuzzed before v0.1. |
| Two modules drift | `go.work` in-repo, CI builds both from tag and from workspace. |

## 8. Sizing (rough)

Phase 1: the bulk, 3 to 5 agent rounds. Phase 2: 1. Phase 3: 1 to 2. Phase 4: 2. Phase 5: 2 (optional). Phase 6: 1. Dependencies on other work: the in-flight `-D`/platform-macro round (target model input) should land first; no nyanjit changes are required.

## 9. Decisions for the user

1. One module or two (recommended: two).
2. The public import path and host.
3. Whether statements and expressions are in v0 (recommended: no; signatures, types, constants, diagnostics first).
4. Include policy for `..` paths.
5. Whether 386 is in scope for the front end now.

## 10. Status (2026-12-07)

Phases 1 and 2 are done; the full suite passes (root 727 top-level tests, `cmd/nyancc` 80, `internal/frontend` 186; before the move the root had 911, so the total is 993 = 911 + 2 new tests). Phases 3 to 6 have not been started.

**What moved (phase 1).** `internal/frontend` (package `frontend`, 88 files and about 19,800 lines, plus 94 test files and 5,700 lines of tests): the lexer and preprocessor (include file systems, `#embed`, pragmas, predefined and `-D`/`-U` macros), literals, constant evaluation (integer, floating, long double, complex, address constants), `CType`/`CRecord`/layout, declarators and specifiers, the parser, statements and translation-unit symbols and linking, attributes, and the checks that run at parse or link time (go_abi, setjmp memory rule, VLA scopes, signal-safety analysis, unwind planning). It imports the standard library and `golang.org/x/text` only; no nyanjit, bao, purego or x/sys. The root package keeps the lowering (`lower_*.go`, `lowering.go`), the program, object, Go-assembly and syso emitters, the bundled C library sources and host probes, ABI classification, `unwind_checks.go` (it knows the bundled library), `Config`/`ParseArgs`, `Preprocess`, `StandardHeaders` and every exported API function with unchanged behaviour. `SourceOptions`, `MacroOption`, `DefineMacro`, `UndefineMacro`, `NativeSymbols` and `FreestandingStartSymbol` are now aliases of or wrappers around the front-end declarations (`frontend_api.go`).

**How, and why not in slices.** The four planned slices (tokens, types, declarations, expressions) cannot be moved one at a time: the front end is one dependency cycle (the preprocessor needs `CType` for sizes and `cType` needs the parser, the parser calls go_abi, unwind and signal-safety checks, and `source_loc.go` refers to `intParser`). The move was therefore done in one step by a tool that works on declarations, not files: it seeds the front-end file set, pulls in every declaration those need (and every method of a moved type), fails on any declaration that uses nyanjit/bao/purego, type-checks the root for linux/arm64, linux/amd64, darwin/arm64 and the no-split-prologue tag, exports exactly the unexported identifiers that remaining root code or tests refer to, and qualifies them with `frontend.`. Test declarations move the same way (211 of 1,515); helpers used by tests on both sides are copied to both packages. The only hand edit beforehand was `go_abi_limits.go` (copies of nyanjit's `MaxArguments`/`MaxGoCallArguments`, with `TestGoABILimitsMatchBackend` keeping them equal). `go build`, `go vet` and `gofmt` are clean on all three configurations.

**Public surface of `internal/frontend`.** About 363 identifiers were newly exported: 173 struct fields, 63 functions, 36 methods, 34 types, 47 constants and 10 variables (the 6 previously exported ones are `SourceOptions`, `MacroOption`, `DefineMacro`, `UndefineMacro`, `NativeSymbols`, `FreestandingStartSymbol`). The tool exports fields rather than writing accessors: a field the lowering reads or writes (for example `IntExpression.Op`, `CType.Width`, `IntFunction.Locals`) is exported as is, and queries that already were methods stayed methods (`CType.Size`, `IsInteger`, ...). The main groups: preprocessing (`PreprocessSourceForTarget`, `PreprocessSourceMap`, `LexSource`, `SourceOptions`, `PpToken`, `SourcePosition`); types and layout (`CType`, `CRecord`, `CMember`, `CEnum`, `LayoutRecordForTarget`, `PointerTo`, `ArrayOf`, `FunctionType`, `CommonArithmeticType`, the `TargetInt...` integer types); constants (`EvaluateIntConstant`, `EncodeLongDouble`, `DecodeLongDouble`, `ParseLongDoubleLiteral`); the parse result (`ParseIntTranslationUnitForTargetHosted`, `IntTranslationUnit`, `IntFunction`, `IntFunctionDecl`, `IntObjectDecl`, `IntExpression`, `IntStatement`, `IntLocal`, `IntParameter`, `WalkExpression`); linking (`LinkIntTranslationUnits`, `LinkedIntProgram`, `CollectIntSymbols`). None of it is meant to be stable: it is the shape of the lowering's needs, and phase 4 puts read-only views in front of it.

**Phase 2: no global state.** `Target` (`target.go`) is a comparable value (`Arch`, `ILP32`, `PlainCharUnsigned`, `WCharUnsigned`, `LongDouble` format, `BitFields`, `UnnamedBitFieldAligns`, `VaList` layout) built by `TargetFor(goarch)`; the preprocessor, the parser (`intParser.target`), the literal decoders, the long double codec, record layout and the platform macros take it explicitly instead of an architecture string, and `CType.LongDoubleArch` became `CType.LongDouble` (a format). Every comparison with an architecture name in the front end is now a `Target` field. Moving the code showed that the front end had no mutable package-level state to remove: its 26 package variables are immutable tables (a script checked that none is assigned, address-taken or passed to a pointer method outside its initializer) and `targetIntType` and the other integer types are constants of the LP64 model, compared with `==` throughout the lowering, so they stay. The real ties to the process were `runtime.GOARCH` (the host defaults `LayoutRecord`, `ParseIntTranslationUnit`, `PreprocessSource*` now say `HostTarget()`; `va_list` layout used the host's record layout and now uses the target's), `time.Now()` for `__DATE__`/`__TIME__` (new `SourceOptions.Time`, zero means now), and the `NYANCC_BLUNT_SETJMP` environment read, which moved to the lowering in the root package. `TestTargetsInParallel` preprocesses and parses one probe unit for amd64, arm64 and riscv64 in 72 goroutines and compares each result with the sequential one; run it with `go test -race ./internal/frontend`.

**Left after phases 1 and 2 (now done, see below):** the integer model, 386, platform macros by data, go_abi limits per target, and the public packages.
- The tests that call the JIT or the emitters stay in the root (1,304 of 1,515 test declarations), so the front end alone is covered by 211 declarations plus the fuzzers that run through the root.
- Phase 6 items: limits, context and determinism are done with phase 4 (below); the API checks (`apidiff`), CI and the tag are not.

## 11. Status (2026-12-08): phases 3 and 4 done

Reference: docs/FRONTEND-API.md (API, examples, code table, limits). Journal: 2026-12-08, "Front-end library, phases 3 and 4".

**Phase 3, target model as data.** `frontend.Target` holds the size and alignment of every scalar kind (`Scalars`, `Sizeof`, `Alignof`), the integer kinds behind size_t, ptrdiff_t, intmax_t, intptr_t and the 64-bit type, char and wchar_t signedness, the long double format, `MaxAlign`, `Int128`, `AtomicLockFree`, `Endian`, bit-field rules, the `va_list` kind (`VaListPointer` is new, for 386) and the go_abi limits (`GoEntryArguments`, `GoCallArguments`; the root fills them from nyanjit's abi package). Types are built from it (`Integer`, `SizeType`, `PtrdiffType`, `Double`, `PointerTo`, `Nullptr`), the parser uses them where it made LP64 constants (integer literals, enums, sizeof, offsetof, pointer difference, builtins, va_list), and the platform macros derive from it, so 386 has a real ILP32 set. `CType` gained `Store` and `MaxAlign` (zero everywhere but 386) for the 12-byte long double and the 4-byte alignment of long long and double. The six code generation targets behave as before (the existing suites, `TestFuzzLayout` and `TestFuzzDecl` at N=100 pass); riscv64, loong64 and ppc64le keep their old limits (no long double, bit-fields, `va_list`; signed `char`). 386 parses and lays out types (scalar, record, bit-field, packing, long double, `va_list`, literals and conversions in constant expressions: `TestScalarSizesPerTarget`, `TestRecordLayoutPerTarget`, `TestILP32Expressions`, hand-derived from the i386 psABI); the root still rejects 386 code generation.

**Phase 4, public API v0.** `nyancc/frontend/cparse` (Config, Parse, Preprocess, Unit, Symbol, Diagnostic with codes, tokens and macros, ConstValue, WarningPolicy moved from the root and aliased there) and `nyancc/frontend/ctypes` (Type, Target). The front end gained: `ParseIntTranslationUnitOptions` (returns the unit built so far with the error), cancellation and token/size/expansion limits in `SourceOptions`, the `..` include rule, side tables for attributes, enumerators, typedef positions and origins, parameter names and macro definitions. The root consumes it through `Config.Frontend()`.

**Left.** Phase 5 (a statement and expression AST) and phase 6 (module split, import path, `apidiff`, CI, a tag) are not started. Open in the API: the typedef spelling of a use is resolved (`size_t` shows as `unsigned long`; a spelling field in `CType` would touch every `==`), only the first error of a unit is reported (the parser has no error recovery), block-scope entities, member and parameter attributes. Open decisions for the user: the module split and the import path (section 9, items 1 and 2), whether riscv64, loong64 and ppc64le move to their real ABI data (unsigned `char` on riscv64 and ppc64le, long double, bit-fields, `va_list`), and whether 386 gets its own bundled headers (`stddef.h`, `stdint.h`, `limits.h` are LP64).
