#include "textflag.h"

TEXT ·nativeFrameCallAddress(SB), NOSPLIT|NOFRAME, $0-8
	LEAQ frameCall<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET

// SysV arguments: generated body, packed arguments, storage bytes.
TEXT frameCall<>(SB), NOSPLIT|NOFRAME, $0
	PUSHQ BP
	MOVQ SP, BP
	MOVQ SP, R9
	MOVQ DI, R11
	MOVQ SI, DI
	MOVQ SP, SI
	SUBQ DX, SI
	// The packed body has two register arguments. Keep the saved frame
	// address in a private slot below the storage we pass to it.
	SUBQ $16, SI
	ANDQ $-16, SI
probe:
	LEAQ -4096(SP), R10
	CMPQ SI, R10
	JAE ready
	MOVQ R10, SP
	MOVB $0, (SP)
	JMP probe
ready:
	MOVQ SI, SP
	MOVQ R9, (SP)
	LEAQ 16(SP), SI
	CALL R11
	MOVQ (SP), R10
	MOVQ R10, SP
	POPQ BP
	RET
