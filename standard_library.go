package nyancc

import (
	_ "embed"
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"runtime"
	"slices"
	"strings"
)

//go:embed library/stdatomic.c
var stdatomicImplementation string

//go:embed library/setjmp.c
var setjmpImplementation string

//go:embed library/unwind.c
var unwindImplementation string

//go:embed library/signal.c
var signalImplementation string

//go:embed library/signal_state.c
var signalStateImplementation string

//go:embed library/context.c
var contextImplementation string

//go:embed library/unwind_safe.c
var unwindSafeImplementation string

//go:embed library/unwind_go.c
var unwindGoStubImplementation string

//go:embed library/unwind_thread.c
var unwindThreadImplementation string

//go:embed library/unwind_thread_stub.c
var unwindThreadStubImplementation string

//go:embed library/stdbit.c
var stdbitImplementation string

//go:embed library/complex.c
var complexImplementation string

//go:embed library/stdlib.c
var stdlibImplementation string

//go:embed library/memalignment.c
var memalignmentImplementation string

//go:embed library/string.c
var stringImplementation string

//go:embed library/memset_explicit.c
var memsetExplicitImplementation string

//go:embed library/exit.c
var exitImplementation string

//go:embed library/fromfp.c
var fromfpImplementation string

//go:embed library/math_pi.c
var mathPiImplementation string

//go:embed library/math_exp.c
var mathExpImplementation string

//go:embed library/math_minmax.c
var mathMinMaxImplementation string

//go:embed library/math_power.c
var mathPowerImplementation string

//go:embed library/c23_strto.c
var c23StrtoImplementation string

//go:embed library/c23_scanf_wrappers.c
var c23ScanfWrappers string

//go:embed library/c23_scanf_char.c
var c23ScanfCharacters string

//go:embed library/c23_scanf_core.c
var c23ScanfCore string

//go:embed library/c23_wscanf_input.c
var c23WscanfInputImplementation string

//go:embed library/c23_wscanf_core.c
var c23WscanfCore string

//go:embed library/c23_wscanf_wrappers.c
var c23WscanfWrappers string

var c23NarrowScanfImplementation = c23ScanfCharacters + "\n" + c23ScanfCore + "\n" + c23ScanfWrappers
var c23WideScanfImplementation = c23ScanfCharacters + "\n" + c23WscanfInputImplementation + "\n" + c23WscanfCore + "\n" + c23WscanfWrappers

//go:embed library/c23_uchar.c
var c23UcharImplementation string

//go:embed library/c23_printf.c
var c23PrintfImplementation string

//go:embed library/time.c
var timeImplementation string

type libraryDefinition struct {
	accepts              func(string) bool
	source, name, header string
}

var stdatomicLibrary = libraryDefinition{
	accepts: func(name string) bool {
		switch name {
		case "atomic_flag_test_and_set", "atomic_flag_test_and_set_explicit",
			"atomic_flag_clear", "atomic_flag_clear_explicit",
			"atomic_thread_fence", "atomic_signal_fence":
			return true
		}
		return false
	},
	source: stdatomicImplementation,
	name:   "<nyancc/stdatomic.c>",
	header: "<stdatomic.h>",
}

// signalStateLibrary is the part of the async-signal-safety guard every user
// of it links: the count of running handlers, the hooks and the fail-stop.
// It has no dependencies (library/signal_state.c).
var signalStateLibrary = libraryDefinition{
	accepts: func(name string) bool {
		switch name {
		case asuCheckSymbol, asuTargetSymbol, "__nyancc_asu_fail", "__nyancc_unwind_fatal", "__nyancc_asu_install", "__nyancc_asu_count", "__nyancc_asu_depth", "__nyancc_asu_depth_restore":
			return true
		}
		return false
	},
	source: signalStateImplementation,
	name:   "<nyancc/signal_state.c>",
	header: "<signal.h>",
}

// signalLibrary wraps signal and sigaction: handlers run behind an entry
// thunk (library/signal.c). Hosted programs only.
var signalLibrary = libraryDefinition{
	accepts: func(name string) bool { return name == nyanccSignalSymbol || name == nyanccSigactionSymbol },
	source:  signalImplementation,
	name:    "<nyancc/signal.c>",
	header:  "<signal.h>",
}

