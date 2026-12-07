# Feasibility study: clean-up attribute, defer, and the unwinding foundations

Date: 2026-12-06. Companion to `docs/DESIGN-unwind.md`. Read-only study: no source, test, TODO or journal file was changed; scratch experiments lived in the session scratchpad and were run with a freshly built `cmd/nyancc` and gcc 13 (`-std=c2x`; gcc 13 does not know `-std=c23`).

Legend: **[run]** = verified by running code; **[read]** = read from source only.

## 0. Summary and recommendation

- Phase 1 (clean-up attribute, then `defer`) is feasible and mostly small. The scope-exit machinery already exists as a pure post-parse plan (`planVLACleanups`, `vla_scopes.go`) keyed by statement pointers, and it already handles `break`, `continue`, `goto` (forward and backward), `return` (value evaluated first), `switch` and nested blocks. Generalising "release VLA local i" to "run scope action k" is the core of the work. [read, plus VLA behaviour run]
- The best representation of a clean-up is a parse-time synthesized call expression `fn(&x)` stored in a new zero-cost statement `op:"cleanup"` placed right after the `decl`. Every existing tree walker (reachability, address-taken marking, choice reservation, setjmp context scan) already visits `stmt.expr`, so references to `fn` are linked and kept for JIT, `-emit-object`, Go assembly with no extra plumbing. [read]
- The "jump past the declaration" diagnostic (`vm_scope.go`, used by goto and case labels) is a name-id snapshot comparison and extends to clean-up objects by registering one id per clean-up object. [read, VLA diagnostics run]
- `defer` should be a hidden clean-up statement whose body is lowered **inline at each exit edge** in phase 1 (restrictions: no labels/case inside, no jump out, no VLA declaration, no `return`). It cannot be run by an unwinder (phase 3+), so for unwinding it must later get an out-of-line form (captured-by-reference helper) or a landing-pad mechanism. Recommendation: ship inline `defer` first; design the record so that either follows. No new keyword is needed if spelled `[[nyancc::defer]] stmt;`, but a contextual keyword is cheaper and friendlier; the decision about macros-not-keywords was taken for `try`/`catch`, not for `defer`. See section 4.
- `__attribute__((...))` is a hard error today (`unknown identifier "__attribute__"`). A small parser mapping to the same `cAttribute` is easy because `attributeSpecifiers()` is already called at every declaration position (about 20 call sites) and `startsAttribute()` can be widened.
- The preprocessor already makes attributes and pragmas built by `#`/`##`/macro arguments work (all my experiments, section 9), because the parser sees only fully-expanded tokens. Gaps: diagnostics point at the use site but never name the macro (the `exp` records are never consulted), `__has_c_attribute(nyancc::cleanup)` needs to start returning non-zero, and standard `STDC` pragmas are rejected when built from macros (which is what N3220 requires).
- The hard parts are in phase 3+ and are all about **entries and TLS**, not about the attribute: (a) there is no distinct entry for address-taken nyancc functions, nyancc-to-nyancc calls through a pointer and native callers hit the same C-ABI symbol (section 5); (b) every thread-local access is a C call in JIT, ELF and Go assembly (section 6).

Recommended order: (1) attribute plumbing + `__attribute__` parser + `__has_c_attribute`; (2) clean-up on locals; (3) clean-up on parameters; (4) `[[nyancc::scope]]`; (5) inline `defer`; (6) pp diagnostics improvements (can run in parallel); then pause and decide the entry/TLS questions with nyanjit before building `__nyancc_checkpoint`, the record chain and `raise`.

## 1. Attributes

### 1.1 Where they are parsed and attached [read]

- `attributes.go`: `cAttribute{name,pos,message}`; `startsAttribute()` is `[` followed by `[` (line 26); `attributeSpecifiers()` (line 37) loops over `[[ ... ]]`, handles `ident`, `prefix::ident`, balanced `( ... )` arguments (collected into `args` at line 98 and thrown away unless `deprecated`/`nodiscard`).
- Unprefixed names must be one of eight standard ones, else `unknown standard attribute "x"` (line 69). **Prefixed attributes are parsed, argument-balanced, and dropped**: only `!prefixed` reaches `attrs = append(...)` (line 100-116). So `[[nyancc::cleanup(f)]]` is silently accepted and ignored today **[run: `{ [[nyancc::cleanup(f)]] int x=1; ...}` compiles and `f` never runs]**, as are `[[nyancc::scope]] for (;;)` and `[[nyancc::cleanup(f)]]` on a parameter **[run]**.
- Call sites of `attributeSpecifiers`: unit-level (`unit_parser.go:69`), block declaration (`statements.go:263`), statement prefix (`statements.go:114`, attributes parsed then discarded, then `p.statement()` recurses), declaration specifiers (`declaration_specifiers.go:62`), declarator identifier suffix (`declarator.go:128`, stored as `declaratorPart.identifierAttributes` then `p.declaratorAttributes`, line 75-110), pointer, array and function declarator tails, parameters (`declarator.go:213`, validated then dropped), records, enums, labels (`fallthrough.go`), `auto` inference.
- How attributes reach the point of use: only advisory ones. `declaration()` collects `attrs` (leading) and `p.declaratorAttributes` (after the identifier) and hands both to `adviseLocal/adviseObject/...` (`attribute_warnings.go`). Nothing attribute-related is stored in `intLocal`, `intParameter` or `intStatement`. `validateAttributes(attrs, context)` (line 129) is the whitelist per context (`attributeDeclaration`, `Function`, `Statement`, `Label`, `Type`, `Pointer`, `FunctionType`, `Fallthrough`).

### 1.2 Adding an attribute with an identifier argument

