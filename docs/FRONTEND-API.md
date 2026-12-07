# The front end as a library: `github.com/nyanjit/nyancc/frontend`

nyancc's preprocessor, parser and type checker are available as Go packages that do not pull in the code generator, the JIT, the emitters, the bundled C library or purego. They answer the questions a tool asks of a C header or source: what does it declare, with which types, what are the sizes, alignments and member offsets on a given target, what are the constants, what went wrong and where.

| Package | Contents |
|---|---|
| `github.com/nyanjit/nyancc/frontend/cparse` | `Config`, `Parse`, `Preprocess`, `Unit`, `Symbol`, `Diagnostic` with stable codes, `Token`, `MacroDef`, `ConstValue`, the warning policy |
| `github.com/nyanjit/nyancc/frontend/ctypes` | `Type` (kind, size, alignment, qualifiers, pointee, array length, function signature, record members with offsets and bit positions, enum constants, C spelling) and `Target` (the data model of a machine) |

**Stability: this is v0. There is no compatibility promise.** Names, fields and behaviour can change in any commit. The module is still `nyancc`; the import path and a split into a separate module are open decisions (docs/PLAN-frontend-library.md, section 9).

v0 exposes signatures, declarations, types and layout, constants, attributes, diagnostics, tokens and macros. It does not expose statements or expressions (the parser's internal tree is shaped by the code generator). Function bodies are parsed and checked, but a tool sees only the function's signature.

## Example: dump the layout of every record

```go
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/nyanjit/nyancc/frontend/cparse"
	"github.com/nyanjit/nyancc/frontend/ctypes"
)

func main() {
	src, _ := os.ReadFile(os.Args[2])
	target, err := ctypes.TargetFor(os.Args[1]) // "amd64", "arm64", "386", ...
	if err != nil {
		panic(err)
	}
	unit, err := cparse.Parse(context.Background(), os.Args[2], src, cparse.Config{Target: target})
	if err != nil { // a bad Config or a canceled context; source problems are diagnostics
		panic(err)
	}
	for _, d := range unit.Diagnostics {
		fmt.Fprintln(os.Stderr, d)
	}
	for sym := range unit.Filter(cparse.TagSymbol) {
		t := sym.Type
		fmt.Printf("%s: size %d, align %d\n", t, t.Size(), t.Align())
		for _, m := range t.Members() {
			if m.IsBitField {
				fmt.Printf("  %s: bit %d, width %d\n", m.Name, m.BitOffset, m.BitWidth)
			} else {
				fmt.Printf("  %s: offset %d, %s\n", m.Name, m.Offset, m.Type)
			}
		}
	}
}
```

Source from a file system: `cparse.ParseFS(ctx, fsys, "dir/main.c", cfg)` and `cparse.PreprocessFS` read the main source from any `fs.FS` (`os.DirFS`, `embed.FS`, `fstest.MapFS`, a zip). The name is the slash-separated path in `fsys` and the name positions carry; unless `cfg.SourceDir` is set, quoted includes search the file's own directory in `fsys` first. A missing, unreadable or over-limit file is an error, not a diagnostic. The include roots (`SourceDir`, `Quote`, `Include`, `System`, `After`) were already `fs.FS` values.

The root compiler has the same: `(*nyancc.Config).UnitFS(fsys, "dir/main.c", warn)` returns a `TranslationUnit` for `CompileProgram` and friends. Quoted includes of the main file are found in its directory of `fsys`; the configured `-I`, `-isystem` and similar directories stay on disk, and the bundled headers are searched last, as for a file on disk (`UnitOptions`).

The same program is the runnable test `Example_layout` in `frontend/cparse/example_test.go`. The numbers are the ABI's: they are what gcc prints for the same declarations on that target (the layout fuzzer compares them with gcc on the host; the 386 numbers are checked against the i386 psABI by hand-written tables).

## Example: list the functions a header declares

```go
unit, _ := cparse.Parse(ctx, "api.h", src, cparse.Config{})
for fn := range unit.Functions() { // iter.Seq[cparse.Symbol]
	var params []string
	for _, p := range fn.Func.Params {
		params = append(params, p.Type.Declare(p.Name)) // "const char *path"
	}
	fmt.Printf("%s %s(%s) at %s\n", fn.Func.Result, fn.Name, strings.Join(params, ", "), fn.Pos)
}
```

`Example_functions` runs it. `fn.Defined` tells a body from a declaration, `fn.Func.Variadic`, `Noreturn` and `Inline` are what they say, `fn.Attributes` lists the attributes as written, `fn.Storage` and `fn.Linkage` follow the declaration. Functions from included headers are listed too, in translation order; filter by `fn.Pos.File`.

## Config

`cparse.Config` is the single configuration struct of the front end. The zero value is valid: host target, C23, hosted, the bundled C23 headers, default limits, every warning on.

| Field | Meaning |
|---|---|
| `Target` | `ctypes.Target`; zero means the host. `ctypes.TargetFor("386")` etc. |
| `Standard` | `cparse.C23` or `cparse.GNU23` (named variadic macro parameters, alternate keywords such as `__inline__`, zero-length arrays, flexible-array structures as last members, stray `;`, function pointer to `void *`) |
| `Freestanding` | `__STDC_HOSTED__ 0` |
| `Macros`, `NoPlatformMacros` | `-D` and `-U` in order (`cparse.Define("X=1")`, `cparse.Undefine("X")`); `-undef` |
| `SourceDir` | `fs.FS` holding the main source's directory, for `#include "x.h"` next to it |
| `Quote`, `Include`, `System`, `After` | `[]fs.FS` search roots: `-iquote`, `-I`, `-isystem`, `-idirafter` |
| `NoStandardHeaders` | `-nostdinc`: leave out the bundled headers (`github.com/nyanjit/nyancc/headers`) |
| `ForcedIncludes` | `-include`: names looked up in `SourceDir`, then like a quoted include |
| `Features` | `UContextNoSigmask`, `UnwindLongjmp`, `BluntSetjmpMemory`: the compiler's translation options |
| `Warnings` | `cparse.WarningPolicy` (the same type the compiler's `-w`, `-Werror`, `-Wno-x` fill in) |
| `Warn` | optional callback for each kept diagnostic as it is produced |
| `Limits` | see below |
| `Time` | translation time of `__DATE__` and `__TIME__`; fix it for reproducible output |

No file system is touched except through the `fs.FS` values: the front end never opens a path of its own, so an embedder decides what a header can see. File names in positions are virtual: the main source keeps the name passed to `Parse`; files of `SourceDir` are named relative to it; the other roots are `quote0/`, `include0/`, `system0/`, `after0/` (the index counts within the list) and `standard/` for the bundled headers.

**Include paths.** A quoted include searches the including file's directory first. `#include "../x.h"` is accepted when the path, joined to that directory, stays inside the include root the including file was found in (a header at `include0/a/b.h` may name `../c.h`, that is `include0/c.h`); a path that climbs out of the root, an absolute path and a path with a backslash are rejected: `include file "../x.h" not found: the path "../x.h" leaves the include root "source" (from "source")` (E0201). `./x.h` and `a/../x.h` are cleaned and accepted. `#embed` follows the same rule.

### Limits and safety on untrusted input

All limits are in `Config.Limits`; zero selects a default chosen so that the defaults together bound the work for a hostile input:

| Limit | Default | Meaning |
|---|---|---|
| `MaxSourceBytes` | 16 MiB | the main source and every included or embedded file |
| `MaxIncludeDepth` | 100 | `#include` nesting |
| `MaxTokens` | 4,194,304 | preprocessing tokens of the unit, after macro expansion |
| `MaxMacroExpansion` | 65,536 | tokens one macro-expanded chunk may grow by (also the upper bound: a larger value does not raise it); the total work of macro substitution is bounded separately inside the preprocessor |
| `MaxDiagnostics` | 1000 | kept diagnostics; the rest are counted in `Unit.DroppedDiagnostics` |

The parser's recursion is bounded at 10,000 levels (`nesting is too deep`, E0901). A `context.Context` is honoured in the lexer (every 256 tokens), in the preprocessor (every 256 lines) and in the parser (every 256 steps); `Parse` returns an error wrapping `ctx.Err()` when it ends the work. A panic inside the front end is recovered at the API boundary and returned as an `E0F01` diagnostic carrying the panic value and the innermost frames; the unit is then empty. `FuzzParse` and `TestDamagedInput` (truncated, damaged and random inputs under a deadline) check that no input panics or hangs; neither has found a failure (a 40 s fuzz run executed 1.1 million inputs).

`Parse` and `Preprocess` are safe to call from many goroutines at once, with different targets and configurations (`TestConcurrentTargets`, run under `-race`). A `Unit` is read-only and safe for concurrent use. Output is deterministic: the same source, `Config` and file systems give byte-identical diagnostics, symbols and macros (`TestDeterminism`); symbols are sorted in translation order, macros by name.

## Unit

`Parse` returns `*Unit` (never nil without an error). `Diagnostics` holds the warnings (after the policy), then the error that ended the parse, if any. **v0 reports at most one error**: the parser stops at the first one. `Complete` is false then, and `Symbols()` holds what was declared before it (the declaration that failed may be half there). A source error is never a Go `error`; `unit.HasErrors()` tells.

`Symbols()`, `Lookup(name)` (functions, objects, typedefs, enumerators), `LookupTag(name)`, `Filter(kinds...)`, `Functions()`, `Objects()`, `Typedefs()` (these four are `iter.Seq[Symbol]`), `Macros()`, `Tokens()`.

A `Symbol` carries `Name`, `Kind` (function, object, typedef, enumerator, tag), `Type`, `Pos`, `Storage` (none, static, extern), `Linkage`, `ThreadLocal`, `Defined` (a body, an initializer or tentative definition, a complete tag), `Attributes`, and by kind `Func` (parameters with names and types, result, variadic, noreturn, inline, definition position), `HasInitializer`, `Const` (the folded value of an enumerator or of an object with a constant initializer: an integer as `*big.Int` with `Int64()` and `Uint64()`, a finite float exactly as `*big.Float` with the precision of its type, or a char array's string), `TypedefOf` (the typedef a typedef was written in terms of: `typedef size_t T;` gives `size_t`) and `Enum` (the enum type of an enumerator).

`Preprocess` runs the preprocessor only and returns `Tokens()` (kind, text, exact spelling, position, white space before, and the chain of macro invocations each token came out of) and `Macros()` (name, parameters, body, position of the `#define`, predefined or not).

Known limits of v0:

- A use of a typedef name in a declaration is resolved to the type it names: `size_t strlen(...)` has result `unsigned long`. The typedef itself is a `Symbol` with its `TypedefOf` chain. Keeping the spelling would need a field in the parser's type, which is compared with `==` throughout the code generator.
- Block-scope entities are not listed; positions are of the declarator name.
- Objects with a non-constant or aggregate initializer have no `Const`.
- A diagnostic's `Notes` hold the macro expansion chain (where the parser reports it) and, for preprocessor errors, the include chain; an error found while parsing an included file does not name the includer.
- Attributes of record members and parameters are not exposed.

## Types: `ctypes`

`ctypes.Type` is a snapshot value; the zero `Type` has `Kind() == Invalid`. Kinds: void, bool, the char and integer types, `BitInt` (`Bits()` is N), float, double, long double, `Complex` (`Elem()` is the component), pointer, array, function, struct, union, enum and `nullptr_t`; `Qualifiers()` is const, volatile, restrict and `_Atomic`. `Size()`, `Align()` are in bytes for the type's target (0 for void, functions and incomplete types; `Complete()` and `IsVLA()` distinguish). `Elem()`, `Len()`, `IsIncompleteArray()`, `Result()`, `Params()`, `Variadic()`, `Tag()`, `Members()` (name, type, `Offset`, `BitOffset` from the start of the record, `BitWidth`, `IsBitField`, `Align`, `Anonymous`, `Flexible`), `HasFlexibleArray()`, `Pack()` (the `#pragma pack` in effect), `Underlying()` and `Constants()` for enums. `String()` is the C spelling (`int (*)(const char *, ...)`, `struct S`, `enum <anonymous>`) and `Declare("name")` spells a declaration (`int (*callback)(int)`).

## Targets

`ctypes.Target` is data: the sizes and alignments of the scalar types, the signedness of `char` and `wchar_t`, the long double format, `_Alignof(max_align_t)`, `__int128`, the lock-free atomic size and the `va_list` layout. `ctypes.TargetFor(arch)` accepts `amd64`, `arm64`, `riscv64`, `loong64`, `ppc64le` (Linux, the targets the code generator supports) and `386` (Linux ILP32: **layout and parsing only, experimental**; the compiler's backend still rejects 386 with "386 is unsupported by the LP64 C integer model"). Every front-end query uses the target given in `Config.Target`; two units for two targets can be parsed in one process, concurrently.

| | amd64 | arm64 | 386 | riscv64, loong64, ppc64le |
|---|---|---|---|---|
| `char` | signed | unsigned | signed | riscv64, ppc64le unsigned; loong64 signed |
| `wchar_t` | int | unsigned int | int | int |
| short, int (size/align) | 2/2, 4/4 | 2/2, 4/4 | 2/2, 4/4 | 2/2, 4/4 |
| `long`, pointer, `ptrdiff_t` (size/align) | 8/8 | 8/8 | 4/4 (`size_t` is `unsigned int`) | 8/8 |
| `long long` | 8/8 | 8/8 | 8/4 | 8/8 |
| `double` | 8/8 | 8/8 | 8/4 | 8/8 |
| `long double` | x87, 16/16 | binary128, 16/16 | x87, 12/4 | none |
| `__int128` | layout only, 16/16 | layout only, 16/16 | no | no |
| `intmax_t`, `int64` | long | long | long long | long |
| `va_list` | 24-byte array of one record | 32-byte record (AAPCS64) | `char *` | none |
| bit-fields | SysV rules | AAPCS64 rules (an unnamed bit-field raises the record's alignment) | SysV rules | rejected ("bit-fields are unsupported") |
| `max_align_t` alignment | 16 | 16 | 16 | 16 |
| atomic operations without the library | up to 8 bytes | 8 | 8 | 8 |
| byte order | little | little | little | little |

riscv64, loong64 and ppc64le keep the limits they always had in the front end (no long double, bit-fields or `va_list`). Plain `char` follows the psABI of each target: unsigned on arm64, riscv64 and ppc64le, signed on amd64, 386 and loong64 (docs/IMPLEMENTATION_DEFINED.md, "Plain char"). `Target.PlainCharSigned()` reports the effective signedness, which is the default of the architecture unless the Target was made with `Target.WithPlainChar(c)`: `c` is `ctypes.CharDefault`, `CharSigned` (`-fsigned-char`) or `CharUnsigned` (`-funsigned-char`), and the result is a new Target value (no global state: sessions with different overrides may run concurrently). `__CHAR_UNSIGNED__`, `CHAR_MIN`/`CHAR_MAX`, character constants and the type of `char` objects follow it. `nyancc.Config.Char` (a `CharSigning`, alias of `ctypes.CharSigning`) is the driver-level field, and `Config.Frontend()` applies it to the Target. The go_abi arity limits (entry 6 or 8 scalar words, outbound Go call 7 to 16) are backend facts, not C ABI facts: `Target.WithGoABILimits(entry, call)` sets them, the root package fills them from nyanjit's abi package (`Config.Frontend()` does), and a bare `cparse` caller gets the smallest limits (6 and 7).

The predefined macros (`__SIZEOF_*__`, `__SIZE_TYPE__`, `__INT64_TYPE__`, `__LP64__` or `__ILP32__`, `__CHAR_UNSIGNED__`, the limits) are computed from this data, so 386 gets a correct ILP32 set (`__SIZE_TYPE__` is `unsigned int`, `__INT64_TYPE__` is `long long`, `__SIZEOF_LONG_DOUBLE__` is 12). The bundled headers (`stddef.h`, `stdint.h`, `limits.h`) are still written for LP64: for 386 use `-nostdinc` and your own headers, or the `__SIZE_TYPE__` family of macros.

## Diagnostics

A `Diagnostic` has a `Severity` (error or warning; a warning the policy made an error is an error), a stable `Code`, the `Option` (the `-W` name of a warning), the `Message`, a `Pos` (file, line, column in bytes, 1-based) and `Notes` ("in expansion of macro X" with the invocation's position, "in file included from ..."). `String()` formats `file:3:5: error: message [E0301]` and one `note:` line per note. The text changes between releases; the code does not.

Codes are assigned by a table in `cparse/codes.go` (message pattern to code) instead of at each of the 570 places that produce a message, so a code can be added or refined without touching the parser. The first matching rule wins; an unmatched message gets `E0001` (error) or `W0001` (warning); a panic gets `E0F01`. Codes are never renumbered, and a later rule may take messages from `E0001`. The table is exported as `cparse.Codes()`; each rule's example is tested to be classified by that rule. Current table (51 entries):

| Code | Name | Matches (regular expression) | Example |
|---|---|---|---|
| E0101 | unterminated-construct | `^unterminated (literal\|block comment\|comment\|string\|character\|attribute\|macro parameter list\|__VA_OPT__)` | unterminated block comment |
| E0102 | invalid-source-character | `invalid UTF-8\|unsupported source character\|invalid universal character\|not in NFC\|form feed or vertical tab\|backslash` | invalid UTF-8 source character |
| E0103 | invalid-literal | `^invalid (string literal\|floating constant\|or out of range\|long double constant\|character)\|floating constant is\|integer constant is out of range\|invalid .* literal\|character constant\|literal` | invalid floating constant |
| E0201 | include | `#include\|include file\|include search\|include depth\|source path\|header name\|in included file` | include file "x.h" not found |
| E0204 | error-directive | `^#error` | #error stop |
| E0205 | embed | `embed\|^resource\|resource path\|resource query` | embed resource "x" not found |
| E0206 | pragma | `pragma\|_Pragma\|STDC` | invalid STDC pragma |
| E0203 | conditional-directive | `conditional group\|#else\|#endif\|#elif\|preprocessing expression\|expected a macro name after defined\|defined is\|defined cannot\|__has_include\|#if` | unterminated conditional group |
| E0202 | macro | `macro\|__VA_\|'##'\|object-like\|unterminated invocation\|expected operands for\|stringif` | macro "F" expects 2 arguments, got 1 |
| E0207 | directive | `preprocessing directive\|#line\|#undef\|#define\|#include_next\|directive` | unsupported preprocessing directive #foo |
| E0901 | nesting-too-deep | `nesting is too deep\|too many derived types` | nesting is too deep (more than 10000 levels) |
| E0902 | limit-exceeded | `too large\|larger than\|too many preprocessing tokens\|exceeds target limits\|static storage is too large\|more than \d+` | too many preprocessing tokens (more than 10) |
| E0703 | static-assertion | `static assertion\|static_assert` | static assertion failed: boom |
| E0704 | constexpr | `constexpr` | constexpr requires a complete object type |
| E0802 | go-abi | `go_abi\|extern "Go"\|Go call\|Go-ABI\|Go function` | extern "Go" requires a function declaration |
| E0803 | unwind-or-jump | `setjmp\|longjmp\|unwind\|cleanup\|defer\|returns twice\|raise\|async-signal\|signal` | cleanup argument: x |
| E0801 | attribute | `attribute\|nodiscard\|noreturn\|deprecated` | unknown standard attribute "x" |
| E0301 | conflicting-declaration | `^conflicting \|previously declared as\|redeclaration\|declared with a different\|has a different kind\|incompatible redeclaration\|different members` | conflicting declaration of "x" |
| E0302 | redefinition | `^duplicate (definition\|local\|parameter\|enumerator\|record member\|label\|macro\|case\|default)\|duplicate definition` | duplicate definition of function "f" |
| E0404 | invalid-enum | `enum` | unknown enum tag "E" |
| E0303 | undeclared-entity | `^undefined \|unknown identifier\|unresolved\|^unknown \|record has no member\|goto to undefined\|is not visible` | undefined function "f" |
| E0304 | invalid-specifiers | `specifier\|storage class\|type specifiers\|^duplicate (auto\|signed\|unsigned\|thread_local\|constexpr\|static)` | multiple storage classes |
| E0306 | definition-or-linkage | `tentative\|inline\|linkage\|must be defined\|storage duration\|thread_local\|thread-local` | internal tentative object "x" has incomplete type |
| E0401 | incomplete-type | `incomplete\|requires a complete` | static object has incomplete type |
| E0402 | invalid-array | `array\|bound\|variable length\|variably modified\|VLA` | expected positive integer array bound |
| E0403 | invalid-record | `record\|member\|bit-field\|flexible\|offsetof\|union` | invalid bit-field "x" |
| E0406 | alignment | `alignment\|aligned` | unsupported alignment |
| E0405 | unsupported-type | `unsupported .*type\|long double\|_BitInt\|_Atomic\|atomic type\|complex\|decimal float\|va_list is unsupported\|nullptr` | decimal floating types are unsupported |
| E0505 | generic-selection | `generic` | no generic association matches controlling type |
| E0506 | builtin | `built-in\|__builtin\|va_arg\|va_start\|va_list\|variadic\|checked arithmetic\|memory order\|atomic` | va_start requires a variadic function |
| E0502 | call | `argument\|function expects\|expects .* arguments\|too many arguments` | function expects 2 arguments, got 1 |
| E0602 | return | `return` | void function cannot return a value |
| E0601 | jump | `break\|continue\|goto\|fallthrough\|switch\|case \|default\|label` | continue outside a loop |
| E0603 | condition | `condition must\|scalar condition` | if condition must have scalar type |
| E0701 | constant-expression | `constant expression\|constant is\|division by zero\|constant shift\|overflow\|outside the range\|static address\|static initializer\|constant record` | expected an integer constant expression |
| E0702 | initializer | `initializer\|string literal too long\|excess\|designator` | excess aggregate initializer elements |
| E0305 | invalid-declarator | `declarator\|declaration requires\|typedef\|void parameter\|parameter\|object cannot have void\|function definition\|function specifier` | declaration requires a declarator |
| E0501 | invalid-operands | `operator\|operand\|requires (a \|an )?(scalar\|integer\|arithmetic\|pointer\|modifiable\|real)\|incompatible\|invalid cast\|conversion\|arithmetic\|dereference\|subscript\|lvalue\|logical\|update\|invalid value` | operator + requires arithmetic operands |
| E0504 | syntax-error | `^expected \|^unexpected \|expected$` | expected ";", got "}" |
| W0101 | cpp | `#warning` | #warning careful |
| W0102 | deprecated-declarations | `is deprecated` | 'f' is deprecated |
| W0103 | unused-result | `attribute nodiscard` | ignoring return value of 'f', declared with attribute nodiscard |
| W0104 | backslash-newline-at-eof | `backslash-newline at end of file` | backslash-newline at end of file |
| W0105 | pragmas | `#pragma pack\|malformed #pragma\|pragma` | malformed #pragma foo |
| W0106 | nyancc-extension | `is a Nyancc extension` | x is a Nyancc extension |
| W0107 | try-unreachable-catch | `no catch clause can ever run` | no catch clause can ever run |
| W0108 | function-pointer-to-void | `conversion between a function pointer and 'void \*'` | conversion between a function pointer and 'void *' |
| E0001 | unclassified | `(any other error)` |  |
| W0001 | unclassified-warning | `(any other warning)` |  |
| E0F01 | internal-error | `(a panic inside the front end)` |  |

## Warning policy

`cparse.WarningPolicy` is the type the compiler uses for `-w`, `-Werror`, `-Werror=name`, `-Wno-name` and `-pedantic`. Every warning nyancc has is on by default. `cparse.WarningNames()` lists the names and `ClassifyWarning(message)` maps a message to its name. `Config.Warnings` applies to the diagnostics the front end produces.

## Mapping from the command line

`nyancc.ParseArgs` stays in the root package (the command line is not part of the front end). `(*nyancc.Config).Frontend()` returns the `cparse.Config` for a compiler configuration, so a program that accepts nyancc's options can reuse them:

| Option | `cparse.Config` field |
|---|---|
| `-target T` | `Target` (with the backend's go_abi limits) |
| `-std=c23`, `-std=gnu23` | `Standard` |
| `-ffreestanding` | `Freestanding` |
| `-D`, `-U`, `-undef` | `Macros`, `NoPlatformMacros` |
| `-iquote`, `-I`, `-isystem`, `-idirafter` | `Quote`, `Include`, `System`, `After` (each directory as `os.DirFS`) |
| `-nostdinc` | `NoStandardHeaders` |
| `-include FILE` | `ForcedIncludes` (the file's directory becomes a last `Quote` root) |
| `-fsigned-char`, `-funsigned-char` | `Target` (`Target.WithPlainChar`; the last one wins) |
| `-fucontext-no-sigmask`, `-funwind-longjmp`, `-fblunt-setjmp-memory` | `Features` |
| `-w`, `-Werror`, `-W...`, `-pedantic` | `Warnings` |
| `-fmax-source-bytes=`, `-fmax-include-depth=` | `Limits` |

The code generator options (`-abi`, `-o`, color) have no counterpart: they concern what happens after parsing. The caller adds `SourceDir` (the directory of the source file) and `Time`.

`Config.Frontend()` was added instead of embedding `cparse.Config` in `nyancc.Config`: embedding would rename the fields the command line code and its tests use (`cfg.IncludeDirs` is a list of directories, `cfg.Std` is the root's `Standard`), while the conversion costs one function and keeps `ParseArgs`, `Args()` and `UnitOptions` as they are. The compiler's own pipeline keeps using `internal/frontend` directly; `TestFrontendAgreesWithPipeline` checks that the published API and that pipeline see the same functions, records and layouts.