// bindSignalLibrary renames the declarations of signal and sigaction of every
// unit to the wrappers of library/signal.c, which put the entry thunk in
// front of the program's handler, unless the program defines the function
// itself or supplied a native binding for the name.
func bindSignalLibrary(units []*frontend.IntTranslationUnit, symbols NativeSymbols) {
	for _, unit := range units {
		for _, decl := range unit.Declarations {
			if decl.Internal || decl.Definition != nil || symbols.Functions[decl.Name] != 0 {
				continue
			}
			switch decl.Name {
			case signalSymbol:
				decl.Name = nyanccSignalSymbol
			case sigactionSymbol:
				decl.Name = nyanccSigactionSymbol
			}
		}
	}
}

var setjmpLibrary = libraryDefinition{
	accepts: func(name string) bool {
		switch name {
		case frontend.SetjmpSymbol, frontend.SigsetjmpSymbol, frontend.SetjmpEnterSymbol, "longjmp", "_longjmp", "siglongjmp":
			return true
		}
		return false
	},
	source: setjmpImplementation,
	name:   "<nyancc/setjmp.c>",
	header: "<setjmp.h>",
}

// interposingSetjmpLibrary is the build of library/setjmp.c for hosted objects
// and executables (not the JIT, which has no interposition point). It also
// defines libc's longjmp family under the __nyancc_x_ names, which the object
// writer exports as weak symbols of the libc names (interposeAliases), and it
// is wanted by every program that uses the unwind chain, not only by one that
// calls setjmp: a native longjmp over a clean-up scope must be caught in a
// program that never calls nyancc's setjmp.
var interposingSetjmpLibrary = libraryDefinition{
	accepts: func(name string) bool { return setjmpLibrary.accepts(name) || unwindLibrary.accepts(name) },
	source:  "#define NYANCC_INTERPOSE 1\n" + setjmpImplementation,
	name:    setjmpLibrary.name,
	header:  setjmpLibrary.header,
}

// interposeAliases maps the object-level names of the interposing functions
// to the libc names they are exported as (docs/DESIGN-unwind.md 2.3).
var interposeAliases = map[string]string{
	"$nyancc$lib$__nyancc_x_longjmp":       "longjmp",
	"$nyancc$lib$__nyancc_x__longjmp":      "_longjmp",
	"$nyancc$lib$__nyancc_x_siglongjmp":    "siglongjmp",
	"$nyancc$lib$__nyancc_x___longjmp_chk": "__longjmp_chk",
}

// contextEntryName is the entry function of every makecontext stack. Its code
// counts as nyancc code for the unwind chain, so the function a context runs has
// a nyancc caller (no boundary record of its own: the context's own boundary
// record at the bottom of the stack stops a raise that nothing catches).
const contextEntryName = "__nyancc_context_entry"

// contextLibrary is library/context.c: getcontext and swapcontext are
// built-ins that call its helpers; setcontext and makecontext are defined
// here. The freestanding build ends a context with no link by the
// exit_group system call, the hosted one by exit(0) as glibc does.
var contextLibrary = libraryDefinition{
	accepts: func(name string) bool {
		switch name {
		case "getcontext", "swapcontext", "setcontext", "makecontext", "__nyancc_getcontext_enter", "__nyancc_context_switch":
			return true
		}
		return false
	},
	source: contextImplementation,
	name:   "<nyancc/context.c>",
	header: "<ucontext.h>",
}

var contextFreestandingLibrary = libraryDefinition{
	accepts: contextLibrary.accepts,
	source:  "#define NYANCC_FREESTANDING 1\n" + contextImplementation,
	name:    contextLibrary.name,
	header:  contextLibrary.header,
}

// ucontextNoSigmaskSource selects the build of library/context.c that
// neither saves nor restores the signal mask (-fucontext-no-sigmask).
func ucontextNoSigmaskSource(source string) string {
	return "#define NYANCC_UCONTEXT_NO_SIGMASK 1\n" + source
}