1. `cAttribute` gets `prefix string` and `args []ppToken` (the slice at line 98 already exists; keep it). Keep prefixed attributes that nyancc knows (`nyancc::cleanup`, `gnu::cleanup`, `nyancc::scope`, `nyancc::defer`); keep dropping the rest.
2. A `nyancc`/`gnu` prefix switch next to the `!prefixed` block: `cleanup` requires `(` identifier `)`; otherwise diagnose (`cleanup attribute requires an identifier`), `scope` and `defer` take no arguments. Treat `__gnu__`/`__nyancc__` spellings through `standardAttributeName`.
3. `validateAttributes`: add `cleanup` allowed in `attributeDeclaration` only when the declared entity is an automatic non-static non-register-without-address object (the declaration-site check needs storage class, so do it in `declaration()`, not in the generic context switch); `scope` allowed in `attributeStatement`.
4. Carry on the declaration: in `declaration()` after the `intLocal` is created (statements.go:399-403) look at `attrs` + `p.declaratorAttributes`. A leading `[[...]]` appertains to every declarator of the declaration, so a declarator list `[[nyancc::cleanup(f)]] int a, b;` registers both, like gcc.
5. Resolve the identifier with the normal identifier-expression path (a sub-parse of `args`: swap `p.tokens/p.at`, call the existing postfix call builder with a synthesized `&x` argument, restore). That gives type checking (`void (T *)`; tighten const/volatile-pointee mismatch and non-void result as constraints per the design) and registers the function in `internalReferences`/link tables exactly like a call. Result: an `*intExpression{op:"call"}`.
6. `__has_c_attribute`: `replaceAttributeQueries` (line 170) sets `name = ""` for any prefixed form (line 184). Return non-zero (suggest `1`; the standard says implementation-defined non-zero) for `nyancc::cleanup`, `nyancc::scope`, `nyancc::defer`, `gnu::cleanup`. Existing tests require `__has_c_attribute(vendor::x) == 0` (`audit_r4_pragma_test.go:108`, `audit_r6_constraints_pp_test.go:171`), which stays true.

### 1.3 Unknown prefixed attributes today [run + read]

Silently ignored after balanced-token checking (`attributes_test.go:11-17`, `fuzz_decl_test.go:293` list `gnu::unused`, `gnu::aligned(16)`, `vendor::...`). `[[gnu::unused]]` does nothing; `gnu::aligned(16)` is ignored (not mapped to `alignas`).

### 1.4 A minimal `__attribute__((...))` parser [run + read]

Today: `__attribute__((cleanup(f))) int x;` gives `unknown identifier "__attribute__"` and `int x __attribute__((unused));` gives `expected ";", got "__attribute__"` [run]. It is a plain identifier, not a lexer keyword, so nothing in the lexer needs to change; the preprocessor passes it through (I checked `__attribute__` built with `##`, below).

Plan: widen `startsAttribute()` to `[[` or (`__attribute__`|`__attribute`) `(` `(`, and teach `attributeSpecifiers()` a second loop alternative: `__attribute__` `(` `(` [name [`(` balanced `)`]] {`,` ...} `)` `)`. Names go through `standardAttributeName` (`__cleanup__` to `cleanup`), get prefix `gnu` so they flow into the same representation and the same unknown-ignored rule. Because every position already calls `attributeSpecifiers()` behind a `startsAttribute()` test, the positions covered fall out for free: before specifiers, between specifiers (`declaration_specifiers.go:61`, caveat: the `p.at != startToken` test), after the declarator identifier (`declarator.go:128`), after a parameter list, in prototypes and on parameters, on statements (`__attribute__((fallthrough));`), struct/enum tails. Things to decide:

- GNU allows `__attribute__` after the whole declarator before `=`/`,`/`;` and before the body of a function definition; the identifier-suffix call site covers `int x __attribute__((cleanup(f))) = 1;` but not `int *p __attribute__...` after array suffixes (the array-tail site covers those). Function definition tail: GNU prototype `void f(void) __attribute__((noreturn));` reaches the function-declarator tail call (`declarator.go:213` region); fine.
- `aligned(N)` and `packed` are real semantics, not ignorable. Today `gnu::aligned` is also ignored, so keep ignoring in phase 1 but warn? Recommendation: leave as is; separate task.
- Unknown GNU attribute names inside `__attribute__`: ignore without warning (gcc warns). Matches the `[[gnu::x]]` rule.
- Mixed `[[...]]` and `__attribute__` sequences already work as separate sequences.
- Test impact: `audit_r6_robust_mutate_test.go` and `program_large_aggregate_transport_linux_test.go` mention `__attribute__`; check they expect rejection (grep hit, not inspected in depth).

It should map onto the same representation: yes, `cAttribute` with prefix `gnu`. Effort: small-medium (about 80 lines + tests).

## 2. Scope-exit machinery

### 2.1 How VLAs are released today [read; behaviour run]

