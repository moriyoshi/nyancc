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

func TestEmitGoAssemblyWorkspace(t *testing.T) {
	const source = `
long calculate(long n) {
  alignas(16) volatile long values[96];
  long total = 0;
  for (int i = 0; i < 96; ++i) values[i] = n + i;
  for (int i = 0; i < 96; ++i) total += values[i];
  if ((unsigned long)&values[0] % 16 != 0) return -1;
  return total;
}
`
	decl, asm, err := EmitGoAssembly(TranslationUnit{Source: source}, compile.TargetSpec{}, "main", "Calculate")
	if err != nil {
		t.Fatal(err)
	}
	const caller = `package main
import "runtime"
func main() {
  done := make(chan struct{})
  go func() { for { select { case <-done: return; default: runtime.GC() } } }()
  defer close(done)
  work := make(chan int64, 4)
  for worker := int64(0); worker < 4; worker++ {
    go func() {
      var errors int64
      for i := int64(0); i < 64; i++ {
        n := i + worker*64
        if Calculate(n) != n*96 + (95*96)/2 { errors++ }
      }
      work <- errors
    }()
  }
  for i := 0; i < 4; i++ { if got := <-work; got != 0 { panic(got) } }
}
`
	dir := t.TempDir()
	for name, body := range map[string]string{
		"go.mod": "module fixture\n\ngo 1.26.0\n", "main.go": caller, "entry.go": decl, "entry.s": asm,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, action := range []string{"run", "vet"} {
		cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), action, ".")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+runtime.GOARCH)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go %s: %v\n%s\n%s", action, err, output, asm)
		}
	}
}