// unwindLongjmpSource selects the build of library/setjmp.c in which a
// longjmp runs the clean-ups of the scopes it skips (-funwind-longjmp). The
// unwind library has the code for it in every build.
func unwindLongjmpSource(source string) string {
	return "#define NYANCC_UNWIND_LONGJMP 1\n" + source
}

// applyLibraryOptions adjusts the source of a library for the options of the
// program's units: -fucontext-no-sigmask and -funwind-longjmp.
func applyLibraryOptions(library libraryDefinition, units []*frontend.IntTranslationUnit) libraryDefinition {
	if library.name == contextLibrary.name && slices.ContainsFunc(units, func(u *frontend.IntTranslationUnit) bool { return u.UcontextNoSigmask }) {
		library.source = ucontextNoSigmaskSource(library.source)
	}
	if (library.name == setjmpLibrary.name || library.name == signalLibrary.name) && slices.ContainsFunc(units, func(u *frontend.IntTranslationUnit) bool { return u.UnwindLongjmp }) {
		library.source = unwindLongjmpSource(library.source)
	}
	return library
}

var unwindLibrary = libraryDefinition{
	accepts: func(name string) bool {
		switch name {
		case frontend.UnwindPushSymbol, frontend.UnwindEnterSymbol, frontend.UnwindPopSymbol, frontend.UnwindNextSymbol, frontend.TryLinkSymbol, frontend.TryEnterSymbol, "__nyancc_longjmp_unwind", "__nyancc_unwind_handler_mark",
			"__nyancc_chain_snapshot", "__nyancc_chain_check", "__nyancc_ctx_get", "__nyancc_ctx_set", "__nyancc_ctx_stack_id", "__nyancc_ctx_boundary", "__nyancc_try_leave", "__nyancc_try_nomatch", "__nyancc_try_too_many", "__nyancc_try_bad_catch", "__nyancc_raise", "__nyancc_reraise", "__nyancc_go_raise", "__nyancc_go_reraise", "__nyancc_go_ctx_done", "__nyancc_go_try_overflow", "__nyancc_go_try_nomatch", "__nyancc_go_adopt", "__nyancc_unwind_head", "__nyancc_unwind_caller_kind", "__nyancc_native_jump_check":
			return true
		}
		return false
	},
	source: unwindImplementation,
	name:   "<nyancc/unwind.c>",
	header: "<stdunwind.h>",
}

// The thread-exit guard needs pthreads: hosted programs get the real one and
// freestanding programs a stub.
var unwindThreadLibrary = libraryDefinition{
	accepts: func(name string) bool { return name == "__nyancc_thread_guard" },
	source:  unwindThreadImplementation,
	name:    "<nyancc/unwind_thread.c>",
	header:  "<stdunwind.h>",
}

var unwindThreadStubLibrary = libraryDefinition{
	accepts: unwindThreadLibrary.accepts,
	source:  unwindThreadStubImplementation,
	name:    "<nyancc/unwind_thread_stub.c>",
	header:  "<stdunwind.h>",
}

// The three builds differ in how a function that may be entered from outside
// the chain tells its caller (library/unwind.c, "classify"): the JIT hands the
// library a table of code ranges, objects and executables use the section
// nyancc_text and the bounds the linker defines for it. The plain build, below,
// knows nothing and treats every entry as a boundary.
var unwindJITLibrary = libraryDefinition{
	accepts: unwindLibrary.accepts,
	source:  "#define NYANCC_RANGES_TABLE 1\n" + unwindImplementation,
	name:    "<nyancc/unwind.c>",
	header:  "<stdunwind.h>",
}

var unwindObjectLibrary = libraryDefinition{
	accepts: unwindLibrary.accepts,
	source:  "#define NYANCC_RANGES_SECTION 1\n" + unwindImplementation,
	name:    "<nyancc/unwind.c>",
	header:  "<stdunwind.h>",
}

