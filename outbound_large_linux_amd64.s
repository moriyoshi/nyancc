#include "go_asm.h"
#include "textflag.h"

TEXT ·largeOutboundAMD64Address(SB), NOSPLIT|NOFRAME, $0-8
	LEAQ outboundLarge<>(SB), AX
	MOVQ AX, ret+0(FP)
	RET

// SysV arguments: target, packed argument slots, stack words, stack
// alignment, vector register count, and aggregate result flags. This entry
// runs on the native thread stack and never calls Go code.
TEXT outboundLarge<>(SB), NOSPLIT|NOFRAME, $0
	PUSHQ BP
	MOVQ SP, BP
	PUSHQ R12
	PUSHQ R13
	PUSHQ R14
	MOVQ SI, R12
	MOVQ R9, R13
	MOVQ DI, R14

	// Move SP toward the aligned destination a minimum Linux page at a
	// time. Touch each page before stepping farther down the stack.
	MOVQ SP, AX
	LEAQ (DX*8), R10
	SUBQ R10, AX
	NEGQ CX
	ANDQ CX, AX
probe:
	LEAQ -4096(SP), R10
	CMPQ AX, R10
	JAE aligned
	MOVQ R10, SP
	MOVB $0, (SP)
	JMP probe
aligned:
	MOVQ AX, SP
	MOVB $0, (SP)

	MOVQ SP, DI
	LEAQ const_vaCaptureSize(R12), SI
	MOVQ DX, CX
	REP; MOVSQ
	MOVUPS const_vaCaptureFPAMD64+0(R12), X0
	MOVUPS const_vaCaptureFPAMD64+16(R12), X1
	MOVUPS const_vaCaptureFPAMD64+32(R12), X2
	MOVUPS const_vaCaptureFPAMD64+48(R12), X3
	MOVUPS const_vaCaptureFPAMD64+64(R12), X4
	MOVUPS const_vaCaptureFPAMD64+80(R12), X5
	MOVUPS const_vaCaptureFPAMD64+96(R12), X6
	MOVUPS const_vaCaptureFPAMD64+112(R12), X7
	MOVQ R8, AX
	MOVQ const_vaCaptureGP+0(R12), DI
	MOVQ const_vaCaptureGP+8(R12), SI
	MOVQ const_vaCaptureGP+16(R12), DX
	MOVQ const_vaCaptureGP+24(R12), CX
	MOVQ const_vaCaptureGP+32(R12), R8
	MOVQ const_vaCaptureGP+40(R12), R9
	CALL R14

	TESTQ R13, R13
	JZ restore
	MOVQ const_vaCaptureReturn(R12), R11
	TESTQ $const_outboundAMD64GPFPReturn, R13
	JZ x87
	MOVQ AX, const_abiResultGP+0(R11)
	MOVQ DX, const_abiResultGP+8(R11)
	MOVUPS X0, const_abiResultFP+0(R11)
	MOVUPS X1, const_abiResultFP+16(R11)
	JMP restore
x87:
	TESTQ $const_outboundAMD64X87Return, R13
	JZ restore
	FMOVXP F0, const_abiResultFP+0(R11)
	TESTQ $const_outboundAMD64X87Complex, R13
	JZ restore
	FMOVXP F0, const_abiResultFP+16(R11)
restore:
	LEAQ -24(BP), SP
	POPQ R14
	POPQ R13
	POPQ R12
	POPQ BP
	RET
