//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestEmitGoAssemblyFloats(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			dir := t.TempDir()
			fixtures := []struct{ name, source string }{
				{"F32", "float f(float x) { return x; }"},
				{"F64", "double f(double x) { return x; }"},
				{"Mixed", "double f(int a, float b, long c, double d, unsigned short e, float f) { return a+b+c+d+e+f; }"},
				{"Integer", "int f(float a, int b, double c, int d) { return a+b+c+d; }"},
				{"Narrow", "float f(signed char a, double b, short c, float d) { return a+b+c+d; }"},
			}
			files := map[string]string{
				"go.mod": "module fixture\n\ngo 1.26.0\n",
				"main.go": `package main
import ("math"; "runtime")
func main() {
 done := make(chan struct{})
 go func() { for { select { case <-done: return; default: runtime.GC() } } }()
 defer close(done)
 for i:=0; i<1000; i++ {
  if Mixed(-2, 1.25, 8, 0.5, 10, 2.25) != 20 { panic("mixed") }
  if Integer(1.25, 3, 2.75, 5) != 12 { panic("integer") }
  if Narrow(-3, 2.5, 6, 0.25) != 5.75 { panic("narrow") }
  if math.Float32bits(F32(math.Float32frombits(0x80000000))) != 0x80000000 { panic("f32") }
  if math.Float64bits(F64(math.Float64frombits(0x7ff8000000000042))) != 0x7ff8000000000042 { panic("f64") }
  if i%100==0 { runtime.Gosched() }
 }
}
`,
			}
			for _, fixture := range fixtures {
				decl, asm, err := EmitGoAssembly(TranslationUnit{Source: fixture.source + "\n"}, compile.TargetSpec{Architecture: arch}, "main", fixture.name)
				if err != nil {
					t.Fatalf("%s: %v", fixture.name, err)
				}
				files[fixture.name+".go"], files[fixture.name+"_"+arch+".s"] = decl, asm
			}
			for name, content := range files {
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
					run.Env = cmd.Env
					if output, err := run.CombinedOutput(); err != nil {
						t.Fatalf("emulated Go caller: %v\n%s", err, output)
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
