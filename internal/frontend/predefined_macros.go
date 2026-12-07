package frontend

import (
	"fmt"
	"strconv"
	"strings"
)

// A platform macro is a name and its replacement list, spelled as space
// separated words (numbers and identifiers only).
type platformMacro struct{ name, value string }

// maxLiteral spells the largest value of an integer type as a constant of
// that type, with the suffix gcc uses in its own __*_MAX__ macros.
func maxLiteral(t CType) string {
	bits := t.Width
	var max uint64
	if t.Unsigned {
		max = 1<<uint(bits) - 1
	} else {
		max = 1<<uint(bits-1) - 1
	}
	suffix := ""
	switch {
	case t.Rank >= TargetLongLong.Rank:
		suffix = "LL"
	case t.Rank == TargetLong.Rank:
		suffix = "L"
	}
	if t.Unsigned {
		suffix = "U" + suffix
	}
	return strconv.FormatUint(max, 10) + suffix
}

// platformMacros lists the macros that describe the compile target: the
// architecture and ABI, the operating system and the sizes of the types the
// compiler models. Every number is derived from the Target's type model, so it
// cannot disagree with sizeof. It follows the target (the GOARCH of the
// emitted code), never the host. 386 gets its ILP32 macro set from the same
// data as the others.
func platformMacros(target Target) []platformMacro {
	var m []platformMacro
	add := func(name, value string) { m = append(m, platformMacro{name, value}) }
	size := func(t CType) string { return strconv.Itoa(t.Size()) }

	long := target.Integer(ScalarLong, false)
	sizeT, ptrdiffT := target.SizeType(), target.PtrdiffType()
	intMax, uintMax := target.IntMaxType(), target.UIntMaxType()
	intPtr, uintPtr := target.IntPtrType(), target.UIntPtrType()
	int64T, uint64T := target.Int64Type(), target.UInt64Type()
	pointerSize := target.Sizeof(ScalarPointer)
	wchar := targetWideChar(target)
	char := TargetPlainChar(target)
	longDouble := LongDoubleType(target)

	// Operating system: Linux with ELF objects.
	for _, name := range []string{"__linux__", "__linux", "__gnu_linux__", "__unix__", "__unix", "__ELF__"} {
		add(name, "1")
	}

	// Architecture.
	switch target.Arch {
	case "arm64":
		add("__aarch64__", "1")
	case "amd64":
		for _, name := range []string{"__x86_64__", "__x86_64", "__amd64__", "__amd64"} {
			add(name, "1")
		}
	case "386":
		add("__i386__", "1")
		add("__i386", "1")
	case "riscv64":
		add("__riscv", "1")
		add("__riscv_xlen", "64")
	case "loong64":
		add("__loongarch__", "1")
		add("__loongarch_grlen", "64")
		add("__loongarch_lp64", "1")
	case "ppc64le":
		for _, name := range []string{"__powerpc64__", "__PPC64__", "__ppc64__", "__powerpc__", "__PPC__", "__ppc__", "__powerpc", "__PPC", "_ARCH_PPC", "_ARCH_PPC64", "__LITTLE_ENDIAN__"} {
			add(name, "1")
		}
		add("_CALL_ELF", "2")
	}

	// Data model.
	if pointerSize == 4 && long.Size() == 4 && TargetIntType.Size() == 4 {
		add("__ILP32__", "1")
		add("_ILP32", "1")
	} else if pointerSize == 8 && long.Size() == 8 && TargetIntType.Size() == 4 {
		add("__LP64__", "1")
		add("_LP64", "1")
	}

	add("__ORDER_LITTLE_ENDIAN__", "1234")
	add("__ORDER_BIG_ENDIAN__", "4321")
	add("__ORDER_PDP_ENDIAN__", "3412")
	if target.Endian == BigEndian {
		add("__BYTE_ORDER__", "__ORDER_BIG_ENDIAN__")
	} else {
		add("__BYTE_ORDER__", "__ORDER_LITTLE_ENDIAN__")
	}

	if char.Unsigned {
		add("__CHAR_UNSIGNED__", "1")
	}
	add("__CHAR_BIT__", strconv.Itoa(targetChar.Width))

	// Type sizes.
	add("__SIZEOF_SHORT__", size(targetShort))
	add("__SIZEOF_INT__", size(TargetIntType))
	add("__SIZEOF_LONG__", size(long))
	add("__SIZEOF_LONG_LONG__", size(target.LongLong()))
	add("__SIZEOF_POINTER__", strconv.Itoa(pointerSize))
	add("__SIZEOF_FLOAT__", size(TargetFloat))
	add("__SIZEOF_DOUBLE__", size(TargetDouble))
	// The compiler has no long double on the other targets: no macro either.
	if target.HasLongDouble() {
		add("__SIZEOF_LONG_DOUBLE__", size(longDouble))
	}
	add("__SIZEOF_SIZE_T__", size(sizeT))
	add("__SIZEOF_WCHAR_T__", size(wchar))
	add("__SIZEOF_PTRDIFF_T__", size(ptrdiffT))

	// Type names, spelled so that _Generic and typeof match the real types.
	add("__SIZE_TYPE__", sizeT.Name)
	add("__PTRDIFF_TYPE__", ptrdiffT.Name)
	add("__WCHAR_TYPE__", wchar.Name)
	add("__INTPTR_TYPE__", intPtr.Name)
	add("__UINTPTR_TYPE__", uintPtr.Name)
	add("__INTMAX_TYPE__", intMax.Name)
	add("__UINTMAX_TYPE__", uintMax.Name)
	add("__INT8_TYPE__", targetSChar.Name)
	add("__UINT8_TYPE__", targetUChar.Name)
	add("__INT16_TYPE__", targetShort.Name)
	add("__UINT16_TYPE__", TargetUShort.Name)
	add("__INT32_TYPE__", TargetIntType.Name)
	add("__UINT32_TYPE__", TargetUInt.Name)
	add("__INT64_TYPE__", int64T.Name)
	add("__UINT64_TYPE__", uint64T.Name)

	// The 128-bit integer types of GNU code (Linux's <asm/sigcontext.h> has
	// __uint128_t vregs[32]). nyancc has no 128-bit arithmetic, so these are
	// layout-only: a 16-byte object with 16-byte alignment (as on both
	// targets) that no operator accepts.
	if target.Int128 {
		add("__int128_t", "struct { _Alignas ( 16 ) unsigned long long __nyancc_v [ 2 ] ; }")
		add("__uint128_t", "struct { _Alignas ( 16 ) unsigned long long __nyancc_v [ 2 ] ; }")
	}

	// Limits.
	add("__SCHAR_MAX__", maxLiteral(targetSChar))
	add("__SHRT_MAX__", maxLiteral(targetShort))
	add("__INT_MAX__", maxLiteral(TargetIntType))
	add("__LONG_MAX__", maxLiteral(long))
	add("__LONG_LONG_MAX__", maxLiteral(target.LongLong()))
	add("__WCHAR_MAX__", maxLiteral(wchar))
	add("__SIZE_MAX__", maxLiteral(sizeT))
	add("__PTRDIFF_MAX__", maxLiteral(ptrdiffT))

	return m
}