var unwindFreestandingLibrary = libraryDefinition{
	accepts: unwindLibrary.accepts,
	source:  "#define NYANCC_FREESTANDING 1\n#define NYANCC_RANGES_LOCAL 1\n" + unwindImplementation,
	name:    "<nyancc/unwind.c>",
	header:  "<stdunwind.h>",
}

// unwindSafeSymbolPrefix names the bundled qsort, bsearch and call_once
// (library/unwind_safe.c). A unit that includes <stdunwind.h> has its
// references to the standard names renamed to these (bindUnwindSafeLibrary),
// so the bundled code is selected by symbol, never by a macro, and the
// address of the function is the bundled one too.
const unwindSafeSymbolPrefix = "__nyanccsafe_"

// unwindSafeMarker is declared by <stdunwind.h>: its presence in a unit says
// the program wants the unwind-safe library functions.
const unwindSafeMarker = "__nyancc_unwind_safe_library"

func unwindSafeStandardName(name string) bool {
	return name == "qsort" || name == "bsearch" || name == "call_once"
}

// The bundled functions take part in the unwind chain (their code is among
// the ranges a nyancc caller is recognised by), unlike the other <nyancc/...>
// sources, so the unit's name ends in a tag translateIntUnitForTarget tests.
const unwindSafeUnitName = "<nyancc/unwind_safe.c>"

// The gate between go_abi functions and C code that raises (library/unwind_go.c)
// takes part in the chain too.
const unwindGoStubUnitName = "<nyancc/unwind_go.c>"

var unwindSafeLibrary = libraryDefinition{
	accepts: func(name string) bool {
		switch name {
		case unwindSafeSymbolPrefix + "qsort", unwindSafeSymbolPrefix + "bsearch", unwindSafeSymbolPrefix + "call_once":
			return true
		}
		return false
	},
	source: unwindSafeImplementation,
	name:   unwindSafeUnitName,
	header: "<stdunwind.h>",
}

// Freestanding programs have no malloc and no threads: qsort sorts in place
// (heap sort when the array is too large for the stack scratch buffer), and
// call_once is not provided.
var unwindSafeFreestandingLibrary = libraryDefinition{
	accepts: func(name string) bool {
		return name == unwindSafeSymbolPrefix+"qsort" || name == unwindSafeSymbolPrefix+"bsearch"
	},
	source: "#define NYANCC_FREESTANDING 1\n" + unwindSafeImplementation,
	name:   unwindSafeUnitName,
	header: "<stdunwind.h>",
}

// bindUnwindSafeLibrary renames the declarations of qsort, bsearch and
// call_once of every unit that includes <stdunwind.h> to the bundled
// functions, unless the caller supplied a native binding for the name or the
// unit defines the function itself. Other units, and native code, keep the C
// library's functions.
func bindUnwindSafeLibrary(units []*frontend.IntTranslationUnit, symbols NativeSymbols) {
	for _, unit := range units {
		if !slices.ContainsFunc(unit.Declarations, func(decl *frontend.IntFunctionDecl) bool { return decl.Name == unwindSafeMarker }) {
			continue
		}
		for _, decl := range unit.Declarations {
			if decl.Internal || decl.Definition != nil || !unwindSafeStandardName(decl.Name) || symbols.Functions[decl.Name] != 0 {
				continue
			}
			decl.Name = unwindSafeSymbolPrefix + decl.Name
		}
	}
}

// programCreatesThreads reports whether a program creates threads, which is
// when its unwind chains need the thread-exit guard (and its link needs
// pthreads for it). Without thread creation the guard has nothing to watch.
func programCreatesThreads(names map[string]bool) bool {
	return names["thrd_create"] || names["pthread_create"]
}

// Go assembly and .syso code run on whatever thread the Go scheduler picked,
// with thread-local storage the generated package provides: the hosted
// source (a real per-thread chain) applies, with no thread-exit guard.
var unwindGoLibrary = unwindLibrary

var commonLibraryDefinitions = []libraryDefinition{
	stdatomicLibrary,
	setjmpLibrary,
	signalStateLibrary,
	{isStdbitFunction, stdbitImplementation, "<nyancc/stdbit.c>", "<stdbit.h>"},
	{func(name string) bool { return name == "memalignment" }, memalignmentImplementation, "<nyancc/memalignment.c>", "<stdlib.h>"},
	{func(name string) bool { return name == "memset_explicit" }, memsetExplicitImplementation, "<nyancc/memset_explicit.c>", "<string.h>"},
}

