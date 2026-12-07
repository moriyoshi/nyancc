package frontend

const (
	SetjmpSymbol       = "__nyancc_setjmp"
	SigsetjmpSymbol    = "__nyancc_sigsetjmp"
	SetjmpEnterSymbol  = "__nyancc_setjmp_enter"
	ResumeSymbol       = "__nyancc_resume"
	SyscallSymbol      = "__nyancc_syscall"
	FrameAddressSymbol = "__nyancc_frame_address"
	// The context built-ins (docs/DESIGN-unwind.md 3.3): getcontext and
	// swapcontext are recognised by their own names; the rest are the
	// library helpers and the start operation they use.
	GetcontextSymbol      = "getcontext"
	SwapcontextSymbol     = "swapcontext"
	ContextEnterSymbol    = "__nyancc_getcontext_enter"
	ContextSwitchSymbol   = "__nyancc_context_switch"
	CheckpointStartSymbol = "__nyancc_checkpoint_start"
	// syscallStubSymbol is the private helper behind __nyancc_syscall: raw
	// system calls need ContextExternal code, which the JIT's foreign
	// functions are not.
	SyscallStubSymbol = "c:sys:syscall"
)
