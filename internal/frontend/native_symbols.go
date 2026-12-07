package frontend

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
type NativeSymbols struct {
	Functions   map[string]uintptr
	Objects     map[string]uintptr
	GoFunctions map[string]any
}
