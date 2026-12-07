//go:build linux && (amd64 || arm64)

package nyancc

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

// glibc defines atexit and at_quick_exit only in libc_nonshared.a, so looking
// them up with dlsym panicked while a Go assembly package initialized.
func TestAuditR6GoAssemblyAtexit(t *testing.T) {
	const source = `
#include <stdio.h>
#include <stdlib.h>
static void first(void) { puts("first"); }
static void second(void) { puts("second"); }
static void quick(void) { puts("quick"); fflush(stdout); }
extern "Go" int Run(int quickly) {
    atexit(first);
    atexit(second);
    at_quick_exit(quick);
    puts("running");
    fflush(stdout);
    if (quickly) quick_exit(5);
    exit(4);
}
`
	decl, asm, err := EmitGoAssemblyPackageUnits([]TranslationUnit{
		{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}},
	}, compile.TargetSpec{}, "main", nil)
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
		"main.go":                              "package main\nimport \"os\"\nfunc main() { Run(int32(len(os.Args) - 1)) }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	binary := filepath.Join(dir, "fixture")
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", binary, ".")
	build.Dir = dir
	build.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+runtime.GOARCH)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build generated Go bindings: %v\n%s", err, output)
	}
	for _, tc := range []struct {
		args   []string
		output string
		status int
	}{
		{nil, "running\nsecond\nfirst\n", 4},
		{[]string{"quick"}, "running\nquick\n", 5},
	} {
		cmd := exec.Command(binary, tc.args...)
		output, err := cmd.Output()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != tc.status || string(output) != tc.output {
			t.Errorf("args %v: output %q, error %v; want %q and exit status %d", tc.args, output, err, tc.output, tc.status)
		}
	}
}