- All VLA locals are heap blocks (`posix_memalign`/`free`, `lower_vla.go`), not stack. Slot area (8 bytes) holds the pointer, zeroed at function entry (`lowering.go:368-369`). `releaseVLA` (line 75) is idempotent: load pointer, branch if null, store 0, call `free`. `allocateVLA` releases first, so re-executing a declaration after a jump back is safe.
- **Plan**: `planVLACleanups(fn.statements)` (`vla_scopes.go:19`) runs once per function (only when a VLA local exists, `lowering.go:243-248`) and returns `vlaCleanupPlan{before map[stmt][]int, after map[stmt][]int, atEnd []int}`. The walker threads an ordered `active []int` list through declarations (`decl` of VLA appends), blocks (`after[block] = leaving(end, active)`), `for` (init decls live to loop end; `after[for]`), loops/`switch` (stacks `breakTargets`/`continueTargets` of the active list at the target), `return` (`before = leaving(active, nil)`), `break`/`continue`, and `goto` (resolved after the walk against `labels[name]` recorded when the label is met; this also covers backward jumps that leave a later declaration's scope). `leaving(active, target)` returns active minus target in newest-first order, i.e. reverse declaration order, innermost first.
- **Lowering** consumes it at: `goto` (`lowering.go:596`), block fall-through end (613), `return` (622-655, always **after** the value is computed and, for record results, after `writeReturnRecord`, i.e. "evaluate `e` then release"), loop end (688), `break`/`continue` (697, 702), function fall-through (254). `switch` needs nothing extra because the `switch` stacks only a break target.
- So the "list of pending scope actions" exists, but as a list of **local indices** and a single action (`releaseVLA`). Generalise element type to `scopeAction{kind, local|stmt}` and replace `releaseVLAs(locals []int)` with `runScopeActions(items)`; the walker needs one more case (`"cleanup"`), the rest is unchanged. The walker's `decl` case currently keys on `stmt.typ.isVLA()`; for clean-up it keys on the following `cleanup` statement (or a flag on the `decl`).

Subtleties I found while reading that matter:

1. VLA release is idempotent, a user clean-up is not. Exactly-once is guaranteed by (a) the diagnostic that forbids jumping into the scope past the declaration (so a clean-up is never reachable un-initialised) and (b) the plan's "leaving" sets being computed from lexical scope. A `goto` backward to a label before the declaration runs the clean-up of every object declared after the label that is in scope at the goto, matching gcc.
2. `plan.after[block]` is only applied if the block can fall through (`lowering.go:612`), correct for the same reason.
3. `plan` is computed only if some local is a VLA; the gate must become "any VLA or clean-up".
4. Parameters are not locals: seed the walker's initial `active` with the parameter clean-ups (design: run after locals, reverse order of parameters), so `atEnd` and every `return` include them.
5. `l.releaseVLAs` is called after a `return` expression is converted; for clean-ups the returned value is a live `nyanjit.Value` across calls. Fine for JIT (one extra live value across the call; the documented 512-live-values budget is not a concern here), but see 2.4.
6. Code growth: each exit edge emits the whole action list inline. A function with k clean-ups and r exit edges emits up to k*r calls (each a load of the function address, `&x`, call). Functions are capped at about 16,384 nyanjit nodes (TODO.md), so pathological macro-generated functions with many returns and many clean-ups can hit the cap sooner than before. Mitigation if needed: share a tail with a per-function "exit ladder" (one landing block per scope depth, as clang does): jumps to `ladder[k]` run actions k..0. That is an optimisation, not needed for phase 1.

### 2.2 "Goto/case past a VLA declaration" diagnostic [run + read]

`vm_scope.go`: `registerVMIdentifier(name, typ)` appends `{id,name}` to `p.vmIdentifiers` when the type is variably modified; `vmScopeSnapshot()` copies the live set; `vmScopeEntered(from, to)` finds an id present at the label but not at the jump. Users: `goto` (`statements.go:220` snapshot, checked in `unit_parser.go:433` after the body is parsed, so forward and backward gotos are both covered), `switch` (`switch_parse.go:31`, `case/default` check at 125), named labels (176). The list is truncated when the block scope closes (`pushBlockScope`, `statements.go:58`). Verified messages: `goto enters scope of variably modified identifier "a"`, `case label enters scope of variably modified identifier "a"` [run: j1, j2, j3].

It covers clean-up objects by calling a sibling `registerScopeObject(name)` (or generalising the function to take a bool) at the same point where the local is declared (`statements.go:403`); the message text must say "scope of an object with a clean-up". For `defer` the "name" is synthetic (`defer` at line N). The snapshot cost is a map copy per label/goto/case, only non-trivial when the function has VM/clean-up ids (the loop is over `p.vmIdentifiers`, empty otherwise). The design's rule "jump into scope is a constraint violation" costs nothing extra beyond that.

### 2.3 Normal-path cost [read]

Attribute clean-up (phase 1, no registration): zero instructions on entry; the object must be in memory (so `&x` is stable): `markAddressable` already forces memory for address-taken locals (`lower_storage.go:58-64`), and the synthesized `&x` in the `cleanup` statement is picked up by that walker. At each exit edge: load function address, compute `&x`, `CallC`. Scalars that would have lived in a register now live in a stack slot (load/store per access), also disabling the variable-sharing optimisation (`lowering.go:373-388`). Functions that gain a call lose leaf status: `l.calls = true`, matters only for Go-ABI direct entries (they require leaf; see 5).

### 2.4 Interaction with large frames and foreign-frame limits [read]

- `largeFrameStorage` (`lower_frame_storage.go:19`) switches a function to page-probed native-stack storage when its summed stack areas exceed 2048 bytes. Clean-up objects are ordinary stack areas, so they participate unchanged; the clean-up call happens on the same frame, and `longjmp` resets the stack pointer so big objects vanish (but clean-ups are not run, as designed).
- Foreign frames have a 4096-byte budget (`program.go` `BytesAvailable: 4096`). Each clean-up call adds a call (outgoing-argument area is minimal for a one-pointer call) and the extra memory homes; the budget concern is only for functions already near the limit. The 512-live-values-across-calls limit is relevant for the return value held across k clean-up calls (one value, plus `canTailReturnChoice` path (`lowering.go:628`) which releases inside the callback).
- Go ABI direct entries (`compileGoIntTemplate`, `program.go:442`): a function with calls falls to the C-body gateway if the direct compile hits `ErrBackendLimit/ErrStackRequired`, and stack areas force the gateway. Clean-up functions therefore take the gateway path; behaviour is as for any non-leaf function. For `-emit-go-asm` direct (`go_assembly.go:174`) functions must be leaf: a function with a clean-up is rejected there ("Go assembly requires a leaf function") unless exported through the system-stack path. Document it.

## 3. Parameters [read]

- Parameters are nyanjit parameter values at entry (`lowering.go:206-213`), copied into `nyanjit.Var`s by `allocateObject` (`lower_storage.go:152`) unless `slot.memory`. They have no stable address unless `memory` is set; `markAddressable` sets it when `&param` appears (line 58-61), and `prepareFunctionObjects` also sets it for `volatile`, `_Atomic`, over-aligned and, in setjmp functions, all parameters (lines 330-332). Record/capture parameters are always memory (`lowering.go:226-228`, copied by `readRecordParameter`). Memory parameters are written once at entry into a reserved stack area, so address stability is already a property of that flag.
- Needed for a parameter clean-up: (1) carry the attribute: the parameter parse (`declarator.go:213`) validates `attrs` and drops them, as does the identifier-suffix attribute list; put the clean-up on `intParameter` (a new `cleanup *cAttribute` or a decl pointer), (2) at function-body start (`unit_parser.go` after `p.params` is set, before `compoundStatement`) synthesize the `fn(&param)` call expression and register it where the plan seeds `active`, (3) force `params[i].memory = true` (the `&param` in the synthesized call does this through `markAddressable` if the call expressions are part of the walked statement list; simplest is to emit leading synthetic `cleanup` statements at the top of `fn.statements`, flagged as "not an object declaration so it must not register a VM id"), (4) forbid on prototypes that are not definitions (ignore) and on `register` parameters.
- "Only where the lowering already gives a parameter a stable address, otherwise copy to a local": the answer is that setting `memory = true` is the whole cost (one extra store at entry and loads on use). `directArgument` (Go-assembly inline) is cleared by `memory` (`lowering.go:333`).

## 4. `defer`

### 4.1 What "capture by reference" means in nyancc [read]

An `intFunction` is a flat list of `locals`/`params` with expression nodes naming them by index; there is no closure type and no nested function. Locals live in nyanjit `Var`s (registers/spill) unless `memory`. A deferred statement needs its free variables to be addressable at scope exit, and the unwinder (later) needs to run it without being in the frame's code.

### 4.2 Options

A. **Keyword `defer`** (statement-level, contextual: only `defer` followed by something that is not `=`, `(`... resolved in `statement()`). Parse as: new `intStatement{op:"defer", thenBranch: stmt}` with its own block scope; no new token class if recognised in `p.statement()` via `p.peek()=="defer"` (it is an ordinary identifier today, so existing code using the name `defer` as an identifier breaks only if followed by something that looks like a statement, and `startsNamedLabel`/declaration checks run first). The user ruled out keywords for `try`/`catch` because those macros collide with real C identifiers; `defer` has the same risk on a smaller scale. A contextual spelling only in statement position keeps old programs working except the pathological `defer x;`-style typedef-name case.
B. **Attribute-spelled statement** `[[nyancc::defer]] stmt;`: zero lexer/grammar risk, works inside `ID(...)` macros, but verbose; `statement()` already parses and discards statement attributes at `statements.go:113-125`, so it is a 10-line change: keep the attribute list, and if it contains `nyancc::defer`, set `op:"defer"`. A header could provide `#define defer [[nyancc::defer]]` giving option A's look under `<stdunwind.h>` only, exactly the macro approach already decided for try/catch. **Recommended.**
C. **Lower to a hidden clean-up object + generated function.** The generated function must receive the captured variables by reference. Two ways:
 1. Lowering-level outlining: lower the body in a second `intLowerer` whose `objectSlot`s for captured locals are "indirect through ctx[k]". `slot.area` is consulted in about 17 places (`grep slot.area|\.area)` in lowering files, 17 hits) plus the `value Var` fast path, so it needs an `objectSlot.base` abstraction in `stackAddress`/`localSlot`. Captured locals must be forced to memory (a `markAddressableExpr` pass over the body). Medium-large; works for the unwinder, produces one copy of the code.
 2. Parse-level outlining into a real second `intFunction`: needs expression rewriting; no.
D. **Inline at every exit edge** (what the plan machinery gives for free: `l.statement(body)` at each edge). Free variables stay wherever they are; "sees variables as they are at scope exit" holds trivially; variables declared after the `defer` are not in scope inside it by C scoping, so the question does not arise. Cost: code size = body size times edges, and state per statement that lowering assumes unique: named labels (`l.labels[name]`), `case` labels (`l.caseLabels[stmt]`), `switch` collection; these are bound once, so binding twice breaks. Restrictions that fix it: the body may not contain labels, `case`/`default`, VLA declarations, `return`, or jumps leaving it (the design already forbids the last two); loops, ifs and calls are fine because `loopLabels` and `NewLabel` are created per emission. `reserveStatementChoices` allocates `Var`s per expression once; emitting an expression repeatedly reuses the Var sequentially, which is fine.

### 4.3 Recommendation

Phase 1: B with D (attribute-spelled, inlined, restricted). It reuses the plan, needs no new function synthesis, and keeps the syntax decision reversible (`#define defer [[nyancc::defer]]` in `<stdunwind.h>`, or a contextual keyword later). **Caveat for phase 3**: inline code cannot be run by `raise`. For unwinding there are two ways: (i) `defer` gets outlined with C.1 (needed anyway for `try` bodies? no: `try` is built from attribute clean-ups with real functions, so only user `defer` is affected), or (ii) landing pads: each scope with a `defer` that is a potential unwinding target takes a `__nyancc_checkpoint` and the unwinder resumes the frame at a pad that runs the inline actions then continues unwinding. (ii) costs a `_setjmp` per scope on the normal path (the only per-scope cost) but re-uses the inline code and the checkpoint primitive and handles attribute clean-ups identically (one mechanism). (i) keeps the normal path to five stores. I would not decide now; phase-1 `defer` keeps both open.

Design doc rule check: "`defer stmt;` may not contain `return`, `break`, `continue` or `goto` that leaves the deferred statement" is enforceable at parse time with `p.loopDepth`/`p.switchLabels` saved and zeroed around the body, plus a flag `p.inDefer` consulted by `return`/`goto` (statements.go:211, 222) and a label check (named label inside a defer body rejected).

## 5. Function-pointer entries [read; nothing here was run]

- **JIT** (`program.go:236-330`): each function is compiled once into a C-ABI template under `fn.symbol` (config `abi.C`, `ContextForeign`, 4096 stack). If the signature needs capture (variadic, record by value, more args than GP registers) the C entry is a packed-argument trampoline under `fn.symbol` and the real body is `c:body:<symbol>`; large frames add a `frameEntryTemplate` in front. Exported functions with Go ABI add `go:<symbol>` (direct or via `lowerGoGateway` into the C body). Everything that is "address of function" (`lowering.go:795`, `functionAddress` line 948, `l.targets[decl]` = `fn.symbol`) and every direct call (`callExpression`, `functionAddress` at line 973) use the **same** `fn.symbol`. Native callers (glibc `qsort`, threads) and nyancc callers through a pointer therefore reach the same code.
- **ELF** (`object.go:296-440`): same structure with names `fn.symbol`, `$body$`, `$frame$`; exported symbol is `fn.symbol`; Go-ABI objects (`-go-system-stack`) add Go entries forwarding to the C bodies (`object_go_gateway*.go`); "within this object, C code and C function pointers use platform C ABI bodies" (comment at `object.go:45-50`).
- **Go assembly** (`go_assembly.go`): direct leaf functions only (`lowered.calls` is an error); everything else goes through system-stack C bodies.
- **Is there a distinct entry where a boundary record could be pushed so that nyancc-to-nyancc calls through the same pointer are not boundaries?** No, today. The address-taken value and the call target are one symbol. Introducing a second symbol `fn$boundary` as the value of `case "function"` (address-taken, `lowering.go:776`) while direct calls keep `fn.symbol` is a few lines per path (JIT, ELF, Go assembly name tables) and fixes the **direct** call case. It does **not** distinguish a nyancc indirect call through a pointer from a native indirect call: both jump to the pointer's value, which is the thunk. The design requirement "a nyancc function called by nyancc code through a function pointer is not a boundary" therefore cannot be met by symbol choice alone. Options:
 1. Thunk checks its caller: the thunk reads its return address and tests whether it lies in nyancc-generated code. Needs a nyanjit IR operation for the return address (or frame record access) and a way to know nyancc code ranges (JIT regions, per ELF object text bounds, Go assembly package text). Cross-object nyancc-to-nyancc calls (separately emitted ELF) need a registry. Feasible but needs nyanjit support and a range registry.
 2. Tag the callee: put a magic word immediately before the thunk; nyancc indirect call sites load `*(u32*)(ptr-4)` and call `ptr+K` (body) on a match. Cost on every indirect call and a risk of faulting when the pointer is the first bytes of a mapping.
 3. Flag the call site: nyancc indirect call sites set a per-thread "calling from nyancc" flag; thunk consumes it. Every set is a TLS access, which is a C call (section 6): too slow.
 4. Accept the conservative rule for phase 3: every callback entered via the address-taken thunk pushes a boundary; unwinding through a boundary is allowed only for the bundled `qsort/bsearch/call_once` (compiled by nyancc, whose calls to the callback go through a compiler-known intrinsic `__nyancc_call_transparent(fp,...)` that uses the body entry). User-written higher-order nyancc code would then be a boundary (conservative, safe).
 Recommendation: 4 for the first version of `raise`, 1 as the proper solution, with a nyanjit request (section 12).
- `extern "Go"`/Go-ABI entries: always hard boundaries by the design; the Go gateway is a separate symbol (`go:<symbol>`), so a boundary record can be pushed there trivially.

## 6. setjmp checkpoint, memory-resident objects, thread-locals

### 6.1 How setjmp works today [read]

There is no "generated checkpoint" for ordinary setjmp: the earlier journal stage (heap frames plus checkpoint) was superseded by page-probed native stack storage. `setjmp` is `__nyancc_setjmp`, an external function bound to libc `_setjmp` in the JIT (`hosted_library.go:84`), ELF (`object.go:176`, imports `_setjmp`) and Go assembly (`go_assembly_runtime.go:15`, libc.so import). The call is a direct native call from the function body, so the saved context is the nyancc function's own frame. `validateSetjmpContexts` (`setjmp_parse.go`) restricts the expression context (7.13.1.1p4) and folds the comparison constant so no computation is pending across the resumed return; it also yields `fn.hasSetjmp`, computed only if `__nyancc_setjmp` was declared (`unit_parser.go:441`).
`hasSetjmp` makes **every** local and parameter memory resident and disables variable sharing (`lowering.go:315, 330, 376`); jumps may then be taken back to the same frame. Gateway/thread binding: when `setjmp`/`longjmp` is referenced, Go-ABI entries are thread-bound (C-body gateway) so the jump stays within the native chain (`program.go:163-167`). VLA storage (heap) may leak across `longjmp` skipping a frame; large automatic storage is on the stack and is reclaimed.

### 6.2 Reusing it for `__nyancc_checkpoint(frame*)`

Yes: add a second intrinsic symbol with the same libc binding in all three paths (add to the three `case setjmpSymbol` sites), set `hasSetjmp` when either is referenced, and exempt it from the restricted-context check when it appears as an `if` condition, `!x` or `== const` (the macros own the placement, so `try` is in an `if` condition; the existing allowed set already includes `if`). Caveats:
- Works with both entry ABIs and `-emit-object`; also in `-emit-go-asm` via the system-stack path, but not in direct (leaf) Go assembly. Not available in `-ffreestanding -nostdlib` (no libc `_setjmp`): freestanding needs a bundled assembly checkpoint (arm64 and amd64 about 20 instructions each, callee-saved regs, sp, return address) that can be a `library/*.c`-adjacent asm template; same for `__nyancc_resume`.
- "Forces objects modified afterwards into memory": today `hasSetjmp` is function-wide and blunt (all locals). That is acceptable for phase 3 and a performance cliff only for functions containing a `try`.
- `raise` jumping to a checkpoint with `longjmp` semantic across nyancc frames that hold VLA heap blocks leaks them unless their records run clean-ups first (that is the design; phase 2 of unwinding runs clean-ups before the jump, and VLA releases are themselves scope actions so they would be run only if the VLA's scope is also registered: **a VLA in an unwound frame leaks unless the record machinery also registers an implicit release**; add it to the design list).
- Signal mask: `_setjmp` does not save it (as today).

### 6.3 Thread-local head variable [read]

- JIT: a thread-local access is `CallC(tlsGetterSymbol)` returning the block base plus a constant offset (`lower_storage.go:~960`, `objectAddress` at `lowering.go:938-947`); TLS is emulated with pthread keys (`tls_runtime_linux.go`), exited-thread blocks reclaimed lazily (`tls_runtime_reap_linux.go`).
- ELF objects: real ELF TLS via a generated accessor stub per symbol (`object_elf.go:138`, x86-64 `__tls_get_addr` general-dynamic, arm64 TLS descriptors), also a call per access.
- Go assembly: pthread-key emulation with a Go initializer (`go_assembly_tls.go`); TODO.md notes "TLS symbols defined outside an emitted Go-assembly package" are unsupported.
- Freestanding: `library/freestanding_tls.c` initialises the initial thread's TLS before `_start`; threads in freestanding mode are unverified (TODO.md).
So a hidden `thread_local void *__nyancc_unwind_head` works in all four environments, but **every access is a C call**, so the "five stores and a thread-local access" estimate becomes "one call per push, and the pop must avoid a second call". Store the head pointer's **address** in the record at push time (`rec->headp`), so pop is `*rec->headp = rec->prev`: one TLS call per registered scope. Still more costly than gcc's cleanup (zero cost); the Performance test in the design should compare against that expectation (an order of magnitude on tiny scopes). A more radical alternative is to reserve a callee-preserved register or the Go `g`-style slot, which needs nyanjit.

## 7. `[[nyancc::scope]]` on a `for`

- Statement attributes are parsed at `statements.go:113-125` (validated with `attributeStatement`, the list then discarded, and `p.statement()` called again). To keep it, return the attribute list to the `case "for"` (add `p.pendingStatementAttrs` consumed by `forStatement`), or pass it as an argument.
- Targets: parse time `p.loopDepth++` at `loop_parse.go:67` (determines whether `break`/`continue` are legal, `statements.go:167-179`); `planVLACleanups` `breakTargets/continueTargets` stacks (`vla_scopes.go:64-70`); lowering `l.loops` (`lower_loops.go:73-80`, pushed in `loopBody` for every `for/while/do`, popped and searched from the innermost at `lowering.go:693-707`, switch entries are skipped for `continue`). For a scope-only `for`: skip `loopDepth++`; skip pushing the plan stacks; push a loop entry flagged `transparent` in `loopBody` which the break/continue search skips (the search already skips `switchBlock` entries for `continue`, so the shape exists). `loop.done`/`next` are lazily created (`ensureLabel`), so a transparent loop with the loop test being a once-flag still has working `test`/back-edge code.
- The `for` must be a real loop in lowering because the macros use it for "execute once" (`for (frame f ...; once; once = 0)`). The init-declaration clean-up then runs at loop end (`plan.after[for]`), or on `break`/`continue`/`return` leaving it through `leaving(active, loopActive)`. A `break` meant for the enclosing loop crossing the scope-only `for` does release the `for`'s init declarations because the break target is the *outer* loop's active list. Verified by reading only; this is the most interesting test to write first.
- Also `statement()` should reject `nyancc::scope` on anything other than `for` (and consider `while`/`do`/`switch`).

## 8. Constraints, diagnostics, and tests affected

Diagnostics to add (all with the located message style `file:line:col: message`):
- clean-up attribute: not an identifier; function not declared; not `void (T *)`-compatible (const/volatile pointee differences, non-void result); on `static`, `thread_local`, `extern`, function, typedef, member, `register` without address; on a VLA OK; duplicates; on a block-scope declaration of a function or typedef.
- Jump into the scope past a clean-up/defer: goto, `switch` label (generalise the VM messages; keep "variably modified" for those). Existing tests that assert the VM message text: grep `enters scope of variably modified`.
- `defer`: contains label/case/VLA/`return`; `break`/`continue`/`goto` leaving it.
- `nyancc::scope` not on a loop.
- gcc deviation to document: gcc accepts a jump past a clean-up declaration and calls the function on an uninitialised object; nyancc rejects it.
Existing tests that may change: `attributes_test.go` (`[[vendor::...]]` unaffected, but anything with `nyancc::`/`gnu::cleanup`), `fuzz_decl_test.go:293` (attribute pool contains `gnu::aligned(16)`, `gnu::unused`: harmless; add cleanup only with matching declarations), `audit_r6_constraints_pp_test.go:171`, `audit_r4_pragma_test.go:108` (`__has_c_attribute(vendor::x)==0` stays), `audit_r6_robust_mutate_test.go` (mentions `__attribute__`, check it asserts rejection), `program_vla_linux_test.go`, `program_jumps_test.go`/`fuzz_jump_test.go` (they exercise `planVLACleanups`; the refactor must keep them green), `control_scope_test.go`, `vla_scopes_test.go`, `setjmp_parse_test.go`, `program_setjmp_linux_test.go`.

## 9. Attributes and pragmas built by the preprocessor (experiments)

Method: `/…/scratchpad/st/*.c` run with `nyancc` and compiled with `gcc -std=c2x`. All **[run]**.

Structural answer: the preprocessor completes all macro expansion, `#`, `##` and `_Pragma` before parsing (`preprocessor.go:693-712 expandChunk`; `pasteTokens` re-lexes the pasted spelling and rejects invalid tokens, `preprocessor.go:1285-1306`), so `attributeSpecifiers()` only sees final tokens. Hence any correct token sequence works regardless of how it was produced.

| Case | nyancc | gcc |
|---|---|---|
| `[[CAT(dep,recated)("m")]] int x;` (use warns) | warns `'x' is deprecated: m` | same |
| `[[CAT(__dep,recated__)("m")]]` | works | works |
| `[[CAT(foo,bar)]]` | error `unknown standard attribute "foobar"` | warning, ignored |
| `[[CAT(nyancc,_ns)::foo]]`, `[[CAT(dep,recated)::foo]]`, `[[dep CAT(:,:) x]]` (paste forms `::`) | accepted, ignored (prefixed) | warns ignored |
| `[[CAT(gnu,)::unused]]` (empty paste) | accepted | |
| `[[deprecated(MSG)]]` with `#define MSG "hi"` | works | works |
| `[[ID(deprecated)(MSG)]]`, `ID(A)` where `A` is `[[deprecated("m")]]`, `ID([[A]] int x;)`, `#define A(n) [[n("m")]]` used inside `ID(A(deprecated))`, `[[deprecated(STR(n))]]` | work | work |
| `[[` ... `]]` split across two macros (`M(deprecated("a")) E`) | works | works |
| `[[__VA_ARGS__]]` with two attributes | works | works |
| digraph `<:<: deprecated("d") :>:>` | works | works |
| `[[nyancc::cleanup(f ## _impl)]]` | accepted, ignored today | ignored |
| `#if __has_c_attribute(CAT(dep,recated))`, `__has_c_attribute(gnu::unused)` | `1`, `0` | `1`, `1` |
| `__has_attribute` | **not defined** (`#ifdef __has_attribute` false) | defined |
| `__attribute__((cleanup(f)))` built with `CAT`, plain, and `int x __attribute__((unused));` | **hard error** `unknown identifier "__attribute__"` / `expected ";"` | all fine |
| `##` forming an invalid token (`CAT(::,cleanup)`) | `'##' produced an invalid preprocessing token "::cleanup"` at the use site | similar |
| macro arity error (`CAT(",")`) | `macro "CAT" expects 2 arguments, got 1` at the use site | similar |

Findings for attributes: nothing fails that should work, except the already-known `__attribute__` absence. Needed once the real attributes land: the `::` produced by `CAT(:,:)` is a single `::` token (it worked), and `[[ ... ]]` pasted from `[` and `[` is not required (no `[[` token exists in C).

Pragmas [run]:
- `#pragma pack(push, N)` with `#define N 1`: **not** macro-expanded by nyancc (directive tokens are passed raw: `preprocessor.go:146`, `handlePragma`) and the pragma is ignored with a warning; sizeof is 8. gcc on Linux gives the same (8): GCC only expands `pack` operands on Darwin/Solaris (`HANDLE_PRAGMA_PACK_WITH_EXPANSION`). `_Pragma("pack(push, 1)")` gives 5 in both.
- `_Pragma` with a string built by `STR(x)`/`#x`: works in a function-like macro (`PRAGMA(x) _Pragma(STR(x))`, `PK(n) PRAGMA(pack(push,n))`, with `K` expanded: `PK(K)` gives packing 2, sizeof 6, both compilers). `_Pragma("pack(" #n ")")` (string concatenation of literals inside `_Pragma`) is rejected by both nyancc and gcc: `_Pragma` requires a single string literal after expansion; adjacent literals are not concatenated before `_Pragma` (phase 6 is after phase 4). The standard's example `LISTING(..\listing.dir)` works in both.
- `_Pragma` inside macros and inside macro arguments (`ID(P struct S{...};)`, `MK(_Pragma("pack(1)") struct ...)`): works, effect identical to gcc (the pack limit is global from that point: sizeof 5 for both `S` and a following `T`; this matches gcc and the `applyPackPragmas` design).
- `#pragma` as a directive **inside macro arguments**: nyancc rejects (`unterminated invocation of macro "F"`), gcc accepts with a warning. N3220 6.10.5 makes this undefined behaviour; this is the already-listed TODO. Not required by this work.
- `#pragma STDC FENV_ACCESS N` (macro operand) and `PRAGMA(STDC FENV_ACCESS CAT(O,N))`, `PRAGMA(STDC BAD ON)`: nyancc reports `invalid STDC pragma ...` (error); gcc ignores. N3220 6.10.8p2: if `STDC` immediately follows `pragma` "no macro replacement is performed on the directive, and the directive shall have one of the following forms"; a malformed form violates a `shall` outside a Constraints section, so it is undefined; nyancc's error is a permitted, friendlier choice. `PRAGMA(STDC FENV_ACCESS ON)` built through `STR` works (the string is destringized and handled as a directive; 6.10.11p1).
- Non-`STDC` pragmas: nyancc ignores unknown ones; macro replacement in them is permitted but not required (6.10.8p1, footnote 207); nyancc does none. gcc expands operands for a few pragmas only (OpenMP, `redefine_extname`, `message`, `GCC` ones: not verified here, from gcc documentation memory). If nyancc later adds `#pragma nyancc ...` forms, state that they are not expanded or expand them deliberately.
- `#pragma once` and `_Pragma("once")` (also via `#define ONCE _Pragma("once")` in a header): both work in a header included twice, result identical to gcc (`g2`); gcc warns for `once` in the main file.
- Section numbers: the user brief says 6.10.7/6.10.10; in N3220 the pragma directive is **6.10.8** and the `_Pragma` operator is **6.10.11** (6.10.10 is predefined macro names).

### 9.1 Diagnostics for malformed pasted attributes/pragmas: gap and fix

[run + read] Positions already point near the macro use: an expanded token takes the **use site** position (`substituteParts` sets `token.pos = name.pos`, `preprocessor.go:1128`), and a pasted token takes its left operand's position (`pasteTokens`, line 1301). So `BAD(foo)` on line 5 gives `d1.c:5:5` and a zero-argument `BAD` on line 4 gives `d2.c:4:1`: the use site. **But nothing consults `ppToken.loc` or `ppToken.exp`**: `expansionDepth` (source_loc.go:48) is the only reader and `sourcePosition.errorf` has no expansion info. As a consequence a failure inside a macro reads `unknown standard attribute "foobar"` at the use site with no mention that the token was synthesized by `##` inside macro `BAD`, and gcc's "in expansion of macro" note is absent. For pasted arguments the position is the *argument* token (`5:5` is `foo`, not `BAD`), which is inside the invocation but not the macro name.
Fix: (1) keep the token (or its `exp`+`flags`) in `cAttribute` (`pos` only today) and in `gotoReference`; (2) add `func (p *intParser) tokenErrorf(t ppToken, ...)` that appends `\n\tin expansion of macro "NAME" at file:line:col` for each `exp` level using `sourceMap.Position(exp.call)` (the maps are on the preprocessor; thread a position resolver into the parser or precompute `expansionNote string` in the token at expansion time, cheaper: store `*expansion` and resolve lazily in the error path); (3) use it in `attributeSpecifiers` errors (unknown/not permitted attribute, malformed arguments), in `handlePragma` errors (`invalid STDC pragma ...`), and in `_Pragma requires a parenthesized string literal`, using the `_Pragma` operator token's `exp`; (4) mark pasted tokens (`locPasted`) so the message can say "(formed by ##)". Effort: small-medium; the data (`loc`, `exp`, flags) is already carried on `ppToken` and through `consumePragma` (line 84, 104). Tests: `audit_r4_loc_test.go` already checks the data; add tests that assert the diagnostic text contains the macro name and the use line.

## 10. Work breakdown (in order)

| # | Step | Files | Effort |
|---|---|---|---|
| 1 | `cAttribute.prefix/args`; keep `nyancc::`/`gnu::` known attributes; `__has_c_attribute` for them; diagnostics for malformed forms | `attributes.go`, `attribute_warnings.go`, tests `attributes_test.go`, `audit_r6_constraints_*` | small |
| 2 | `__attribute__((...))` parser onto the same representation (all positions), plus `__has_attribute`/`__GNUC__` decision (not defining `__GNUC__` is probably wiser) | `attributes.go`, `parser.go`, `declaration_specifiers.go`, `declarator.go`, `statements.go`, `fallthrough.go` | small-medium |
| 3 | Clean-up on locals: synthesized `fn(&x)` call, `intStatement{op:"cleanup"}`, VM-style jump diagnostic, plan generalisation (`scopeAction`), lowering `runScopeActions`, memory residency | `statements.go`, `vm_scope.go`, `vla_scopes.go` (rename `scope_plan.go`), `lowering.go`, `lower_vla.go`, `lower_storage.go`, `setjmp_parse.go` walker (visit cleanup stmts), `unit_symbols.go` | medium |
| 4 | Clean-up on parameters (seed active list, force memory) | `declarator.go`, `parser.go` (`intParameter`), `unit_parser.go`, `lowering.go` | small-medium |
| 5 | `[[nyancc::scope]]` on `for` | `statements.go`, `loop_parse.go`, `vla_scopes.go`, `lower_loops.go`, `lowering.go` | small |
| 6 | Inline `defer` (`[[nyancc::defer]]` statement) with restrictions | `statements.go`, `vla_scopes.go`, `lowering.go` | small-medium |
| 7 | Macro-origin diagnostics (section 9.1) | `lex_spike.go`/`source_loc.go`, `attributes.go`, `preprocessor_pragma.go` | small-medium (independent) |
| 8 | **Decision point** with nyanjit: entries (5), TLS cost (6.3), freestanding checkpoint | design | n/a |
| 9 | `__nyancc_checkpoint`/`__nyancc_resume`, hidden head, record push/pop as scope actions of a new kind, `raise` runtime in `library/unwind.c`, boundary entry thunks | `lowering.go`, `object.go`, `hosted_library.go`, `go_assembly_runtime.go`, `library/`, `headers/stdunwind.h`, `program.go` | large |
| 10 | Unwind-safe `qsort/bsearch/call_once`, symbol selection by header | `library/unwind_*.c`, `standard_library.go` | medium |

## 11. Risks and unknowns, ranked

1. Entry distinction for "nyancc-to-nyancc through a pointer is not a boundary" (5): cannot be solved by naming alone; needs return-address inspection or a conservative rule.
2. Cost of the thread-local head (6.3): a C call per registered scope in all environments; may be unacceptable for hot scopes; a landing-pad design or a reserved register would change the whole record scheme.
3. `defer` is inline-only in phase 1 and cannot be run by an unwinder; outlining with captures is a medium-large change in the lowerer (17 `slot.area` sites, `Var` fast path).
4. `hasSetjmp` blunt memory-residency for `try` functions, and VLA/heap leak in unwound frames (record the implicit VLA release).
5. Freestanding builds have no `_setjmp`; unwinding there needs an assembly checkpoint.
6. Node/limit growth: k clean-ups times r exits inline; the 16,384-node cap and the frame budget; mitigated by exit ladders if observed.
7. Go-assembly direct (leaf-only) functions cannot contain clean-ups; documented limitation.
8. Gcc divergence on jumps past clean-up declarations (intended); differential tests must exclude them.
9. `__attribute__` semantics for `aligned`/`packed` remain unimplemented, so accepting the syntax could mask them; keep a warning for the two.

## 12. Requests for the nyanjit session (only if the corresponding phase is pursued)

- Phase 1-2: none.
- Boundary detection (section 5, option 1): an IR operation or builder method to obtain the function's return address (and frame address), usable in Go-ABI and C-ABI functions, on arm64 and amd64.
- Cheaper thread-local head: a way to reserve a callee-preserved register or access the thread pointer (`tpidr_el0`, `fs:0`) inline from generated code, so that the head can be a fixed TLS offset in nyancc-owned TLS without a C call.
- Longer term: frame layout description for `.eh_frame` (already in TODO.md), enabling the zero-cost option 5 in the design.

## 13. Test plan (reusing existing harnesses)

- **Differential vs gcc `cleanup`**: nyancc accepts `[[gnu::cleanup(f)]]`, gcc 13 accepts the same spelling under `-std=c2x`, so the same source runs on both and `fuzz_diff_test.go`'s `runGccBatch` can compare traces. Extend `fuzz_jump_test.go`/`fuzz_stmt_test.go` generators with clean-up declarations that append to a global trace buffer: families for `break`, `continue`, `goto` out and back, `return` in nested blocks, `switch` fall-through and `case` into blocks without crossing the declaration, loops with clean-ups in `for` init, nested `for`, VLAs mixed with clean-ups (ordering of VLA release versus clean-up, a VLA declared after a clean-up object), parameters (compare with gcc only where gcc runs the clean-up on parameters; gcc does not support `cleanup` on parameters in all versions: model it with a wrapper local for the differential).
- **Constraint matrix** (`audit_r6_constraints_*`, `docs/constraint-matrix.md`): add rows for the clean-up constraints (violating and near-miss valid probes), jump rules, `defer` restrictions, `nyancc::scope` placement, `__attribute__` positions.
- Both entry ABIs and `-emit-object`: run every program through C and Go entries (`requireJITHost` patterns), ELF objects linked with gcc, and QEMU amd64 for the plan refactor.
- Return-value ordering: `return f()` where a clean-up modifies a global read by `f` earlier; `return x` of an object whose clean-up clobbers it (value must be the pre-clean-up value).
- Large frame: a function with a 32 KiB object plus a clean-up and a VLA, with `return`, `break`, and `longjmp` over it (clean-ups are not run by `longjmp`).
- Preprocessor-built forms (add to `audit_r4_pragma_test.go` / `attributes_test.go` / a new `audit_pp_attr_test.go`): every row of the section 9 table as a probe: `CLEANUP(f)` defined as `[[nyancc::cleanup(f ## _impl)]]`, `nyancc ## _ns`, `clean ## up`, `:` `##` `:`, pasted `__name__` forms, `NAME` itself a macro, macro inside macro arguments, `__attribute__((CAT(clean,up)(f)))`, `[[defer]]` built by macro, `_Pragma` with `#`-built strings and `##`, `_Pragma` in macro arguments, `#pragma pack(push, N)` (assert not expanded, like gcc on Linux), STDC pragma with macro operand (assert error with the macro name), `_Pragma("once")`, and **diagnostics**: malformed pasted attribute and pragma must name the macro and the use line (new expectation once 9.1 is implemented).
- Unwinding phase (later): the design's generator vs a Go model; boundary tests for glibc `qsort` vs bundled; counting-allocator test for the scratch buffer; `longjmp` restoring the chain.
- Performance: nested clean-up scopes in a hot loop against gcc; record the TLS-call cost separately.

## 14. What was verified by running versus read

Run: all preprocessing and attribute behaviour in section 9; that `nyancc::cleanup`, `nyancc::scope` (on `for`) and parameter clean-up attributes are accepted and ignored today; VLA goto/case diagnostics; `__attribute__` rejection; `__has_c_attribute` results; gcc 13 comparisons.
Read only: everything about the lowering (plan, `releaseVLA`, return ordering, parameter materialisation, entry symbols, setjmp binding, TLS implementations, large-frame limits), the clean-up design in `statements.go`/`vla_scopes.go` (not implemented, so no experiment was possible), the effort and cost estimates.


## Addendum (2026-12-06): setjmp/longjmp as built-ins

Decision by the user: `setjmp` and `longjmp` become built-ins, because the Go ABI cannot use libc's implementation anyway. See docs/DESIGN-unwind.md 3.2. This changes two findings above: item 6 (the checkpoint calls libc `_setjmp` and is unavailable under `-ffreestanding -nostdlib`) is superseded, since the checkpoint is now nyancc's own in every mode, and risk 5 (freestanding has no `_setjmp`) disappears. New items for the plan: the checkpoint/resume operations (a request to the nyanjit session), the nyancc-owned `jmp_buf` contents with glibc's size, and the Go-ABI stack-movement question, which has not been studied yet.
