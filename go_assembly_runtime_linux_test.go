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

func TestGoAssemblyCompilerRuntimeImports(t *testing.T) {
	const source = `
#include <complex.h>
extern "Go" int RuntimeCheck(int n) {
    double complex x = CMPLX(n, 4);
    double complex y = CMPLX(1, 1);
    double complex result = x / y;
    int values[n];
    for (int i = 0; i < n; i++) values[i] = i;
    return creal(result) == 4 && cimag(result) == 0 && values[n - 1] == 3;
}
`
	unit := TranslationUnit{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}
	decl, asm, err := EmitGoAssemblyPackage(unit, compile.TargetSpec{}, "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	helper := "__divxc3"
	if runtime.GOARCH == "arm64" {
		helper = "__divtc3"
	}
	for _, name := range []string{helper, "posix_memalign", "free"} {
		if !strings.Contains(decl, name) {
			t.Fatalf("generated Go bindings do not import %s", name)
		}
	}
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files := map[string]string{
		"go.mod": "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
		"go.sum": string(sums), "generated.go": decl, "generated.s": asm,
		"main.go": `package main
func main() {
    for i := 0; i < 10; i++ {
        if RuntimeCheck(4) != 1 { panic("complex division or VLA") }
    }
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
