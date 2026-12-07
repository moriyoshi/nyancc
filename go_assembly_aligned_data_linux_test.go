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

func TestGoAssemblyOveralignedData(t *testing.T) {
	const source = `
alignas(64) static long initialized[3] = { 11, 23, 37 };
alignas(64) static long zeroed[2];
static long ordinary = 41;
static long *interior = initialized + 1;
alignas(64) static long *aligned_pointer = &ordinary;
struct self_ref { long value; long *pointer; };
alignas(64) static struct self_ref self = { 43, &self.value };
static thread_local long *tls_pointer = initialized + 2;
extern "Go" int CheckInitial(void) {
  return (unsigned long)initialized % 64 == 0 &&
         (unsigned long)zeroed % 64 == 0 &&
         (unsigned long)&aligned_pointer % 64 == 0 &&
         (unsigned long)&self % 64 == 0 && self.pointer == &self.value && *self.pointer == 43 &&
         initialized[0] == 11 && initialized[1] == 23 && initialized[2] == 37 &&
         zeroed[0] == 0 && zeroed[1] == 0 &&
         interior == initialized + 1 && *interior == 23 &&
         aligned_pointer == &ordinary && *aligned_pointer == 41 &&
         tls_pointer == initialized + 2 && *tls_pointer == 37;
}
extern "Go" unsigned long InitializedAddress(void) { return (unsigned long)initialized; }
extern "Go" unsigned long ZeroedAddress(void) { return (unsigned long)zeroed; }
extern "Go" void Change(void) {
  *interior = 101; zeroed[1] = 103; *aligned_pointer = 107; *tls_pointer = 109; *self.pointer = 113;
}
extern "Go" int CheckChanged(void) {
  return initialized[0] == 11 && initialized[1] == 101 && initialized[2] == 109 &&
         zeroed[0] == 0 && zeroed[1] == 103 && ordinary == 107 &&
         interior == initialized + 1 && tls_pointer == initialized + 2 &&
         aligned_pointer == &ordinary && self.pointer == &self.value && self.value == 113;
}
`
	const caller = `package main
import "runtime"
var early = CheckInitial()
var initialAddress = InitializedAddress()
var zeroAddress = ZeroedAddress()
func main() {
 if early != 1 || initialAddress == 0 || zeroAddress == 0 || initialAddress == zeroAddress { panic("initial data") }
 Change()
 runtime.GC()
 if CheckChanged() != 1 || InitializedAddress() != initialAddress || ZeroedAddress() != zeroAddress { panic("changed data or unstable address") }
}
`
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			decl, asm, err := EmitGoAssemblyPackage(TranslationUnit{Source: source}, compile.TargetSpec{Architecture: arch}, "main", nil)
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
