//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestEmitObjectGoSystemStackRecords(t *testing.T) {
	const source = `
struct Mixed { int a, b; float x, y; };
struct Big { long a, b, c; };
struct HFA { float a, b, c, d; };
struct Array { long v[2]; };
struct Pair { long a, b; };
extern "Go" long double record_extended(long double v) { return v; }
union U { int n; float x; };
struct Nested { char small; union U u; char tail; };
extern "Go" struct Nested record_nested(struct Nested v) {
  v.small += 1; v.u.n += 2; v.tail += 3; return v;
}
extern "Go" struct Mixed record_mixed(struct Mixed v) {
  v.a += 1; v.b += 2; v.x += 3; v.y += 4; return v;
}
extern "Go" struct HFA record_hfa(struct HFA v) {
  v.a += 1; v.b += 2; v.c += 3; v.d += 4; return v;
}
extern "Go" struct Big record_big(struct Big v) {
  v.a += 1; v.b += 2; v.c += 3; return v;
}
extern "Go" struct Array record_array(struct Array v) {
  v.v[0] += 1; v.v[1] += 2; return v;
}
extern "Go" long record_rollback_x86(long a,long b,long c,long d,long e,long f,long g,long h,struct Pair p,long tail) {
  return a+b+c+d+e+f+g+h + p.a*10+p.b*100+tail*1000;
}
extern "Go" long record_rollback_arm(long a,long b,long c,long d,long e,long f,long g,long h,
                                     long i,long j,long k,long l,long m,long n,long o,struct Pair p,long tail) {
  return a+b+c+d+e+f+g+h+i+j+k+l+m+n+o + p.a*10+p.b*100+tail*1000;
}
`
	dir := t.TempDir()
	objectBytes, err := EmitGoSystemStackObject(TranslationUnit{Source: source}, compile.TargetSpec{})
	if err != nil {
		t.Fatal(err)
	}
	object := filepath.Join(dir, "records.o")
	if err := os.WriteFile(object, objectBytes, 0600); err != nil {
		t.Fatal(err)
	}
	// These wrappers construct Go ABIInternal calls directly and preserve the C
	// callee-saved registers. The array occupies the Go stack as a whole value.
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
.globl bridge_records
bridge_records:
 save_regs
#ifdef __x86_64__
 mov $5, %eax
 mov $7, %ebx
 mov $0x3f800000, %r12d
 movd %r12d, %xmm0
 mov $0x40000000, %r12d
 movd %r12d, %xmm1
 call record_mixed
 cmp $6, %eax
 jne .Lbad1
 cmp $9, %ebx
 jne .Lbad1
 movd %xmm0, %r12d
 cmp $0x40800000, %r12d
 jne .Lbad1
 movd %xmm1, %r12d
 cmp $0x40c00000, %r12d
 jne .Lbad1
 mov $0x3f800000, %r12d
 movd %r12d, %xmm0
 movd %r12d, %xmm1
 movd %r12d, %xmm2
 movd %r12d, %xmm3
 call record_hfa
 movd %xmm0, %r12d
 cmp $0x40000000, %r12d
 jne .Lbad5
 movd %xmm1, %r12d
 cmp $0x40400000, %r12d
 jne .Lbad5
 movd %xmm2, %r12d
 cmp $0x40800000, %r12d
 jne .Lbad5
 movd %xmm3, %r12d
 cmp $0x40a00000, %r12d
 jne .Lbad5
 mov $11, %eax
 mov $22, %ebx
 mov $33, %ecx
 call record_big
 cmp $12, %rax
 jne .Lbad2
 cmp $24, %rbx
 jne .Lbad2
 cmp $36, %rcx
 jne .Lbad2
 movq $11, 0(%rsp)
 movq $22, 8(%rsp)
 call record_array
 cmpq $12, 16(%rsp)
 jne .Lbad3
 cmpq $24, 24(%rsp)
 jne .Lbad3
 movb $3, 0(%rsp)
 movl $10, 1(%rsp)
 movb $7, 5(%rsp)
 call record_nested
 cmpb $4, 8(%rsp)
 jne .Lbad6
 cmpl $12, 9(%rsp)
 jne .Lbad6
 cmpb $10, 13(%rsp)
 jne .Lbad6
 mov $1, %eax
 mov $1, %ebx
 mov $1, %ecx
 mov $1, %edi
 mov $1, %esi
 mov $1, %r8d
 mov $1, %r9d
 mov $1, %r10d
 movq $2, 0(%rsp)
 movq $3, 8(%rsp)
 mov $4, %r11d
 call record_rollback_x86
 cmp $4328, %rax
 jne .Lbad4
