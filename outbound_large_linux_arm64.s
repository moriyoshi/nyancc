#include "go_asm.h"
#include "textflag.h"

TEXT ·largeOutboundARM64Address(SB), NOSPLIT|NOFRAME, $0-8
	MOVD $outboundLarge<>(SB), R0
	MOVD R0, ret+0(FP)
	RET

// AAPCS64 inputs are the callee, packed arguments, stack word count, and
// result flags. This entry runs on the native thread stack.
TEXT outboundLarge<>(SB), NOSPLIT|NOFRAME, $0
	SUB $32, RSP
	STP (R29, R30), (RSP)
	STP (R19, R20), 16(RSP)
	MOVD RSP, R29
	MOVD R0, R16
	MOVD R1, R19
	MOVD R3, R20

	LSL $3, R2, R10
	ADD $15, R10
	AND $-16, R10
	MOVD RSP, R11
	SUB R10, R11
probe:
	SUB $4096, RSP, R10
	CMP R10, R11
	BHS ready
	MOVD R10, RSP
	MOVB ZR, (RSP)
	JMP probe
ready:
	MOVD R11, RSP
	MOVB ZR, (RSP)
	ADD $const_vaCaptureSize, R19, R10
copyStack:
	MOVD.P 8(R10), R12
	MOVD.P R12, 8(R11)
	SUBS $1, R2
	BNE copyStack

	TST $const_outboundARM64MemoryReturn, R20
	BEQ registers
	MOVD const_vaCaptureReturn(R19), R8
registers:
	ADD $const_vaCaptureFP, R19, R9
	VLD1.P 64(R9), [V0.B16, V1.B16, V2.B16, V3.B16]
	VLD1 (R9), [V4.B16, V5.B16, V6.B16, V7.B16]
	LDP const_vaCaptureGP+0(R19), (R0, R1)
	LDP const_vaCaptureGP+16(R19), (R2, R3)
	LDP const_vaCaptureGP+32(R19), (R4, R5)
	LDP const_vaCaptureGP+48(R19), (R6, R7)
	CALL (R16)

	TST $const_outboundARM64RegisterReturn, R20
	BEQ restore
	MOVD const_vaCaptureReturn(R19), R9
	STP (R0, R1), const_abiResultGP(R9)
	ADD $const_abiResultFP, R9
	VST1 [V0.B16, V1.B16, V2.B16, V3.B16], (R9)
restore:
	MOVD R29, RSP
	LDP 16(RSP), (R19, R20)
	LDP (RSP), (R29, R30)
	ADD $32, RSP
	RET
