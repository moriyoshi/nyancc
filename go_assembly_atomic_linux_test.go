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

func TestGoAssemblyWideAtomicMembers(t *testing.T) {
	_, closeLibrary, err := openAtomicLibrary()
	if err != nil {
		t.Skipf("libatomic unavailable: %v", err)
	}
	if err := closeLibrary(); err != nil {
		t.Fatal(err)
	}
	const source = `
#include <stdatomic.h>
struct pair { long a, b; };
struct holder { _Atomic(struct pair) value; };
static struct holder object;
alignas(64) static long bias = 1;
static thread_local long local = 30;
extern "Go" long Next(void) {
    struct pair v = atomic_load(&object.value);
    v.a += 1; v.b += 10;
    atomic_store(&object.value, v);
    return v.a + v.b + bias + local;
}
`
	unit := TranslationUnit{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}
	decl, asm, err := EmitGoAssemblyPackage(unit, compile.TargetSpec{}, "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":                               "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
		"go.sum":                               string(sums),
		"z_generated.go":                       decl,
		"z_generated_" + runtime.GOARCH + ".s": asm,
		"a_early.go":                           "package main\nvar first = Next()\nvar second = Next()\n",
		"main.go": `package main
func main() {
    if first != 42 || second != 53 || Next() != 64 { panic("wide atomic member") }
}
`,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "run", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+runtime.GOARCH)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run generated Go bindings: %v\n%s", err, output)
	}
}
