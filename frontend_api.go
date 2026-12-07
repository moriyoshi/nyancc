package nyancc

import (
	"runtime"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// The declarations below are the parts of the public API that are implemented
// by the front end (internal/frontend); the root package re-exports them.

// FreestandingStartSymbol names the Linux entry to pass to a static linker
// when linking an object from EmitFreestandingExecutableObjectUnits.
const FreestandingStartSymbol = frontend.FreestandingStartSymbol

// MacroOption is one -D or -U option of a translation unit.
//
// A definition is NAME (the value 1), NAME=VALUE (VALUE may be empty) or
// NAME(parameters)=VALUE for a function-like macro. An Undefine option holds
// only a NAME.
type MacroOption = frontend.MacroOption

// DefineMacro returns the option -DTEXT.
func DefineMacro(text string) MacroOption { return frontend.DefineMacro(text) }

// UndefineMacro returns the option -UNAME.
func UndefineMacro(name string) MacroOption { return frontend.UndefineMacro(name) }

// NativeSymbols supplies host C definitions for external declarations.
// Functions must point to entries using their declared C calling conventions;
// objects must point to storage of their declared types. The caller must keep
// the entries and storage valid until the program is closed.
// For a thread-local object declaration, Functions[name] supplies a C
// accessor taking no arguments and returning the current thread's address.
// Functions may also supply arithmetic runtime helpers by name. Missing
// complex and binary128 helpers are resolved from libgcc_s on Linux.
// Generic atomic runtime helpers may also be supplied by name; missing helpers
// are resolved from libatomic on Linux.
// See TLSRuntimeSymbolPrefix for supplying the Linux pthread runtime for
// thread-local objects defined by the program.
//
// GoFunctions supplies Go functions for the Go call-outs of go_abi functions:
// an undefined extern "Go" prototype names a function here, and a
// [[nyancc::go_abi]] function calls it directly on the goroutine stack. Each value
// must be a top-level Go function (not a closure, a method value or a
// purego callback) whose parameters and result are the Go scalars of the
// prototype's C types (checked when the program is compiled): Go integer types
// of the C width and signedness, float32 and float64, bool, and uintptr for
// C pointers. A Go heap pointer must not cross: the go_abi frame is invisible
// to the garbage collector, so pointers are uintptr and the Go function owns
// whatever they refer to. Calls from other code are refused: only a
// go_abi function can call into Go without a callback thunk.
type NativeSymbols = frontend.NativeSymbols

// SourceOptions controls the virtual source name and header search filesystem.
// Quoted includes search the including file's directory first. Both forms
// then search IncludePaths in order, followed by the filesystem root.
// Names and paths use slash-separated fs.FS paths; absolute paths are
// rejected, and a name with ".." is accepted only when the resolved path
// stays inside the include root that holds the including file (the root of
// a search path, or of the main source's directory).
// Binary resources for #embed use the same IncludeFS search. Each #embed
// directive can supply up to 16 MiB before conversion to preprocessing tokens.
type SourceOptions = frontend.SourceOptions

// frontendTarget returns the front end's Target for an architecture, with the
// go_abi arity limits that belong to the backend filled in from nyanjit's abi
// package (the front end has no backend).
func frontendTarget(arch string) frontend.Target {
	t := frontend.TargetFor(arch)
	if arch == "" {
		arch = runtime.GOARCH
	}
	t.GoEntryArguments = abi.MaxArgumentsFor(arch)
	t.GoCallArguments = abi.MaxGoCallArgumentsFor(arch)
	return t
}

// unitTarget is frontendTarget with the unit's plain-char override applied.
func unitTarget(arch string, options SourceOptions) frontend.Target {
	return frontendTarget(arch).WithPlainChar(options.PlainChar)
}