var freestandingStringLibrary = libraryDefinition{
	accepts: func(name string) bool {
		switch name {
		case "memccpy", "memchr", "memcmp", "memcpy", "memmove", "memset",
			"strcat", "strchr", "strcmp", "strcpy", "strcspn", "strlen",
			"strncat", "strncmp", "strncpy", "strpbrk", "strrchr", "strspn", "strstr":
			return true
		}
		return false
	},
	source: stringImplementation,
	name:   "<nyancc/string.c>",
	header: "<string.h>",
}

func appendFreestandingStringLibrary(units []*frontend.IntTranslationUnit, symbols NativeSymbols, arch string) ([]*frontend.IntTranslationUnit, error) {
	library := freestandingStringLibrary
	declaresString := func(unit *frontend.IntTranslationUnit) bool {
		return slices.ContainsFunc(unit.Declarations, func(decl *frontend.IntFunctionDecl) bool {
			return !decl.Internal && library.accepts(decl.Name) && symbols.Functions[decl.Name] == 0
		})
	}
	if !slices.ContainsFunc(units, declaresString) {
		return units, nil
	}
	linked, err := frontend.CollectIntSymbols(units, symbols, nil, nil, true)
	if err != nil {
		return nil, err
	}
	required := make(map[string]frontend.CType)
	for decl, symbol := range linked.Targets {
		if linked.UndefinedFunctions[symbol] && library.accepts(symbol) {
			required[symbol] = frontend.DeclarationFunctionType(decl)
		}
	}
	if len(required) == 0 {
		return units, nil
	}
	implementation, err := translateIntUnitForTarget(TranslationUnit{
		Source: library.source, Options: SourceOptions{Name: library.name, IncludeFS: StandardHeaders()},
	}, arch)
	if err != nil {
		return nil, fmt.Errorf("compile %s library: %w", library.header, err)
	}
	// The string implementations are self-contained. Only add referenced
	// definitions that match the program's external declarations.
	implementation.Declarations = slices.DeleteFunc(implementation.Declarations, func(decl *frontend.IntFunctionDecl) bool {
		typ, needed := required[decl.Name]
		return decl.Definition == nil || !needed || !frontend.CompatibleExternalCType(typ, frontend.DeclarationFunctionType(decl))
	})
	return append(units, implementation), nil
}

func standardLibraryDefinitions(arch string, jit bool) []libraryDefinition {
	libraries := []libraryDefinition{
		{isComplexLibraryFunction, complexImplementation, "<nyancc/complex.c>", "<complex.h>"},
		{isStdlibFallback, stdlibImplementation, "<nyancc/stdlib.c>", "<stdlib.h>"},
	}
	libraries = append(libraries, commonLibraryDefinitions...)
	libraries = append(libraries, signalLibrary, unwindSafeLibrary, contextLibrary)
	if jit {
		libraries = append(libraries, unwindJITLibrary, unwindThreadLibrary)
	} else {
		libraries = append(libraries, unwindObjectLibrary, unwindThreadLibrary)
	}
	if arch == "amd64" || arch == "arm64" || arch == "386" {
		if jit {
			libraries = append(libraries, libraryDefinition{isExitFunction, exitImplementation, "<nyancc/exit.c>", "<stdlib.h>"})
		}
	}
	if arch == "amd64" || arch == "arm64" {
		// These units call fenv functions, which 386 lacks (docs/PLAN-386.md).
		libraries = append(libraries,
			libraryDefinition{isFromFPFunction, fromfpImplementation, "<nyancc/fromfp.c>", "<math.h>"},
			libraryDefinition{isMathPiFunction, mathPiImplementation, "<nyancc/math_pi.c>", "<math.h>"},
			libraryDefinition{isMathExpFunction, mathExpImplementation, "<nyancc/math_exp.c>", "<math.h>"},
			libraryDefinition{isMathPowerFunction, mathPowerImplementation, "<nyancc/math_power.c>", "<math.h>"},
			libraryDefinition{isMathMinMaxFunction, mathMinMaxImplementation, "<nyancc/math_minmax.c>", "<math.h>"},
		)
	}
	return libraries
}

