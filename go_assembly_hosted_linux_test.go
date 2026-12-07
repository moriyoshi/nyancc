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

func TestGoAssemblyHostedLibrary(t *testing.T) {
	const first = `
#include <stdlib.h>
#include <stdio.h>
static long (*parse)(const char *, char **, int) = strtol;
static thread_local int (*absolute)(int) = abs;
alignas(64) static FILE **out = &stdout;
int hosted_check(void) {
    char *end;
    const char *bad = "0b2";
    char formatted[16];
    int scanned = 0;
    if (parse(" -0B101!", &end, 0) != -5 || *end != '!') return 1;
    if (parse("0b11!", &end, 2) != 3 || *end != '!') return 2;
    if (parse(bad, &end, 0) != 0 || end != bad + 1) return 3;
    if (parse("0b11!", &end, 16) != 0xb11 || *end != '!') return 4;
    if (absolute(-42) != 42 || out != &stdout || !*out) return 5;
    if (sscanf("0b101!", "%i", &scanned) != 1 || scanned != 5) return 6;
    if (snprintf(formatted, sizeof formatted, "%w8d", 257) != 1 ||
        formatted[0] != '1' || formatted[1] != 0) return 7;
    return 0;
}
`
	const second = `
#include <math.h>
int hosted_check(void);
extern "Go" int HostedCheck(void) {
    int status = hosted_check();
    if (status) return status;
    return pow(2.0, 3.0) == 8.0 ? 42 : 8;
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
		"a_early.go":                           "package main\nvar early = HostedCheck()\n",
		"main.go": `package main
func main() {
    if early != 42 || HostedCheck() != 42 { panic("hosted library") }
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
