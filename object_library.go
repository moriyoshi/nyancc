package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"slices"
	"strings"
)

func linkObjectSources(sources []TranslationUnit, arch, mode string, linkLibraries bool, additional ...libraryDefinition) (*frontend.LinkedIntProgram, map[string]bool, error) {
	units := make([]*frontend.IntTranslationUnit, 0, len(sources))
	hosted := false
	for i, source := range sources {
		unit, err := translateIntUnitForTarget(source, arch)
		if err != nil {
			if source.Options.Name == "" && len(sources) > 1 {
				return nil, nil, fmt.Errorf("translation unit %d: %w", i+1, err)
			}
			return nil, nil, err
		}
		units = append(units, unit)
		hosted = hosted || source.Options.Hosted
	}
	if err := rejectGoABIUnits(units, mode); err != nil {
		return nil, nil, err
	}
	if !linkLibraries {
		var err error
		if units, err = checkAsyncSignalSafety(units, arch); err != nil {
			return nil, nil, err
		}
		linked, err := frontend.CollectIntSymbolsEntries(units, NativeSymbols{}, nil, nil, true, false)
		return linked, nil, err
	}
	return linkObjectUnits(units, arch, hosted, additional...)
}

// linkObjectUnits selects embedded C23 implementations using undefined
// references, without probing the compiler host's libc. The ordinary process
// termination functions stay with libc, which owns the executable's startup
// and exit sequence. Output-specific adapters can also be supplied.
func linkObjectUnits(units []*frontend.IntTranslationUnit, arch string, hosted bool, additional ...libraryDefinition) (*frontend.LinkedIntProgram, map[string]bool, error) {
	exported := !slices.ContainsFunc(additional, func(l libraryDefinition) bool { return l.source == unwindGoLibrary.source })
	if exported {
		// Go assembly and .syso code has no code ranges, so a callback
		// called by the bundled qsort would be a boundary anyway: those
		// outputs keep the C library's functions.
		bindUnwindSafeLibrary(units, NativeSymbols{})
	}
	units, err := checkAsyncSignalSafety(units, arch)
	if err != nil {
		return nil, nil, err
	}
	if hosted {
		bindSignalLibrary(units, NativeSymbols{})
	}
	linked, err := frontend.CollectIntSymbolsEntries(units, NativeSymbols{}, nil, nil, true, exported)
	if err != nil {
		return linked, nil, err
	}
	if !exported {
		for name := range linked.UndefinedFunctions {
			if frontend.IsContextBuiltinName(name) {
				return nil, nil, fmt.Errorf("%s is unavailable in Go assembly, .syso and Go object output: a context runs on a stack that nyancc makes, and the Go runtime owns and moves goroutine stacks (docs/DESIGN-unwind.md 3.3)", name)
			}
		}
	}
	libraries := append([]libraryDefinition(nil), additional...)
	if hosted {
		libraries = append(libraries, standardLibraryDefinitions(arch, false)...)
		for _, fallback := range c23LibcFallbacks {
			libraries = append(libraries, libraryDefinition{fallback.accepts, fallback.source, fallback.file, fallback.file})
		}
	} else {
		libraries = append(libraries, commonLibraryDefinitions...)
		libraries = append(libraries, freestandingStringLibrary, unwindSafeFreestandingLibrary, unwindFreestandingLibrary, unwindThreadStubLibrary, contextFreestandingLibrary)
	}
	if !exported {
		// The additional unwind library replaces the one with code ranges.
		libraries = slices.DeleteFunc(libraries, func(l libraryDefinition) bool {
			return l.name == unwindLibrary.name && l.source != unwindGoLibrary.source
		})
	}
	if hosted && exported {
		// Hosted C objects also define libc's longjmp family (weak, default
		// visibility) whenever they use the unwind chain or setjmp.
		libraries = slices.DeleteFunc(libraries, func(l libraryDefinition) bool { return l.name == setjmpLibrary.name })
		libraries = append([]libraryDefinition{interposingSetjmpLibrary}, libraries...)
	}
	embedded := make(map[*frontend.IntFunction]bool)
	for {
		appended := false
		for i, library := range libraries {
			if library.source == "" || !needsObjectLibrary(linked.UndefinedFunctions, library.accepts) {
				continue
			}
			if library.name == unwindThreadLibrary.name && !programCreatesThreads(linked.UndefinedFunctions) {
				library = unwindThreadStubLibrary
			}
			if arch == "386" && !library386Available(library, hosted) {
				return nil, nil, unsupported386("the bundled library for " + undefinedNames(linked.UndefinedFunctions, library.accepts) + " (" + library.name + ")")
			}
			if arch == "386" && !hosted {
				library.source = "#define NYANCC_I386_FREESTANDING 1\n" + library.source
			}
			library = applyLibraryOptions(library, units)
			implementation, err := translateIntUnitForTarget(TranslationUnit{
				Source: library.source, Options: SourceOptions{Name: library.name, IncludeFS: StandardHeaders()},
			}, arch)
			if err != nil {
				return nil, nil, fmt.Errorf("compile object library %s: %w", library.name, err)
			}
			for _, decl := range implementation.Declarations {
				if decl.Internal || decl.Definition == nil {
					continue
				}
				if linked.Exports[decl.Name] != "" {
					decl.Definition = nil
				} else {
					embedded[decl.Definition] = true
				}
			}
			units = append(units, implementation)
			libraries[i].source = ""
			linked, err = frontend.CollectIntSymbolsEntries(units, NativeSymbols{}, nil, nil, true, exported)
			if err != nil {
				return nil, nil, fmt.Errorf("link object library %s: %w", library.name, err)
			}
			appended = true
		}
		if !appended {
			break
		}
	}
	linked.Hosted = hosted
	return linked, renameObjectLibraryFunctions(linked, embedded), nil
}