func appendStandardLibrary(units []*frontend.IntTranslationUnit, symbols NativeSymbols, arch string, referencedOnly bool) ([]*frontend.IntTranslationUnit, error) {
	var referenced map[string]bool
	if referencedOnly {
		referenced = externalFunctionReferences(units)
	}
	usesThreads := programCreatesThreads(externalFunctionReferences(units))
	// A bundled library can need another that comes earlier in the list (the
	// unwind-safe qsort checks the signal guard, which needs the fail-stop):
	// the list is walked again while something was added.
	for pass := 0; pass < 4; pass++ {
		before := len(units)
		var err error
		passReferenced := referenced
		if pass > 0 {
			// Later passes only look for what a library added so far calls.
			passReferenced = externalFunctionReferences(units)
		}
		units, err = appendStandardLibraryPass(units, symbols, arch, passReferenced, usesThreads)
		if err != nil {
			return nil, err
		}
		if len(units) == before {
			break
		}
	}
	return appendStandardLibraryC23(units, symbols, arch, nil)
}

func appendStandardLibraryPass(units []*frontend.IntTranslationUnit, symbols NativeSymbols, arch string, referenced map[string]bool, usesThreads bool) ([]*frontend.IntTranslationUnit, error) {
	for _, library := range standardLibraryDefinitions(arch, true) {
		if library.name == unwindThreadLibrary.name && !usesThreads {
			library = unwindThreadStubLibrary
		}
		declared, defined := make(map[string]bool), make(map[string]bool)
		referenced := referenced
		library = applyLibraryOptions(library, units)
		if referenced == nil && (library.header == "<setjmp.h>" || library.header == "<stdunwind.h>" || library.header == "<ucontext.h>" || library.header == "<signal.h>") {
			// The header declares every name; only a program that uses
			// the jumps pays for the library.
			referenced = externalFunctionReferences(units)
		}
		for _, unit := range units {
			for _, fn := range unit.Declarations {
				if fn.Internal || !library.accepts(fn.Name) {
					continue
				}
				if referenced == nil || referenced[fn.Name] {
					declared[fn.Name] = true
				}
				if fn.Definition != nil && !fn.InlineDefinition {
					defined[fn.Name] = true
				}
			}
		}
		needed := false
		for name := range declared {
			if !defined[name] && symbols.Functions[name] == 0 {
				needed = true
				break
			}
		}
		if !needed {
			continue
		}
		lib, err := translateIntUnitForTarget(TranslationUnit{
			Source: library.source, Options: SourceOptions{Name: library.name, IncludeFS: StandardHeaders()},
		}, arch)
		if err != nil {
			return nil, fmt.Errorf("compile %s library: %w", library.header, err)
		}
		for _, fn := range lib.Declarations {
			if !fn.Internal && (defined[fn.Name] || symbols.Functions[fn.Name] != 0) {
				fn.Definition = nil
			}
		}
		units = append(units, lib)
		if referenced != nil {
			recordExternalFunctionReferences(lib, referenced)
		}
	}
	return units, nil
}

func externalFunctionReferences(units []*frontend.IntTranslationUnit) map[string]bool {
	referenced := make(map[string]bool)
	for _, unit := range units {
		recordExternalFunctionReferences(unit, referenced)
	}
	return referenced
}

func recordExternalFunctionReferences(unit *frontend.IntTranslationUnit, referenced map[string]bool) {
	frontend.WalkUnitExpressions(unit, func(expr *frontend.IntExpression) {
		if decl := expr.Callee; decl != nil && !decl.Internal {
			referenced[decl.Name] = true
		}
	})
}

type c23CapabilityProbes struct {
	printf, narrowScanf, wideScanf, time func(func(string) (uintptr, error)) bool
}

