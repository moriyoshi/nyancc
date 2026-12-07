#include "textflag.h"

TEXT ·nativeFrameCallAddress(SB), NOSPLIT|NOFRAME, $0-8
	MOVD $frameCall<>(SB), R0
	MOVD R0, ret+0(FP)
	RET

// AAPCS64 arguments: generated body, packed arguments, storage bytes.
TEXT frameCall<>(SB), NOSPLIT|NOFRAME, $0
	SUB $16, RSP
	STP (R29, R30), (RSP)
	MOVD RSP, R29
	MOVD RSP, R4
	MOVD R0, R16
	MOVD R1, R0
	MOVD RSP, R1
	SUB R2, R1
	// The packed body has two register arguments. Keep the saved frame
	// address in a private slot below the storage we pass to it.
	SUB $16, R1
	AND $-16, R1
probe:
	SUB $4096, RSP, R3
	CMP R3, R1
	BHS ready
	MOVD R3, RSP
	MOVB ZR, (RSP)
	JMP probe
ready:
	MOVD R1, RSP
	MOVD R4, (RSP)
	ADD $16, RSP, R1
	CALL (R16)
	MOVD (RSP), R3
	MOVD R3, RSP
	LDP (RSP), (R29, R30)
	ADD $16, RSP
	RET
