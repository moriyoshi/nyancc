//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestEmitObjectGoInliningRestrictions(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		for _, tc := range []struct {
			name, source, want string
		}{
			{"static helper", `static long helper(void) { return 42; }
long (*address)(void) = helper;
long entry(void) { return helper(); }`, ""},
			{"scalar argument", `static long helper(long x) { return x + 1; }
long entry(long x) { return helper(x); }`, ""},
			{"helper needing workspace", `static long helper(long x) { volatile long a[2]; a[0] = x; return a[0]; }
long entry(long x) { return helper(x); }`, "require no stack frame, workspace, or calls"},
			{"unresolved call", `extern long helper(long);
long entry(long x) { return helper(x); }`, "require leaf functions"},
			{"interposable definition", `long helper(long x) { return x + 1; }
long entry(long x) { return helper(x); }`, "require leaf functions"},
		} {
			t.Run(arch+"/"+tc.name, func(t *testing.T) {
				_, err := EmitObject(TranslationUnit{Source: tc.source + "\n"}, compile.TargetSpec{Architecture: arch}, abi.Go)
				if tc.want == "" && err != nil {
					t.Fatal(err)
				}
				if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
					t.Fatalf("got %v, want error containing %q", err, tc.want)
				}
			})
		}
	}
}

// The foreign-call transition places the generated code on the runtime's
// system stack. An arbitrary ELF symbol cannot be presented as a normal Go
// function: the linker cannot provide the runtime metadata for its frames.
func TestEmitObjectGoRegisterEntryFromGo(t *testing.T) {
	goTool := filepath.Join(runtime.GOROOT(), "bin", "go")
	cgoEnv := exec.Command(goTool, "env", "CGO_ENABLED")
	cgoEnabled, err := cgoEnv.Output()
	if err != nil {
		t.Fatalf("query cgo availability: %v", err)
	}
	if strings.TrimSpace(string(cgoEnabled)) != "1" {
		t.Skip("cgo is disabled")
	}
	dir := t.TempDir()
	// Check the same Go and C toolchains used by the actual fixture. A bare
	// cross compiler may build freestanding C but cannot link a cgo program.
	for name, content := range map[string]string{
		"go.mod":  "module fixture\n\ngo 1.26.0\n",
		"main.go": "package main\n/* static int probe(void) { return 42; } */\nimport \"C\"\nfunc main() { if C.probe() != 42 { panic(\"probe\") } }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	probe := exec.Command(goTool, "run", ".")
	probe.Dir = dir
	probe.Env = append(os.Environ(), "GOWORK=off")
	if output, err := probe.CombinedOutput(); err != nil {
		t.Skipf("hosted cgo toolchain unavailable: %v\n%s", err, output)
	}
	writeObjectFixture(t, dir, "entry.o", `
long base = 2;
static long constant(void) { return 2; }
static long helper(long x, long y) { return x * 10 + y; }
static long twice(long x) { return x + x; }
static long narrow(signed char x) { return x; }
long go_register_entry(long x, long y) {
  return helper(x, y) + constant() + twice(base++) + narrow(255) + (x ? y : x);
}
`, abi.Go)
	systemObject, err := EmitGoSystemStackObject(TranslationUnit{Source: `
extern long native_sum(const volatile long *);
long c_difference(long x, long y) { return x - y; }
extern "Go" long go_system_entry(long x, long y) {
    volatile long values[2] = {x, y};
    return native_sum(values) + c_difference(x, y);
}
`}, compile.TargetSpec{})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "system.o"), systemObject, 0600); err != nil {
		t.Fatal(err)
	}
	const mainSource = `package main
/*
#cgo LDFLAGS: ${SRCDIR}/entry.o ${SRCDIR}/system.o
long bridge(long, long), bridge_system_stack(long, long), c_difference(long, long);
*/
import "C"
func main() {
    if got := C.bridge(3, 10); got != 55 { panic(int(got)) }
    if got := C.bridge(0, 10); got != 17 { panic(int(got)) }
    if got := C.bridge_system_stack(3, 7); got != 13 { panic(int(got)) }
    if got := C.bridge_system_stack(1, -7); got != -5 { panic(int(got)) }
    if got := C.c_difference(3, 7); got != -4 { panic(int(got)) }
}
`
	// Preserve the platform ABI's nonvolatile registers around the Go ABI
	// entry, whose register allocation follows different rules.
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
bridge_for bridge, go_register_entry
bridge_for bridge_system_stack, go_system_entry
.section .note.GNU-stack,"",%progbits
`
	for name, content := range map[string]string{
		"go.mod":   "module fixture\n\ngo 1.26.0\n",
		"main.go":  mainSource,
		"bridge.S": bridge,
		"helper.c": "long native_sum(const volatile long *p) { return p[0] + 2 * p[1]; }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(goTool, "run", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run Go caller: %v\n%s", err, output)
	}
}