#else
 mov x0, #5
 mov x1, #7
 fmov s0, #1.0
 fmov s1, #2.0
 bl record_mixed
 cmp x0, #6
 b.ne .Lbad1
 cmp x1, #9
 b.ne .Lbad1
 fmov w9, s0
 mov w10, #0x40800000
 cmp w9, w10
 b.ne .Lbad1
 fmov w9, s1
 mov w10, #0x40c00000
 cmp w9, w10
 b.ne .Lbad1
 fmov s0, #1.0
 fmov s1, #1.0
 fmov s2, #1.0
 fmov s3, #1.0
 bl record_hfa
 fmov w9, s0
 mov w10, #0x40000000
 cmp w9, w10
 b.ne .Lbad5
 fmov w9, s1
 mov w10, #0x40400000
 cmp w9, w10
 b.ne .Lbad5
 fmov w9, s2
 mov w10, #0x40800000
 cmp w9, w10
 b.ne .Lbad5
 fmov w9, s3
 mov w10, #0x40a00000
 cmp w9, w10
 b.ne .Lbad5
 mov x0, #11
 mov x1, #22
 mov x2, #33
 bl record_big
 cmp x0, #12
 b.ne .Lbad2
 cmp x1, #24
 b.ne .Lbad2
 cmp x2, #36
 b.ne .Lbad2
 mov x9, #11
 str x9, [sp, #8]
 mov x9, #22
 str x9, [sp, #16]
 bl record_array
 ldr x9, [sp, #24]
 cmp x9, #12
 b.ne .Lbad3
 ldr x9, [sp, #32]
 cmp x9, #24
 b.ne .Lbad3
 mov w9, #3
 strb w9, [sp, #8]
 mov w9, #10
 strb w9, [sp, #9]
 strb wzr, [sp, #10]
 strb wzr, [sp, #11]
 strb wzr, [sp, #12]
 mov w9, #7
 strb w9, [sp, #13]
 bl record_nested
 ldrb w9, [sp, #16]
 cmp w9, #4
 b.ne .Lbad6
 ldrb w9, [sp, #17]
 cmp w9, #12
 b.ne .Lbad6
 ldrb w9, [sp, #18]
 cbnz w9, .Lbad6
 ldrb w9, [sp, #19]
 cbnz w9, .Lbad6
 ldrb w9, [sp, #20]
 cbnz w9, .Lbad6
 ldrb w9, [sp, #21]
 cmp w9, #10
 b.ne .Lbad6
.irp n,0,1,2,3,4,5,6,7,8,9,10,11,12,13,14
 mov x\n, #1
.endr
 mov x16, #2
 str x16, [sp, #8]
 mov x16, #3
 str x16, [sp, #16]
 mov x15, #4
 bl record_rollback_arm
 mov x9, #4335
 cmp x0, x9
 b.ne .Lbad4
#endif
#ifdef __x86_64__
 movabs $0xc000000000000000, %r12
 mov %r12, 0(%rsp)
 movq $0x3fff, 8(%rsp)
 call record_extended
 movabs $0xc000000000000000, %r12
 cmp %r12, 16(%rsp)
 jne .Lbad7
 cmpw $0x3fff, 24(%rsp)
 jne .Lbad7
 xor %eax, %eax
#else
 mov x9, #0x3fff800000000000
 stp xzr, x9, [sp, #8]
 bl record_extended
 ldp x9, x10, [sp, #24]
 cbnz x9, .Lbad7
 mov x9, #0x3fff800000000000
 cmp x10, x9
 b.ne .Lbad7
 mov x0, #0
#endif
 restore_regs
.Lbad1:
#ifdef __x86_64__
 mov $1, %eax
#else
 mov x0, #1
#endif
 restore_regs
.Lbad2:
#ifdef __x86_64__
 mov $2, %eax
#else
 mov x0, #2
#endif
 restore_regs
.Lbad3:
#ifdef __x86_64__
 mov $3, %eax
#else
 mov x0, #3
#endif
 restore_regs
.Lbad4:
#ifdef __x86_64__
 mov $4, %eax
#else
 mov x0, #4
#endif
 restore_regs
.Lbad5:
#ifdef __x86_64__
 mov $5, %eax
#else
 mov x0, #5
#endif
 restore_regs
.Lbad6:
#ifdef __x86_64__
 mov $6, %eax
#else
 mov x0, #6
#endif
 restore_regs
.Lbad7:
#ifdef __x86_64__
 mov $7, %eax
#else
 mov x0, #7
#endif
 restore_regs
.section .note.GNU-stack,"",%progbits
`
	const caller = `extern int bridge_records(void);
int main(void) { return bridge_records(); }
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
