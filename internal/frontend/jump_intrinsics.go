package frontend

// The setjmp family is lowered to nyanjit checkpoints. The compiler rewrites
// calls to four reserved declarations; none of them has a symbol:
//
//	__nyancc_setjmp(env), __nyancc_sigsetjmp(env, savemask)
//	    call the library's __nyancc_setjmp_enter to fill in the buffer header
//	    and fetch the resume key, then checkpoint the record at the start
//	    of the buffer in the calling function's frame.
//	__nyancc_resume(record, value, key)
//	    resume a record; never returns.
//	__nyancc_frame_address()
//	    the calling function's canonical frame address (the stack pointer
//	    its caller had at the call), which longjmp and setcontext compare
//	    with the marker of a saved frame.
//	__nyancc_syscall(number, a0...a4)
//	    a raw system call through a private helper (nyanjit allows system
//	    calls only in external code, and the JIT's functions are foreign).
//
// Everything else (the buffer header, the checks, the key) is C code in
// library/setjmp.c.

// IsJumpIntrinsic reports whether decl is one of the reserved built-ins.
func IsJumpIntrinsic(decl *IntFunctionDecl) bool {
	if decl == nil || decl.Definition != nil || decl.Internal {
		return false
	}
	switch decl.Name {
	case SetjmpSymbol, SigsetjmpSymbol, ResumeSymbol, SyscallSymbol, FrameAddressSymbol, TryEnterSymbol, GetcontextSymbol, SwapcontextSymbol, CheckpointStartSymbol:
		return true
	}
	return false
}
