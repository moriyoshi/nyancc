//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/moriyoshi/bao/linuxelf"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestGoAssemblyThreadLocal(t *testing.T) {
	const source = `
thread_local long global_initialized = 11;
thread_local long global_zero;
static thread_local long static_initialized = 23;
static thread_local long static_zero;
alignas(64) static thread_local long aligned = 47;
static long target = 59;
static long callback(long n) { return n + 61; }
static thread_local long *data_pointer = &target;
static thread_local long (*function_pointer)(long) = callback;
static long *nested(void) { static thread_local long value = 31; return &value; }
extern "Go" int Initial(void) {
  return global_initialized == 11 && global_zero == 0 &&
         static_initialized == 23 && static_zero == 0 && *nested() == 31 &&
         aligned == 47 && ((unsigned long)&aligned % 64) == 0 &&
         *data_pointer == 59 && function_pointer(9) == 70;
}
extern "Go" void Store(long n) {
  global_initialized = n; global_zero = n + 1;
  static_initialized = n + 2; static_zero = n + 3; *nested() = n + 4;
  aligned = n + 5;
}
extern "Go" int Verify(long n) {
  return global_initialized == n && global_zero == n + 1 &&
         static_initialized == n + 2 && static_zero == n + 3 && *nested() == n + 4 &&
         aligned == n + 5 && *data_pointer == 59 && function_pointer(9) == 70;
}
extern "Go" unsigned long GlobalAddress(void) { return (unsigned long)&global_initialized; }
extern "Go" unsigned long StaticAddress(void) { return (unsigned long)&static_zero; }
extern "Go" unsigned long NestedAddress(void) { return (unsigned long)nested(); }
`
	const peer = `
extern thread_local long global_initialized;
extern "Go" int Peer(long n) { return global_initialized == n; }
`
	const caller = `package main
import (
 "fmt"
 "runtime"
)
type result struct { id int; global, local, nested uint64; err string }
func main() {
 const count = 4
 ready := make(chan result, count)
 release := make(chan struct{})
 finished := make(chan result, count)
 for i := 0; i < count; i++ { go func(id int) {
  runtime.LockOSThread()
  defer runtime.UnlockOSThread()
  r := result{id: id}
  if Initial() != 1 || Peer(11) != 1 { r.err = "initial values" }
  r.global, r.local, r.nested = GlobalAddress(), StaticAddress(), NestedAddress()
  Store(int64(100 + id*10))
  ready <- r
  <-release
  if Verify(int64(100 + id*10)) != 1 || Peer(int64(100 + id*10)) != 1 { r.err = "values after other threads wrote" }
  if r.global != GlobalAddress() || r.local != StaticAddress() || r.nested != NestedAddress() { r.err = "unstable address" }
  finished <- r
 }(i) }
 seenGlobal, seenLocal, seenNested := map[uint64]bool{}, map[uint64]bool{}, map[uint64]bool{}
 for i := 0; i < count; i++ {
  r := <-ready
  if r.err != "" { panic(fmt.Sprintf("thread %d: %s", r.id, r.err)) }
  if r.global == 0 || r.local == 0 || r.nested == 0 || seenGlobal[r.global] || seenLocal[r.local] || seenNested[r.nested] { panic("TLS addresses are not distinct") }
  seenGlobal[r.global], seenLocal[r.local], seenNested[r.nested] = true, true, true
 }
 close(release)
 for i := 0; i < count; i++ { if r := <-finished; r.err != "" { panic(fmt.Sprintf("thread %d: %s", r.id, r.err)) } }
}
`
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			decl, asm, err := EmitGoAssemblyPackageUnits([]TranslationUnit{{Source: source}, {Source: peer}}, compile.TargetSpec{Architecture: arch}, "main", nil)
			if err != nil {
				t.Fatal(err)
			}
			sums, err := os.ReadFile("go.sum")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			for name, content := range map[string]string{
				"go.mod": "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
				"go.sum": string(sums), "entry.go": decl, "entry.s": asm, "main.go": caller,
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			action := "build"
			if arch == runtime.GOARCH {
				action = "run"
			}
			cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), action, "-mod=mod", ".")
			cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+arch)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("go %s: %v\n%s", action, err, output)
			}
			if arch != runtime.GOARCH {
				if emulator, err := exec.LookPath("qemu-" + map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[arch]); err == nil {
					sysroot := os.Getenv("QEMU_LD_PREFIX")
					if sysroot == "" {
						sysroot = "/"
					}
					if err := linuxelf.ValidateSysrootTarget(sysroot, arch); err != nil {
						t.Logf("cross-compiled Go caller; emulator sysroot unavailable: %v", err)
						return
					}
					if output, err := exec.Command(emulator, filepath.Join(dir, "fixture")).CombinedOutput(); err != nil {
						t.Fatalf("emulated caller: %v\n%s", err, output)
					}
				}
			}
		})
	}
}