func appendStandardLibraryC23(units []*frontend.IntTranslationUnit, symbols NativeSymbols, arch string, lookup func(string) (uintptr, error), probes ...c23CapabilityProbes) ([]*frontend.IntTranslationUnit, error) {
	if runtime.GOOS != "linux" || (arch != "amd64" && arch != "arm64") {
		return units, nil
	}
	probe := nativeC23PrintfSupported
	narrowScanProbe := nativeC23NarrowScanfSupported
	wideScanProbe := nativeC23WideScanfSupported
	timeProbe := nativeC23TimeSupported
	if lookup != nil {
		// A supplied lookup is normally a test double, not callable code.
		probe = func(func(string) (uintptr, error)) bool { return true }
		narrowScanProbe = probe
		wideScanProbe = probe
		timeProbe = probe
	}
	if len(probes) != 0 {
		if probes[0].printf != nil {
			probe = probes[0].printf
		}
		if probes[0].narrowScanf != nil {
			narrowScanProbe = probes[0].narrowScanf
		}
		if probes[0].wideScanf != nil {
			wideScanProbe = probes[0].wideScanf
		}
		if probes[0].time != nil {
			timeProbe = probes[0].time
		}
	}
	referenced := externalFunctionReferences(units)
	for _, fallback := range c23LibcFallbacks {
		defined := make(map[string]bool)
		for _, unit := range units {
			for _, fn := range unit.Declarations {
				if fn.Internal || !fallback.accepts(fn.Name) || symbols.Functions[fn.Name] != 0 {
					continue
				}
				if fn.Definition != nil && !fn.InlineDefinition {
					defined[fn.Name] = true
				}
			}
		}
		missing := make(map[string]bool)
		printfChecked, printfSupported := false, false
		timeChecked, timeSupported := false, false
		scanChecked, scanSupported := false, false
		for name := range referenced {
			if defined[name] || symbols.Functions[name] != 0 || !fallback.accepts(name) {
				continue
			}
			if lookup == nil {
				nativeLookup, closeLibc, err := openNativeLibc()
				if err != nil {
					return nil, fmt.Errorf("open hosted C library: %w", err)
				}
				defer closeLibc()
				lookup = nativeLookup
			}
			if fallback.printfWidth {
				if !printfChecked {
					printfSupported = probe(lookup)
					printfChecked = true
				}
				if !printfSupported {
					missing[name] = true
				}
				continue
			}
			address, err := lookup(fallback.symbolPrefix + name)
			if err != nil || address == 0 {
				missing[name] = true
				continue
			}
			if fallback.timeBases {
				if !timeChecked {
					timeSupported = timeProbe(lookup)
					timeChecked = true
				}
				if !timeSupported {
					missing[name] = true
				}
				continue
			}
			if isC23NarrowScanner(name) || isC23WideScanner(name) {
				if !scanChecked {
					if isC23NarrowScanner(name) {
						scanSupported = narrowScanProbe(lookup)
					} else {
						scanSupported = wideScanProbe(lookup)
					}
					scanChecked = true
				}
				if !scanSupported {
					missing[name] = true
				}
			}
		}
		if len(missing) == 0 {
			continue
		}
		lib, err := translateIntUnitForTarget(TranslationUnit{
			Source: fallback.source, Options: SourceOptions{Name: fallback.file, IncludeFS: StandardHeaders()},
		}, arch)
		if err != nil {
			return nil, fmt.Errorf("compile C23 fallback %s: %w", fallback.file, err)
		}
		for _, fn := range lib.Declarations {
			if !fn.Internal && fallback.accepts(fn.Name) && !missing[fn.Name] {
				fn.Definition = nil
			}
		}
		units = append(units, lib)
		recordExternalFunctionReferences(lib, referenced)
	}
	return units, nil
}

