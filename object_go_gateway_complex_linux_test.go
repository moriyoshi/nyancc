//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestEmitObjectGoSystemStackComplex(t *testing.T) {
	dir := t.TempDir()
	const source = `
extern "Go" float _Complex complex_float(float _Complex x, float _Complex y) {
  return x + x + y;
}
extern "Go" double _Complex complex_double(double _Complex x, double _Complex y) {
  return x + x + x + y;
}
extern "Go" float complex_float_exhaust(float _Complex a, float _Complex b, float _Complex c,
                                        float _Complex d, float _Complex e, float _Complex f,
                                        float _Complex g, float _Complex h, float _Complex i,
                                        float tail) {
  return (float)a + 2*__nyancc_cimag(a) + 3*(float)b + 4*__nyancc_cimag(b) +
         5*(float)c + 6*__nyancc_cimag(c) + 7*(float)d + 8*__nyancc_cimag(d) +
         9*(float)e + 10*__nyancc_cimag(e) + 11*(float)f + 12*__nyancc_cimag(f) +
         13*(float)g + 14*__nyancc_cimag(g) + 15*(float)h + 16*__nyancc_cimag(h) +
         17*(float)i + 18*__nyancc_cimag(i) + 19*tail;
}
extern "Go" double complex_exhaust(double a, double b, double c, double d, double e, double f,
                                   double g, double h, double i, double j, double k, double l,
                                   double m, double n, double _Complex z, double tail) {
  return a+b+c+d+e+f+g+h+i+j+k+l+m+n + (double)z + 10*__nyancc_cimag(z) + 100*tail;
}
`
	objectBytes, err := EmitGoSystemStackObject(TranslationUnit{Source: source}, compile.TargetSpec{})
	if err != nil {
		t.Fatal(err)
	}
	object := filepath.Join(dir, "complex.o")
	if err := os.WriteFile(object, objectBytes, 0600); err != nil {
		t.Fatal(err)
	}
	// C packs float complex into one SSE register on amd64, whereas Go uses
	// separate floating-point registers for its two components. The bridges
	// also preserve C's callee-saved registers across the Go ABI call.
	const bridge = `
.text
.macro save_regs
#ifdef __x86_64__
  push %rbx
  push %rbp
  push %r12
  push %r13
  push %r14
  push %r15
  sub $168, %rsp
#else
  stp x19, x20, [sp, #-160]!
  stp x21, x22, [sp, #16]
  stp x23, x24, [sp, #32]
  stp x25, x26, [sp, #48]
  stp x27, x28, [sp, #64]
  stp x29, x30, [sp, #80]
  stp d8, d9, [sp, #96]
  stp d10, d11, [sp, #112]
  stp d12, d13, [sp, #128]
  stp d14, d15, [sp, #144]
  sub sp, sp, #160
#endif
.endm
.macro restore_regs
#ifdef __x86_64__
  add $168, %rsp
  pop %r15
  pop %r14
  pop %r13
  pop %r12
  pop %rbp
  pop %rbx
#else
  add sp, sp, #160
  ldp d14, d15, [sp, #144]
  ldp d12, d13, [sp, #128]
  ldp d10, d11, [sp, #112]
  ldp d8, d9, [sp, #96]
  ldp x29, x30, [sp, #80]
  ldp x27, x28, [sp, #64]
  ldp x25, x26, [sp, #48]
  ldp x23, x24, [sp, #32]
  ldp x21, x22, [sp, #16]
  ldp x19, x20, [sp], #160
#endif
  ret
.endm
.globl bridge_complex_float
bridge_complex_float:
  save_regs
#ifdef __x86_64__
  movaps %xmm1, %xmm2
  movaps %xmm1, %xmm3
  psrldq $4, %xmm3
  movaps %xmm0, %xmm1
  psrldq $4, %xmm1
  call complex_float
  unpcklps %xmm1, %xmm0
#else
  bl complex_float
#endif
  restore_regs
.globl bridge_complex_double
bridge_complex_double:
  save_regs
#ifdef __x86_64__
  call complex_double
#else
  bl complex_double
#endif
  restore_regs
.globl bridge_complex_exhaust
bridge_complex_exhaust:
  save_regs
#ifdef __x86_64__
  movabs $0x3ff0000000000000, %r12
  movq %r12, %xmm0
.irp n,1,2,3,4,5,6,7,8,9,10,11,12,13
  movapd %xmm0, %xmm\n
.endr
  movabs $0x4008000000000000, %r12
  movq %r12, 0(%rsp)
  movabs $0x4010000000000000, %r12
  movq %r12, 8(%rsp)
  movabs $0x4014000000000000, %r12
  movq %r12, %xmm14
  call complex_exhaust
#else
  fmov d0, #1.0
.irp n,1,2,3,4,5,6,7,8,9,10,11,12,13
  fmov d\n, d0
.endr
  fmov d14, #3.0
  fmov d15, #4.0
  fmov d16, #5.0
  str d16, [sp, #8]
  bl complex_exhaust
#endif
  restore_regs
.globl bridge_complex_float_exhaust
bridge_complex_float_exhaust:
  save_regs
#ifdef __x86_64__
  lea .Lcomplex_values(%rip), %r12
.irp n,0,1,2,3,4,5,6,7,8,9,10,11,12,13
  movss (4*\n)(%r12), %xmm\n
.endr
  movq 56(%r12), %rax
  movq %rax, 0(%rsp)
  movq 64(%r12), %rax
  movq %rax, 8(%rsp)
  movss 72(%r12), %xmm14
  call complex_float_exhaust
#else
  adr x9, .Lcomplex_values
.irp n,0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15
  ldr s\n, [x9, #(4*\n)]
.endr
  ldr x10, [x9, #64]
  str x10, [sp, #8]
  ldr w10, [x9, #72]
  str w10, [sp, #16]
  bl complex_float_exhaust
#endif
  restore_regs
.section .rodata
.balign 8
.Lcomplex_values:
.float 1,2,3,4,5,6,7,8,9,10,11,12,13,14,15,16,17,18,19
.section .note.GNU-stack,"",%progbits
`
	const caller = `
extern float _Complex bridge_complex_float(float _Complex, float _Complex);
extern double _Complex bridge_complex_double(double _Complex, double _Complex);
extern double bridge_complex_exhaust(void);
extern float bridge_complex_float_exhaust(void);
int main(void) {
  float _Complex f = bridge_complex_float(__builtin_complex(1.5f, 2.0f), __builtin_complex(3.0f, 4.0f));
  if (__real__ f != 6.0f || __imag__ f != 8.0f) return 1;
  double _Complex d = bridge_complex_double(__builtin_complex(1.5, 2.0), __builtin_complex(3.0, 4.0));
  if (__real__ d != 7.5 || __imag__ d != 10.0) return 2;
  if (bridge_complex_exhaust() != 557.0) return 3;
  if (bridge_complex_float_exhaust() != 2470.0f) return 4;
  return 0;
}
`
	bridgePath := filepath.Join(dir, "bridge.S")
	callerPath := filepath.Join(dir, "main.c")
	for name, content := range map[string]string{bridgePath: bridge, callerPath: caller} {
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	linkObjectFixtures(t, dir, callerPath, bridgePath, object)
}
