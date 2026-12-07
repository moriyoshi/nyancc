package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nyanjit/nyancc"
)

func TestExecutableDriver(t *testing.T) {
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("requires a Linux amd64 or arm64 linker")
	}
	driver, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("system compiler driver unavailable")
	}
	crt, err := exec.Command(driver, "-print-file-name=Scrt1.o").Output()
	if err != nil {
		t.Skipf("could not locate C startup objects: %v", err)
	}
	if _, err := os.Stat(strings.TrimSpace(string(crt))); err != nil {
		t.Skipf("C startup object unavailable: %v", err)
	}

	dir := t.TempDir()
	mainPath := writeExecutableTestSource(t, dir, "main.c", `
#include <math.h>
#include <stdio.h>
#include <string.h>
long peer(void);
static long helper(void) { return 2; }
int main(int argc, char **argv) {
    volatile double square = 1600;
    if (argc != 2 || strcmp(argv[1], "hello") ||
        fmaximum_num(NAN, sqrt(square)) + helper() != peer())
        return 3;
    puts("Nyancc executable works");
}
`)
	peer := writeExecutableTestSource(t, dir, "peer.c", `
#include <stdlib.h>
#include <stdatomic.h>
struct pair { long first, second; };
static long helper(void) { return strtol("0b101010", 0, 0); }
long peer(void) {
    _Atomic(struct pair) value;
    struct pair initial = { helper(), 1 };
    atomic_init(&value, initial);
    return atomic_load(&value).first;
}
`)
	output := filepath.Join(dir, "program")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-o", output, "-cc", driver, mainPath, peer}, &stdout, &stderr); status != 0 || stdout.Len() != 0 {
		t.Fatalf("compile returned %d, stdout %q, stderr %q", status, &stdout, &stderr)
	}
	cmd := exec.Command(output, "hello")
	cmd.Dir = dir
	if result, err := cmd.CombinedOutput(); err != nil || string(result) != "Nyancc executable works\n" {
		t.Fatalf("run executable: %v, output %q", err, result)
	}
}

func TestExecutableDriverPreservesFilesOnFailure(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("requires a Linux amd64 or arm64 object target")
	}
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "input.c", "int main(void) { return 0; }\n")
	old := "previous output"
	output := writeExecutableTestSource(t, dir, "output", old)
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-o", output, "-cc", filepath.Join(dir, "missing-linker"), source}, &stdout, &stderr); status != 1 || !strings.Contains(stderr.String(), "missing-linker") {
		t.Fatalf("failed link returned %d with stderr %q", status, &stderr)
	}
	if after, err := os.ReadFile(output); err != nil || string(after) != old {
		t.Fatalf("existing output after failed link: %q, %v", after, err)
	}
	stderr.Reset()
	if status := run([]string{"-o", source, source}, &stdout, &stderr); status != 1 || !strings.Contains(stderr.String(), "would replace input") {
		t.Fatalf("input overwrite returned %d with stderr %q", status, &stderr)
	}
}

func TestParseExecutableOptions(t *testing.T) {
	o, err := parseArgs([]string{"first.c", "-o", "app", "-target=amd64", "-cc", "other-cc", "-sysroot", "root", "-Llib", "-l", "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if o.inv.Mode != nyancc.ModeLink || o.executable.path != "app" || o.target != "amd64" || o.executable.driver != "other-cc" ||
		o.executable.sysroot != "root" || strings.Join(o.executable.libraries, " ") != "-Llib -ldemo" {
		t.Fatalf("unexpected executable options: %+v", o)
	}
	for _, args := range [][]string{
		{"-o"}, {"-o", "a", "-abi=go", "first.c"}, {"-o", "a", "-emit-object", "first.c"},
		{"-emit-object", "-o", "a", "first.c"}, {"-cc", "other", "first.c"}, {"-lfoo", "first.c"},
		{"-nostdlib", "first.c"}, {"-nostdlib", "-emit-object", "first.c"},
	} {
		if _, err := parseArgs(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
}

func writeExecutableTestSource(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}