var c23LibcFallbacks = []struct {
	accepts                    func(string) bool
	source, file, symbolPrefix string
	printfWidth, timeBases     bool
}{
	{isC23IntegerConversion, c23StrtoImplementation, "<nyancc/c23_strto.c>", "__isoc23_", false, false},
	{isC23NarrowScanner, c23NarrowScanfImplementation, "<nyancc/c23_scanf.c>", "__isoc23_", false, false},
	{isC23WideScanner, c23WideScanfImplementation, "<nyancc/c23_wscanf.c>", "__isoc23_", false, false},
	{func(name string) bool { return name == "mbrtoc8" || name == "c8rtomb" }, c23UcharImplementation, "<nyancc/c23_uchar.c>", "", false, false},
	{func(name string) bool { return name == "timespec_get" || name == "timespec_getres" }, timeImplementation, "<nyancc/time.c>", "", false, true},
	{isC23Printer, c23PrintfImplementation, "<nyancc/c23_printf.c>", "", true, false},
}

func isC23Printer(name string) bool {
	switch name {
	case "printf", "fprintf", "sprintf", "snprintf", "vprintf", "vfprintf", "vsprintf", "vsnprintf",
		"wprintf", "fwprintf", "swprintf", "vwprintf", "vfwprintf", "vswprintf":
		return true
	}
	return false
}

func isC23IntegerConversion(name string) bool {
	switch name {
	case "strtol", "strtoll", "strtoul", "strtoull", "strtoimax", "strtoumax",
		"wcstol", "wcstoll", "wcstoul", "wcstoull", "wcstoimax", "wcstoumax":
		return true
	}
	return false
}

func isC23NarrowScanner(name string) bool {
	switch name {
	case "scanf", "fscanf", "sscanf", "vscanf", "vfscanf", "vsscanf":
		return true
	}
	return false
}

func isC23WideScanner(name string) bool {
	switch name {
	case "wscanf", "fwscanf", "swscanf", "vwscanf", "vfwscanf", "vswscanf":
		return true
	}
	return false
}

func isExitFunction(name string) bool {
	switch name {
	case "atexit", "at_quick_exit", "exit", "quick_exit":
		return true
	default:
		return false
	}
}

func isMathPiFunction(name string) bool {
	switch mathBaseName(name) {
	case "acospi", "asinpi", "atanpi", "atan2pi", "cospi", "sinpi", "tanpi":
		return true
	default:
		return false
	}
}

func isMathExpFunction(name string) bool {
	switch mathBaseName(name) {
	case "exp10m1", "exp2m1", "log10p1", "logp1", "log2p1":
		return true
	default:
		return false
	}
}

func isMathMinMaxFunction(name string) bool {
	switch mathBaseName(name) {
	case "fmaximum", "fminimum", "fmaximum_mag", "fminimum_mag", "fmaximum_num", "fminimum_num", "fmaximum_mag_num", "fminimum_mag_num":
		return true
	default:
		return false
	}
}

func isMathPowerFunction(name string) bool {
	switch mathBaseName(name) {
	case "compoundn", "pown", "rootn", "powr", "rsqrt":
		return true
	default:
		return false
	}
}

func mathBaseName(name string) string {
	if strings.HasSuffix(name, "f") || strings.HasSuffix(name, "l") {
		return name[:len(name)-1]
	}
	return name
}

func isStdlibFallback(name string) bool {
	switch name {
	case "free_sized", "free_aligned_sized":
		return true
	}
	return false
}

func isComplexLibraryFunction(name string) bool {
	switch name {
	case "creal", "crealf", "creall", "cimag", "cimagf", "cimagl",
		"conj", "conjf", "conjl", "cproj", "cprojf", "cprojl":
		return true
	}
	return false
}

func isStdbitFunction(name string) bool {
	name, ok := strings.CutPrefix(name, "stdc_")
	cut := strings.LastIndexByte(name, '_')
	if !ok || cut < 0 {
		return false
	}
	switch name[cut+1:] {
	case "uc", "us", "ui", "ul", "ull":
	default:
		return false
	}
	switch name[:cut] {
	case "leading_zeros", "leading_ones", "trailing_zeros", "trailing_ones",
		"first_leading_zero", "first_leading_one", "first_trailing_zero", "first_trailing_one",
		"count_zeros", "count_ones", "has_single_bit", "bit_width", "bit_floor", "bit_ceil":
		return true
	}
	return false
}
