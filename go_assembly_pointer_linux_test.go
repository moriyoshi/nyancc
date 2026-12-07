//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestEmitGoAssemblyPointers(t *testing.T) {
	const source = `
static int values[2] = {17, 29};
int *address(int i) { return &values[i]; }
int *identity(int *p) { return p; }
int read(int *p) { return p ? *p : -1; }
int update(int *p, double v, int add) { *p += (int)v + add; return *p; }
`
	exports := map[string]string{"address": "Address", "identity": "Identity", "read": "Read", "update": "Update"}
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			decl, asm, err := EmitGoAssemblyPackage(TranslationUnit{Source: source}, compile.TargetSpec{Architecture: arch}, "main", exports)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(decl, "func Identity(a0 uintptr) (ret uintptr)") {
				t.Fatalf("pointer declaration: %s", decl)
			}
			files := map[string]string{
				"go.mod":                 "module fixture\n\ngo 1.26.0\n",
				"entries.go":             decl,
				"entries_" + arch + ".s": asm,
				"main.go": `package main
import ("runtime"; "unsafe")
func main() {
 a, b := Address(0), Address(1)
 if a == 0 || b-a != 4 || Identity(a) != a || Identity(0) != 0 || Read(0) != -1 { panic("address") }
 if Read(a) != 17 || Read(b) != 29 || Update(b, 2.5, 3) != 34 || Read(b) != 34 { panic("static") }
 v := new(int32)
 *v = 21
 var pin runtime.Pinner
 pin.Pin(v)
 defer pin.Unpin()
 p := uintptr(unsafe.Pointer(v))
 for i := 0; i < 100; i++ {
  runtime.GC()
  if Identity(p) != p || Update(p, 1, 1) != int32(23+2*i) { panic("pinned") }
 }
 runtime.KeepAlive(v)
}`,
			}
			dir := t.TempDir()
			for name, body := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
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
				}
			}
			vet := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "vet", ".")
			vet.Dir, vet.Env = dir, cmd.Env
			if output, err := vet.CombinedOutput(); err != nil {
				t.Fatalf("vet: %v\n%s", err, output)
			}
		})
	}
}
