#include "textflag.h"

TEXT ·nativeFrameCallAddress(SB), NOSPLIT|NOFRAME, $0-4
	LEAL frameCall<>(SB), AX
	MOVL AX, ret+0(FP)
	RET

// cdecl arguments: generated body, packed arguments, storage bytes. The body
// takes (packed, storage) and leaves them to its caller; EBP is kept.
TEXT frameCall<>(SB), NOSPLIT|NOFRAME, $0
	PUSHL BP
	MOVL SP, BP
	MOVL SP, AX
	SUBL 16(BP), AX
	SUBL $16, AX
	ANDL $-16, AX
probe:
	LEAL -4096(SP), CX
	CMPL AX, CX
	JAE ready
	MOVL CX, SP
	MOVB $0, (SP)
	JMP probe
ready:
	MOVL AX, SP
	SUBL $16, SP
	MOVL 12(BP), DX
	MOVL DX, 0(SP)
	LEAL 32(SP), CX
	MOVL CX, 4(SP)
	MOVL 8(BP), CX
	CALL CX
	MOVL BP, SP
	POPL BP
	RET
