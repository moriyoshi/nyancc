//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestEmitObjectGoScalarConditional(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		for _, tc := range []struct{ name, source string }{
			{"parameters", `long entry(long condition, long a, long b) { return condition ? a : b; }`},
			{"constants", `long entry(long condition) { return condition ? 17 : 29; }`},
			{"mixed", `long entry(long condition, long a) { return condition ? a : -7; }`},
			{"logical or", `long entry(long a, long b) { return a || b; }`},
			{"nested", `long entry(long a, long b, long c) { return a ? (b ? 11 : 22) : (c ? 33 : 44); }`},
		} {
			t.Run(arch+"/"+tc.name, func(t *testing.T) {
				if _, err := EmitObject(TranslationUnit{Source: tc.source + "\n"}, compile.TargetSpec{Architecture: arch}, abi.Go); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestEmitGoAssemblyConditionalSideEffects(t *testing.T) {
	const source = `long entry(long condition, long *a, long *b) {
  return condition ? ++*a : ++*b;
}`
	const caller = `package main
import ("runtime"; "unsafe")
func main() {
 a, b := new(int64), new(int64)
 *a, *b = 10, 20
 var pin runtime.Pinner
 pin.Pin(a); pin.Pin(b)
 defer pin.Unpin()
 pa, pb := uintptr(unsafe.Pointer(a)), uintptr(unsafe.Pointer(b))
 if Entry(1, pa, pb) != 11 || *a != 11 || *b != 20 { panic("true branch") }
 if Entry(0, pa, pb) != 21 || *a != 11 || *b != 21 { panic("false branch") }
 runtime.KeepAlive(a); runtime.KeepAlive(b)
}`
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			decl, asm, err := EmitGoAssembly(TranslationUnit{Source: source + "\n"}, compile.TargetSpec{Architecture: arch}, "main", "Entry")
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			for name, content := range map[string]string{
				"go.mod": "module fixture\n\ngo 1.26.0\n", "main.go": caller,
				"entry.go": decl, "entry_" + arch + ".s": asm,
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			action := "build"
			if arch == runtime.GOARCH {
				action = "run"
			}
			cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), action, ".")
			cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+arch)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("Go caller: %v\n%s", err, output)
			}
			if arch != runtime.GOARCH {
				if emulator, err := exec.LookPath("qemu-" + map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[arch]); err == nil {
					run := exec.Command(emulator, filepath.Join(dir, "fixture"))
					if output, err := run.CombinedOutput(); err != nil {
						t.Fatalf("emulated caller: %v\n%s", err, output)
					}
				} else {
					t.Logf("cross-built fixture; emulator unavailable: %v", err)
				}
			}
		})
	}
}
