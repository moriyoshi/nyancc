# Preprocessor notes

## Object-like macro template cache

Code: `internal/frontend/macro_memo.go`; hooks in `expandLoop` (preprocessor.go).

A constant such as `A30` in a 30-level chain (`#define A30 (A29+1)` ... `#define A1 1`) cost
about 5 us per use, nearly all of it allocation and re-expansion. Tokens of an expansion carry
per-site provenance (`pos` = the invocation's position, `loc` = the replacement token's
spelling, `Exp` = per-invocation `Expansion` records behind "in expansion of macro" notes), so
finished tokens cannot be shared between uses. The cache stores a template and stamps it per use.

**Owner and key.** One `macroMemo` per `preprocessor` (never global), reached through
`expansionWork.memo`. Key: (macro name, identity of the invocation token's hide set). Hide sets are
persistent trees; equal sets built twice are different keys, which costs a hit, never correctness
(inside function-like macro arguments the merged hide sets are fresh, so such uses mostly miss).

**Invalidation.** A generation counter is bumped by every `#define`/`#undef` directive and by
`-D`/`-U` deletes; an entry with an older generation is ignored. No other state is read.

**Admission.** A (name, hide set) pair is expanded normally the first time; the template is built
on the second sighting (one extra expansion that a once-used macro would never earn back).
Bounds: 4096 entries and 65,536 template tokens; exceeding either clears the cache.

**Building.** The invocation is expanded in isolation ("probe": a name token with no position, no
`Exp`, no space, same hide set, own work meter, cache off) by the normal expander. The result is
the template: every output token (kind, text, spelling, space, pack, flags, loc, hide set) plus an
index into a list of expansion record shapes (macro, whether `call` is the site's name loc or a
fixed replacement-token loc, parent shape; the top record's parent is the invocation token's own
`Exp`). The probe also records `copied` (what `work.copied` grew by), the peak of
`len(output)+len(stack)` of its outermost loop, and `endSpace` (whitespace owed to the token after
the invocation).

**Replay.** Allocate one slab of `Expansion` records, stamp `Pos = name.Pos`, set the first
token's `Space` if the name had it, append straight to `output` (finished tokens are not rescanned),
apply the `markSpace`/`endSpace` rule (`endSpace || empty && name.Space`). `work.copied` grows by the
probe's amount; if that would pass the limit, or `len(output)+len(stack)+peak+1` would pass
`maxExpansionGrowth`, the normal path runs instead so errors fire at exactly the same point.

**Not cacheable** (remembered as dead, normal path used): the macro is function-like (out of scope;
costs about 25 us per call); the probe fails with any error (never cached, the normal path
reproduces it); the probe saw `_Pragma`, `__has_include`, `__has_embed` (they read the tokens that
follow), `__LINE__` or `__FILE__` (position); an output token is an unhidden function-like macro
name (its arguments would come from the tokens after the invocation, e.g. `#define G F` then
`G(1)`); an output token has no `Exp`. `__DATE__`/`__TIME__` and the `__STDC_*` constants are
position independent. There is no `__COUNTER__` in this preprocessor. Anything else is cached.

**Tests** (`macro_memo_test.go`, `macro_memo_bench_test.go`). `compareMemo` preprocesses with the
cache off, eager (admit on first sight) and default, and requires identical tokens including pos,
loc, flags, spelling, space, pack, expansion-chain structure and `ExpansionNote`, plus errors and
warnings. Corpus: `TestMemoDifferentialCases` (about 50 targeted sources),
`TestMemoDifferentialIncludeAndOptions`, `TestMemoDifferentialDeepChain`,
`TestMemoDifferentialGenerated` (`NYANCC_FUZZ_N`, `NYANCC_FUZZ_SEED`), and
`NYANCC_MEMO_CROSSCHECK=1 go test ./internal/frontend`, which makes every
`PreprocessSourceMap` call of the whole suite run all three modes and panic on a difference.
The switch is `preprocessSourceMemo(..., memo)` with `memo == nil` (no environment variable: the
front end reads none). Benchmarks: `go test -run '^$' -bench Memo -benchmem ./internal/frontend`.
