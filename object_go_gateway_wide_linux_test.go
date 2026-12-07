//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

// The bridge supplies Go ABI registers directly, including those whose values
// must be passed on the stack to a C worker. Its own caller follows the C ABI.
func TestEmitObjectGoSystemStackWideArguments(t *testing.T) {
	dir := t.TempDir()
	objectBytes, err := EmitGoSystemStackObject(TranslationUnit{Source: `
extern "Go" long wide(long a, long b, long c, long d, long e, long f, long g, long h, long i) {
  return a + 2*b + 3*c + 4*d + 5*e + 6*f + 7*g + 8*h + 9*i;
}
extern "Go" double wide_mixed(long a, double x, long b, long c, long d, double y, long e, long f, long g, long h, long i) {
  return a + 2*b + 3*c + 4*d + 5*e + 6*f + 7*g + 8*h + 9*i + 10*x + 100*y;
}
extern "Go" double wide_float(double a, double b, double c, double d, double e, double f,
                              double g, double h, double i, double j, double k, double l,
                              double m, double n, double o, double p, double q, double r) {
  return a + 2*b + 3*c + 4*d + 5*e + 6*f + 7*g + 8*h + 9*i +
         10*j + 11*k + 12*l + 13*m + 14*n + 15*o + 16*p + 17*q + 18*r;
}
extern "Go" long wide_stack(long a, long b, long c, long d, long e, long f, long g, long h, long i,
                            long j, long k, long l, long m, long n, long o, long p, long q,
                            signed char r, unsigned int s, long t) {
  return a == 1 && b == 2 && c == 3 && d == 4 && e == 5 && f == 6 && g == 7 && h == 8 && i == 9 &&
         j == 10 && k == 11 && l == 12 && m == 13 && n == 14 && o == 15 && p == 16 && q == 17 &&
         r == -7 && s == 0x89abcdefU && t == 12345;
}
`}, compile.TargetSpec{})
	if err != nil {
		t.Fatal(err)
	}
	object := filepath.Join(dir, "wide.o")
	if err := os.WriteFile(object, objectBytes, 0600); err != nil {
		t.Fatal(err)
	}
	const bridge = `
.text
.macro bridge_for name, target, load_fp=0
.globl \name
\name:
#ifdef __x86_64__
  push %rbx
  push %rbp
  push %r12
  push %r13
  push %r14
  push %r15
  sub $168, %rsp
.if \load_fp
.irp n,0,1,2,3,4,5,6,7,8,9,10,11,12,13,14
  movsd (8*\n)(%rdi), %xmm\n
.endr
  movq 120(%rdi), %rax
  movq %rax, 0(%rsp)
  movq 128(%rdi), %rax
  movq %rax, 8(%rsp)
  movq 136(%rdi), %rax
  movq %rax, 16(%rsp)
.else
  mov $1, %rax
  mov $2, %rbx
  mov $3, %rcx
  mov $4, %rdi
  mov $5, %rsi
  mov $6, %r8
  mov $7, %r9
  mov $8, %r10
  mov $9, %r11
  movabs $0x3ff8000000000000, %r12
  movq %r12, %xmm0
  movabs $0x4002000000000000, %r12
  movq %r12, %xmm1
.endif
  call \target
  add $168, %rsp
  pop %r15
  pop %r14
  pop %r13
  pop %r12
  pop %rbp
  pop %rbx
  ret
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
.if \load_fp
.irp n,0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15
  ldr d\n, [x0, #(8*\n)]
.endr
  ldr x1, [x0, #128]
  str x1, [sp, #8]
  ldr x1, [x0, #136]
  str x1, [sp, #16]
.else
  mov x0, #1
  mov x1, #2
  mov x2, #3
  mov x3, #4
  mov x4, #5
  mov x5, #6
  mov x6, #7
  mov x7, #8
  mov x8, #9
  fmov d0, #1.5
  fmov d1, #2.25
.endif
  bl \target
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
  ret
#endif
.endm
bridge_for bridge_wide, wide
bridge_for bridge_wide_mixed, wide_mixed
bridge_for bridge_wide_float, wide_float, 1
.globl bridge_stack
bridge_stack:
#ifdef __x86_64__
  push %rbx
  push %rbp
  push %r12
  push %r13
  push %r14
  push %r15
  sub $264, %rsp
  movq $10, 0(%rsp)
  movq $11, 8(%rsp)
  movq $12, 16(%rsp)
  movq $13, 24(%rsp)
  movq $14, 32(%rsp)
  movq $15, 40(%rsp)
  movq $16, 48(%rsp)
  movq $17, 56(%rsp)
  movb $-7, 64(%rsp)
  movl $0x89abcdef, 68(%rsp)
  movq $12345, 72(%rsp)
  mov $1, %rax
  mov $2, %rbx
  mov $3, %rcx
  mov $4, %rdi
  mov $5, %rsi
  mov $6, %r8
  mov $7, %r9
  mov $8, %r10
  mov $9, %r11
  call wide_stack
  add $264, %rsp
  pop %r15
  pop %r14
  pop %r13
  pop %r12
  pop %rbp
  pop %rbx
  ret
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
  sub sp, sp, #256
  mov x9, #17
  str x9, [sp, #8]
  mov w9, #-7
  strb w9, [sp, #16]
  mov w9, #0xcdef
  movk w9, #0x89ab, lsl #16
  str w9, [sp, #20]
  mov x9, #12345
  str x9, [sp, #24]
  mov x0, #1
  mov x1, #2
  mov x2, #3
  mov x3, #4
  mov x4, #5
  mov x5, #6
  mov x6, #7
  mov x7, #8
  mov x8, #9
  mov x9, #10
  mov x10, #11
  mov x11, #12
  mov x12, #13
  mov x13, #14
  mov x14, #15
  mov x15, #16
  bl wide_stack
  add sp, sp, #256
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
  ret
#endif
.section .note.GNU-stack,"",%progbits
`
	const caller = `
extern long bridge_wide(void);
extern double bridge_wide_mixed(void);
extern double bridge_wide_float(const double *);
extern long bridge_stack(void);
int main(void) {
  if (bridge_wide() != 285) return 1;
  if (bridge_wide_mixed() != 525.0) return 2;
  if (bridge_stack() != 1) return 3;
  double floats[18];
  for (int i = 0; i < 18; ++i) floats[i] = i + 1;
  if (bridge_wide_float(floats) != 2109.0) return 4;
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