func needsObjectLibrary(undefined map[string]bool, accepts func(string) bool) bool {
	for name := range undefined {
		if accepts(name) {
			return true
		}
	}
	return false
}

// Private weak names let the linker coalesce a fallback definition across
// separately generated objects. They also let fallback code call the original
// libc name when it delegates to a legacy entry point.
func renameObjectLibraryFunctions(linked *frontend.LinkedIntProgram, embedded map[*frontend.IntFunction]bool) map[string]bool {
	names := make(map[string]string)
	weak := make(map[string]bool)
	for i := range linked.Functions {
		fn := &linked.Functions[i]
		if !embedded[fn.Definition] {
			continue
		}
		name := "$nyancc$lib$" + fn.Symbol
		names[fn.Symbol] = name
		weak[name] = true
		fn.Symbol = name
		linked.Exports[fn.Definition.Name] = name
	}
	for decl, old := range linked.Targets {
		if name, renamed := names[old]; renamed {
			linked.Targets[decl] = name
		}
	}
	return weak
}

// undefinedNames lists the undefined functions a library implements, for an
// error message.
func undefinedNames(undefined map[string]bool, accepts func(string) bool) string {
	var names []string
	for name := range undefined {
		if accepts(name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	if len(names) > 4 {
		names = append(names[:4], "...")
	}
	return strings.Join(names, ", ")
}

// library386Available says whether a bundled library unit is built for the
// 386 target. Freestanding programs have the string functions; hosted ones
// also have the units below, each reviewed for ILP32 (docs/PLAN-386.md).
// Anything else is rejected rather than compiled, because the library C
// carries LP64 assumptions (setjmp and contexts, the unwind chain, the
// thread-local setup).
func library386Available(library libraryDefinition, hosted bool) bool {
	if library.name == freestandingStringLibrary.name {
		return true
	}
	if !hosted {
		return freestanding386Libraries[library.name]
	}
	return hosted386Libraries[library.name]
}

// freestanding386Libraries are the units a freestanding 386 image may embed
// besides the string functions: setjmp and its chain state (one thread of
// control, no thread-local storage: NYANCC_I386_FREESTANDING).
var freestanding386Libraries = map[string]bool{
	"<nyancc/setjmp.c>":             true,
	"<nyancc/unwind.c>":             true,
	"<nyancc/unwind_thread_stub.c>": true,
	"<nyancc/signal_state.c>":       true,
	"<nyancc/context.c>":            true,
	"<nyancc/unwind_safe.c>":        true,
}

var hosted386Libraries = map[string]bool{
	"<nyancc/c23_printf.c>":         true,
	"<nyancc/c23_scanf.c>":          true,
	"<nyancc/c23_wscanf.c>":         true,
	"<nyancc/c23_strto.c>":          true,
	"<nyancc/time.c>":               true,
	"<nyancc/stdlib.c>":             true,
	"<nyancc/stdbit.c>":             true,
	"<nyancc/memalignment.c>":       true,
	"<nyancc/memset_explicit.c>":    true,
	"<nyancc/stdatomic.c>":          true,
	"<nyancc/signal_state.c>":       true,
	"<nyancc/signal.c>":             true,
	"<nyancc/setjmp.c>":             true,
	"<nyancc/unwind.c>":             true,
	"<nyancc/unwind_thread_stub.c>": true,
	"<nyancc/unwind_thread.c>":      true,
	"<nyancc/unwind_safe.c>":        true,
	"<nyancc/context.c>":            true,
	"<nyancc/c23_uchar.c>":          true,
}
