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

// Go assembly built from C functions that contain setjmp: the C bodies run
// on the system stack through the native-call bindings, so the checkpoint's
// frame stays live and the key and token are the library's own. A function
// that calls nothing falls back to the same path.
func TestEmitGoAssemblySetjmp(t *testing.T) {
	const source = `
#include <setjmp.h>
static void jump(jmp_buf env, int value) { longjmp(env, value); }
static int nested(int n) {
    jmp_buf local;
    if (n == 0) return 0;
    int r = setjmp(local);
    if (r == 0) jump(local, n);
    return r + nested(n - 1);
}
extern "Go" int Recursive(int n) { return nested(n); }
extern "Go" int Direct(int value) {
    jmp_buf env;
    int r = setjmp(env);
    if (r == 0) jump(env, value);
    return r;
}
`
	const caller = `package main
import (
    "runtime"
    "sync"
)
func main() {
    var workers sync.WaitGroup
    for i := 0; i < 4; i++ {
        workers.Go(func() {
            for j := 0; j < 200; j++ {
                if Recursive(8) != 36 || Direct(-5) != -5 || Direct(0) != 1 { panic("setjmp result") }
                runtime.Gosched()
            }
        })
    }
    runtime.GC()
    workers.Wait()
}
`
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	spec := compile.TargetSpec{Architecture: runtime.GOARCH}
	decl, asm, err := EmitGoAssemblyPackageUnits([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, spec, "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod": "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
		"go.sum": string(sums), "caller.go": caller, "entries.go": decl, "entries.s": asm,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tool := filepath.Join(runtime.GOROOT(), "bin", "go")
	env := append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	build := exec.Command(tool, "build", "-mod=mod", ".")
	build.Dir, build.Env = dir, env
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, output)
	}
	if output, err := exec.Command(filepath.Join(dir, "fixture")).CombinedOutput(); err != nil {
		t.Fatalf("run fixture: %v\n%s", err, output)
	}
}