// platformMacroDefinition makes the tokens of one platform macro replacement.
func platformMacroDefinition(value string) macroDefinition {
	var tokens []PpToken
	for i, word := range strings.Fields(value) {
		kind := ppIdentifier
		switch {
		case word[0] == '"':
			kind = ppString
		case word[0] >= '0' && word[0] <= '9':
			kind = PpNumber
		case word[0] != '_' && !(word[0] >= 'a' && word[0] <= 'z' || word[0] >= 'A' && word[0] <= 'Z'):
			kind = ppPunctuator
		}
		tok := builtinToken(kind, word)
		tok.Space = i > 0
		tokens = append(tokens, tok)
	}
	return macroDefinition{replacement: tokens}
}

func (macros macroTable) definePlatform(target Target) {
	for _, m := range platformMacros(target) {
		macros[m.name] = platformMacroDefinition(m.value)
	}
}

// MacroOption is one -D or -U option of a translation unit.
//
// A definition is NAME (the value 1), NAME=VALUE (VALUE may be empty) or
// NAME(parameters)=VALUE for a function-like macro. An Undefine option holds
// only a NAME.
type MacroOption struct {
	Undefine bool
	Text     string
}

// DefineMacro returns the option -DTEXT.
func DefineMacro(text string) MacroOption { return MacroOption{Text: text} }

// UndefineMacro returns the option -UNAME.
func UndefineMacro(name string) MacroOption { return MacroOption{Undefine: true, Text: name} }

