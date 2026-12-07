//go:build linux && (amd64 || arm64)

package nyancc

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestEmitObjectGoSystemStackLargeAlignedRecords(t *testing.T) {
	const source = `
struct Large { _Alignas(64) unsigned char bytes[32835]; };
struct Aligned { unsigned char first; _Alignas(64) long value; unsigned char last; };
extern "Go" struct Large gateway_large(long a, struct Large v, long b, long c, long d, long e) {
  v.bytes[0] += a+d; v.bytes[16416] += b+e; v.bytes[sizeof v.bytes - 1] += a+b+c;
  return v;
}
extern "Go" struct Aligned gateway_aligned(struct Aligned v) {
  v.first += 1; v.value += 2; v.last += 3; return v;
}
`
	const scalarCount = 530
	params := make([]string, scalarCount)
	for i := range params {
		params[i] = fmt.Sprintf("long a%d", i)
	}
	wideScalar := fmt.Sprintf(`
extern "Go" long gateway_scalar(%s) {
  return a0 == 1 && a8 == 9 && a16 == 17 && a265 == 266 && a529 == 530;
}
`, strings.Join(params, ", "))
	objectBytes, err := EmitGoSystemStackObject(TranslationUnit{Source: source + wideScalar}, compile.TargetSpec{})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	object := filepath.Join(dir, "large.o")
	if err := os.WriteFile(object, objectBytes, 0600); err != nil {
		t.Fatal(err)
	}
	// The assembly caller supplies ABIInternal's stack values and preserves the C
	// callee-saved registers. Probe each page before using the large stack frame.
	const bridge = `
.equ scalars, 530
.equ middle, 16416
.equ last, 32835 - 1
.equ result, (32835 + 7) & -8
.text
.globl bridge_large
bridge_large:
#ifdef __x86_64__
 push %rbx
 push %rbp
 push %r12
 push %r13
 push %r14
 push %r15
 mov $17, %r12d
.Lprobe_x86:
 sub $4096, %rsp
 testb $0, (%rsp)
 dec %r12d
 jne .Lprobe_x86
 sub $8, %rsp
 movb $10, 0(%rsp)
 movb $20, middle(%rsp)
 movb $30, last(%rsp)
 mov $3, %eax
 mov $5, %ebx
 mov $13, %ecx
 mov $7, %edi
 mov $11, %esi
 call gateway_large
 cmpb $20, result(%rsp)
 jne .Lbad_x86
 cmpb $36, result+middle(%rsp)
 jne .Lbad_x86
 cmpb $51, result+last(%rsp)
 jne .Lbad_x86
 mov $7, %eax
 mov $11, %ebx
 mov $13, %ecx
 call gateway_aligned
 cmp $8, %al
 jne .Lbad_x86
 cmp $13, %rbx
 jne .Lbad_x86
 cmp $16, %cl
 jne .Lbad_x86
 mov %rsp, %rdx
 mov $10, %eax
.Lscalar_x86:
 mov %rax, (%rdx)
 add $8, %rdx
 inc %rax
 cmp $(scalars+1), %rax
 jne .Lscalar_x86
 mov $1, %eax
 mov $2, %ebx
 mov $3, %ecx
 mov $4, %edi
 mov $5, %esi
 mov $6, %r8d
 mov $7, %r9d
 mov $8, %r10d
 mov $9, %r11d
 call gateway_scalar
 cmp $1, %rax
 jne .Lbad_x86
 xor %eax, %eax
 jmp .Ldone_x86
.Lbad_x86:
 mov $1, %eax
.Ldone_x86:
 add $69640, %rsp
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
 mov x19, #17
.Lprobe_arm:
 sub sp, sp, #1, lsl #12
 str xzr, [sp]
 subs x19, x19, #1
 b.ne .Lprobe_arm
 add x9, sp, #8
 mov w10, #10
 strb w10, [x9]
 mov x11, #middle
 mov w10, #20
 strb w10, [x9, x11]
 mov x11, #last
 mov w10, #30
 strb w10, [x9, x11]
 mov x0, #3
 mov x1, #5
 mov x2, #13
 mov x3, #7
 mov x4, #11
 bl gateway_large
 add x9, sp, #8
 mov x11, #result
 add x9, x9, x11
 ldrb w10, [x9]
 cmp w10, #20
 b.ne .Lbad_arm
 mov x11, #middle
 ldrb w10, [x9, x11]
 cmp w10, #36
 b.ne .Lbad_arm
 mov x11, #last
 ldrb w10, [x9, x11]
 cmp w10, #51
 b.ne .Lbad_arm
 mov x0, #7
 mov x1, #11
 mov x2, #13
 bl gateway_aligned
 cmp x0, #8
 b.ne .Lbad_arm
 cmp x1, #13
 b.ne .Lbad_arm
 cmp x2, #16
 b.ne .Lbad_arm
 add x16, sp, #8
 mov x17, #17
.Lscalar_arm:
 str x17, [x16], #8
 add x17, x17, #1
 cmp x17, #(scalars+1)
 b.ne .Lscalar_arm
.irp n,0,1,2,3,4,5,6,7,8,9,10,11,12,13,14,15
 mov x\n, #(\n+1)
.endr
 bl gateway_scalar
 cmp x0, #1
 b.ne .Lbad_arm
 mov x0, #0
 b .Ldone_arm
.Lbad_arm:
 mov x0, #1
.Ldone_arm:
 add sp, sp, #17, lsl #12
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
	const caller = `extern int bridge_large(void);
int main(void) { return bridge_large(); }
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
