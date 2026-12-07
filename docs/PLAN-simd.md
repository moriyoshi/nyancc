# Plan: SIMD / AVX compiler built-ins

Status: queued, 2026-12-10. Nothing started. Scope and open questions only; a phase 0 study comes first.

## 1. Goal

C programs that use vector types and intrinsics compile and run correctly, and run fast where nyanjit has a matching vector operation:

- the GNU vector extension: `__attribute__((vector_size(N)))` types, element-wise operators, comparisons, `?:`, subscripts, `__builtin_shuffle`, `__builtin_convertvector`, `__builtin_shufflevector`;
- x86 intrinsics: `<emmintrin.h>` (SSE2) first, then `<xmmintrin.h>`, `<pmmintrin.h>`/`<tmmintrin.h>`/`<smmintrin.h>`, `<immintrin.h>` (AVX, AVX2) and the `__builtin_ia32_*` names behind them;
- ARM NEON: `<arm_neon.h>` types and intrinsics (arm64 hosts), and the `__ARM_NEON` macros;
- the feature-test side: `__SSE2__`, `__AVX__`, `__ARM_NEON` and friends follow the target and the options (`-msse2`, `-mavx`, `-mno-...`), `__builtin_cpu_supports`, `target` attributes.

Motivation: Postgres `port/simd.h` (nine files, now handled by a `-U__x86_64__` workaround, docs/REAL-WORLD.md), SQLite and zlib-like code with SSE paths, user code written against `<immintrin.h>`.

## 2. What exists

- The front end has no vector type kind; `vector_size` is an unknown attribute.
- nyanjit has 128-bit vector operations (Builder `OpVConst`, lane insert and narrow operations, SSE2/NEON/LSX native, vector Vars). nyanjit emits 128-bit vectors only; 256-bit AVX values have no native representation (confirmed by the nyanjit session, 2026-12-09).
- `asyncPreempt` saves full 128-bit vector registers on arm64 and amd64 in Go 1.27.4, so vector code is not a preemption obstacle (nyanjit, 2026-12-09).

## 3. Design questions (decide in phase 0)

1. **Type model.** A vector kind in `internal/frontend` (element type, lane count, total size 8, 16, 32, 64), with C layout (size, alignment equal to size, passing by value in the C ABI per target: arm64 passes 16-byte vectors in V registers, amd64 in XMM, 32-byte in YMM only with AVX) and GNU rules for conversions and operators. Public `ctypes` needs a vector kind too.
2. **Lowering target.** 128-bit vectors map to nyanjit vector values. 256-bit and wider values need a decision: (a) two 128-bit halves (portable, correct, slower than native AVX; needs no nyanjit API), (b) a nyanjit 256-bit type (nyanjit design change; the user's decision there), (c) scalar loops (fallback only). Recommendation: (a) for correctness first.
3. **Intrinsic coverage by table, not by hand.** Generate `__builtin_ia32_*` and NEON intrinsic lowering from a table that maps each to a sequence of generic vector operations (element-wise ops, lane shuffles, compare+select, saturating arithmetic, movemask via lane extraction and shifts). Where nyanjit has no operation, the table says "scalarized" and a differential test checks it against the compiler's own gcc output.
4. **Headers.** Bundle `emmintrin.h` etc. written in terms of the vector extension and `__builtin_ia32_*` (like gcc/clang), gated by target features; `__m128i` is `long long __attribute__((vector_size(16), may_alias))`. A scalar-loop header was rejected earlier (misleading, docs/REAL-WORLD.md).
5. **Feature macros and options.** `-msse4.2`, `-mavx2`, `-march=`, `-mno-*`, `target("avx2")` attributes; default per architecture (amd64: SSE2; arm64: NEON). Using an intrinsic that needs a feature the target does not enable is an error naming the feature (gcc does the same), not a silent fallback.
6. **Runtime dispatch.** `__builtin_cpu_supports("avx2")` and `__builtin_cpu_init`: needs a host CPU query (cpuid on amd64, hwcap on arm64) in the JIT; objects need a startup helper. Decide whether v1 includes it.
7. **Object output.** `-emit-object`, `-o` and freestanding output must carry vector code too (nyanjit encodes it); `.syso` and Go assembly paths follow only if nyanjit supports vectors there.
8. **386.** SSE2 floats are already used; 128-bit vectors on 386 depend on nyanjit's 386 vector support.

## 4. Phases

0. **Study (1 agent, read-only plus scratch).** Inventory what nyanjit's Builder offers for vectors per target (op list, lane types, compare, select, shuffle, saturating add, min/max, movemask, widening/narrowing, conversions, loads/stores with alignment); inventory gcc's `emmintrin.h` and `arm_neon.h` function lists by frequency in the real-world code we compile; decide section 3's questions; produce the intrinsic-to-IR table skeleton and a test oracle plan (gcc differential on amd64 and arm64).
1. **Vector types and generic operations:** `vector_size`, operators, subscripts, comparisons, `?:`, `__builtin_shuffle`/`shufflevector`/`convertvector`, C ABI passing and returning, structs containing vectors, constants, `sizeof`/`alignof`; 128-bit native, wider as halves. Differential fuzzer against gcc.
2. **SSE2 header and builtins** (`emmintrin.h`, `xmmintrin.h`): the nine Postgres intrinsics first, then the whole header; drop the Postgres `-U__x86_64__` workaround and update docs/REAL-WORLD.md.
3. **NEON** (`arm_neon.h`) for the common integer and float intrinsics.
4. **SSE3/SSSE3/SSE4/AVX/AVX2** via the 128-bit halves model and the target-feature gating; `-m` options; `target` attribute.
5. **cpu_supports / dispatch**, object output, 386.

Each phase ends with: gofmt/vet, full memory-capped suite on arm64, amd64 on vienne, a gcc differential run, and journal/TODO updates.

## 5. Risks

- Type-system reach: vectors touch conversions, `_Generic`, `typeof`, bit-fields and ABI classification; keep the type kind small and test the interactions early.
- Intrinsic count: thousands of names. The table-driven approach and a "reject with the name" default (fail-stop) keep partial coverage honest.
- nyanjit gaps (saturating arithmetic, shuffles by arbitrary constants, movemask) may need new nyanjit operations: collect them in phase 0 and ask the nyanjit session with reproducers; no nyanjit edits from our side.
