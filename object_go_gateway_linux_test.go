//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

// The bridge enters the ELF Go ABI entry on a native stack. Calls and function
// addresses inside the translation unit still use the platform C convention.
func TestEmitObjectGoEntryNativeCallsAndFrame(t *testing.T) {
	dir := t.TempDir()
	objectBytes, err := EmitGoSystemStackObject(TranslationUnit{Source: `
extern long imported(const volatile long *);
extern double imported_float(double, long);
long public_helper(long x, long y) { return 10 * x + y; }
long (*helper_pointer)(long, long) = public_helper;
long go_entry(long x, long y) {
  volatile long saved[2 + (x & 1)] = {};
  saved[0] = x + 1;
  saved[1] = y + 2;
  return imported(saved) + helper_pointer(x, y) + public_helper(y, x);
}
double go_mixed(double x, long y, double z) {
  volatile double saved[2] = {x, z};
  return imported_float(saved[0], y) + saved[1];
}
`}, compile.TargetSpec{})
	if err != nil {
		t.Fatal(err)
	}
	object := filepath.Join(dir, "entry.o")
	if err := os.WriteFile(object, objectBytes, 0600); err != nil {
		t.Fatal(err)
	}
	const bridge = `
.text
.macro bridge_for name, target
.globl \name
\name:
#ifdef __x86_64__
  push %rbx
  push %rbp
  push %r12
  push %r13
  push %r14
  push %r15
  sub $8, %rsp
  mov %rdi, %rax
  mov %rsi, %rbx
  call \target
  add $8, %rsp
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
  bl \target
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
bridge_for bridge, go_entry
bridge_for bridge_mixed, go_mixed
.section .note.GNU-stack,"",%progbits
`
	const caller = `
extern long bridge(long, long);
extern double bridge_mixed(double, long, double);
long imported(const volatile long *values) { return 2 * values[0] + values[1]; }
double imported_float(double x, long y) { return 2 * x + y; }
int main(void) {
  if (bridge(3, 4) != 91) return 1;
  if (bridge(1, 7) != 101) return 2;
  if (bridge(2, 4) != 78) return 4;
  if (bridge_mixed(1.5, 5, 2.25) != 10.25) return 3;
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
