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

// The async-signal-safety guard in Go assembly output: signal and sigaction
// are nyancc's wrappers there too (library/signal.c), the thread-local depth is
// the generated package's, and the run-time checks sit in the generated code.
func TestGoAssemblySignalGuard(t *testing.T) {
	const first = `
#include <signal.h>
#include <errno.h>
#include <stdlib.h>
long write(int, const void *, unsigned long);
static volatile sig_atomic_t got;
static void h(int s) { got = s; write(2, "", 0); errno = 99; }
static int unsafe_calls;
static void unsafe(void) { unsafe_calls++; abs(-1); }
static void (*volatile fp)(void) = unsafe;
int signal_check(void) {
    signal(SIGUSR1, h);
    errno = 7;
    raise(SIGUSR1);
    if (got != SIGUSR1 || errno != 7) return 1;
    fp();
    fp();
    return unsafe_calls == 2 ? 0 : 2;
}
`
	const second = `
int signal_check(void);
extern "Go" int SignalCheck(void) {
    int status = signal_check();
    return status ? status : 42;
}
`
	units := []TranslationUnit{
		{Source: first, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}},
		{Source: second, Options: SourceOptions{IncludeFS: StandardHeaders()}},
	}
	decl, asm, err := EmitGoAssemblyPackageUnits(units, compile.TargetSpec{}, "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":                               "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
		"go.sum":                               string(sums),
		"z_generated.go":                       decl,
		"z_generated_" + runtime.GOARCH + ".s": asm,
		"main.go": `package main
func main() {
    if SignalCheck() != 42 { panic("signal guard") }
}
`,
	} {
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