func isMacroName(name string) bool {
	if name == "" {
		return false
	}
	for i, r := range name {
		switch {
		case r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}

// applyMacroOptions processes the options in order, after the predefined
// macros and before the first line of the source.
//
// Rules (docs/IMPLEMENTATION_DEFINED.md, "Predefined macros"): the names that
// C23 6.10.10.1 and 6.10.10.2 forbid #define and #undef to touch (__STDC__,
// __STDC_VERSION__, __STDC_HOSTED__, __FILE__, __LINE__, __DATE__, __TIME__,
// __has_include and the like, defined) cannot be defined or undefined here
// either. Every other name, including the platform macros, can be: -D replaces
// an earlier definition of the same name (last one wins, as in gcc, never an
// "incompatible redefinition" error); -U of a name that is not defined is not
// an error.
func (p *preprocessor) applyMacroOptions(options []MacroOption) error {
	for _, option := range options {
		flag := "-D"
		if option.Undefine {
			flag = "-U"
		}
		fail := func(format string, args ...any) error {
			return fmt.Errorf("%s%s: %s", flag, option.Text, fmt.Sprintf(format, args...))
		}
		if strings.ContainsAny(option.Text, "\n\r") {
			return fail("a macro option cannot contain a line break")
		}
		text := option.Text
		name, value, hasValue := strings.Cut(text, "=")
		function := false
		if !option.Undefine {
			if i := strings.IndexByte(name, '('); i >= 0 {
				name, function = name[:i], true
			}
		} else if hasValue {
			name = text
		}
		if !isMacroName(name) {
			return fail("invalid macro name %q", name)
		}
		if name == "__VA_ARGS__" || name == "__VA_OPT__" {
			return fail("%s may occur only in a variadic macro replacement list", name)
		}
		if reservedPredefinedMacro(name) {
			if option.Undefine {
				return fail("cannot undefine predefined macro %s", name)
			}
			return fail("cannot define predefined macro %s", name)
		}
		var line string
		switch {
		case option.Undefine:
			delete(p.macros, name)
			p.memo.invalidate(name)
			continue
		case function:
			head, _, _ := strings.Cut(text, "=")
			if !hasValue {
				value = "1"
			}
			line = "#define " + head + " " + value + "\n"
		default:
			if !hasValue {
				value = "1"
			}
			line = "#define " + name + " " + value + "\n"
		}
		delete(p.macros, name)
		p.memo.invalidate(name)
		saved := p.current
		_, err := p.file(line, "<command line>", 0)
		p.current = saved
		if err != nil {
			return fail("%v", err)
		}
	}
	return nil
}

// headerMacros lists the macros the bundled headers use to spell the types
// and limits that depend on the data model (<stddef.h>, <stdint.h>,
// <limits.h>, <inttypes.h>). They are derived from the Target like the
// platform macros, but live in the compiler's own __NYANCC_ namespace so that
// -undef does not break the headers. On the LP64 targets every value is what
// the headers spelled before.
func headerMacros(target Target) []platformMacro {
	var m []platformMacro
	add := func(name, value string) { m = append(m, platformMacro{name, value}) }
	typ := func(name string, t CType) {
		add("__NYANCC_"+name+"_TYPE__", t.Name)
	}
	limit := func(name string, t CType) {
		add("__NYANCC_"+name+"_MAX__", maxLiteral(t))
		add("__NYANCC_"+name+"_WIDTH__", strconv.Itoa(t.Width))
		if !t.Unsigned {
			// Spelled as the headers always did: the largest value negated,
			// less one, both in the type's own suffix.
			one := "1" + strings.TrimLeft(maxLiteral(t), "0123456789")
			add("__NYANCC_"+name+"_MIN__", "( - "+maxLiteral(t)+" - "+one+" )")
		}
	}
	suffix := func(t CType) string {
		switch {
		case t.Rank >= TargetLongLong.Rank:
			return "LL"
		case t.Rank == TargetLong.Rank:
			return "L"
		}
		return ""
	}
	long, ulong := target.Long(), target.ULong()
	sizeT, ptrdiffT := target.SizeType(), target.PtrdiffType()
	intPtr, uintPtr := target.IntPtrType(), target.UIntPtrType()
	intMax, uintMax := target.IntMaxType(), target.UIntMaxType()
	int64T, uint64T := target.Int64Type(), target.UInt64Type()
	// glibc's fast types: the register-width types for 16 and 32 bits
	// (long on LP64, int on ILP32).
	fast, ufast := TargetIntType, TargetUInt
	if target.Sizeof(ScalarPointer) == 8 {
		fast, ufast = long, ulong
	}

	typ("SIZE", sizeT)
	typ("PTRDIFF", ptrdiffT)
	typ("INTPTR", intPtr)
	typ("UINTPTR", uintPtr)
	typ("INTMAX", intMax)
	typ("UINTMAX", uintMax)
	typ("INT64", int64T)
	typ("UINT64", uint64T)
	typ("INT_FAST16", fast)
	typ("UINT_FAST16", ufast)
	typ("INT_FAST32", fast)
	typ("UINT_FAST32", ufast)
	limit("INT64", int64T)
	limit("UINT64", uint64T)
	limit("INT_FAST", fast)
	limit("UINT_FAST", ufast)
	limit("INTPTR", intPtr)
	limit("UINTPTR", uintPtr)
	limit("INTMAX", intMax)
	limit("UINTMAX", uintMax)
	limit("PTRDIFF", ptrdiffT)
	limit("SIZE", sizeT)
	limit("LONG", long)
	limit("ULONG", ulong)
	limit("LLONG", target.LongLong())
	limit("ULLONG", target.ULongLong())
	add("__NYANCC_INT64_SUFFIX__", suffix(int64T))
	add("__NYANCC_UINT64_SUFFIX__", "U"+suffix(int64T))
	add("__NYANCC_INTMAX_SUFFIX__", suffix(intMax))
	add("__NYANCC_UINTMAX_SUFFIX__", "U"+suffix(intMax))

	// The length modifiers of <inttypes.h>.
	modifier := func(t CType) string {
		switch {
		case t.Rank >= TargetLongLong.Rank:
			return `"ll"`
		case t.Rank == TargetLong.Rank:
			return `"l"`
		}
		return `""`
	}
	add("__NYANCC_PRI64__", modifier(int64T))
	add("__NYANCC_PRIFAST__", modifier(fast))
	add("__NYANCC_PRIPTR__", modifier(intPtr))
	add("__NYANCC_PRIMAX__", modifier(intMax))
	return m
}
