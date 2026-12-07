//go:build linux

package main

import (
	"bytes"
	"debug/elf"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func freestandingTestCompiler(t *testing.T) string {
	t.Helper()
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("requires a supported Linux object target")
	}
	driver, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("system compiler driver unavailable")
	}
	skipForeignCompiler(t, driver)
	return driver
}

func runFreestandingImage(t *testing.T, image string, args ...string) int {
	t.Helper()
	cmd := exec.Command(image, args...)
	out, err := cmd.CombinedOutput()
	// Cross-architecture test binaries can be run under QEMU without binfmt.
	if errors.Is(err, syscall.ENOEXEC) {
		emulator := map[string]string{"amd64": "qemu-x86_64", "arm64": "qemu-aarch64"}[runtime.GOARCH]
		cmd = exec.Command(emulator, append([]string{image}, args...)...)
		out, err = cmd.CombinedOutput()
	}
	if len(out) != 0 {
		t.Fatalf("unexpected image output: %q", out)
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		t.Fatalf("execute image: %v, output %q", err, out)
	}
	return 0
}

func TestFreestandingExecutable(t *testing.T) {
	driver := freestandingTestCompiler(t)
	cases := []struct {
		name, source string
		args         []string
		status       int
	}{
		{"arguments", `
#include <stddef.h>
#include <stdbit.h>
#include <stdint.h>
#include <string.h>
#if __STDC_HOSTED__ != 0
#error expected freestanding translation
#endif
int _start(int argc, char **argv) {
    volatile int n = argc + 1;
    int values[n];
    values[argc] = 37;
    if (argc != 3 || !argv || !argv[0] || !argv[1] || !argv[2] || argv[3] ||
        !stdc_has_single_bit((unsigned)n)) return 1;
    if (strlen(argv[1]) != 2 || argv[1][0] != 'h' || argv[1][1] != 'i') return 2;
    if (argv[2][0] != 'x' || argv[2][1] != 0) return 3;
    return values[argc];
}`, []string{"hi", "x"}, 37},
		{"no_arguments", `int _start(void) { return 42; }`, nil, 42},
		{"void_return", `void _start(void) { }`, nil, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := writeExecutableTestSource(t, dir, "start.c", tc.source+"\n")
			image := filepath.Join(dir, "image")
			var stdout, stderr bytes.Buffer
			if status := run([]string{"-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, source}, &stdout, &stderr); status != 0 {
				t.Fatalf("compile returned %d, stdout %q, stderr %q", status, &stdout, &stderr)
			}
			file, err := elf.Open(image)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			for _, prog := range file.Progs {
				if prog.Type == elf.PT_INTERP {
					t.Error("freestanding executable has a PT_INTERP program header")
				}
			}
			needed, err := file.ImportedLibraries()
			if err != nil {
				t.Fatalf("read ELF dependencies: %v", err)
			}
			if len(needed) != 0 {
				t.Errorf("freestanding executable has dependencies: %v", needed)
			}
			if status := runFreestandingImage(t, image, tc.args...); status != tc.status {
				t.Errorf("image returned %d, want %d", status, tc.status)
			}
		})
	}
}

func TestFreestandingExecutableInvalidStartPreservesOutput(t *testing.T) {
	driver := freestandingTestCompiler(t)
	for _, tc := range []struct{ name, source, diagnostic string }{
		{"missing", "int other(void) { return 0; }", "external definition of _start"},
		{"internal", "static int _start(void) { return 0; }", "external definition of _start"},
		{"signature", "long _start(int argc) { return argc; }", "_start must take void or (int, char **)"},
		{"reserved", "int __nyancc_freestanding_start; int _start(void) { return 0; }", "conflicts with the freestanding startup symbol"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := writeExecutableTestSource(t, dir, "start.c", tc.source+"\n")
			const previous = "previous output"
			image := writeExecutableTestSource(t, dir, "image", previous)
			var stdout, stderr bytes.Buffer
			if status := run([]string{"-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, source}, &stdout, &stderr); status != 1 || !strings.Contains(stderr.String(), tc.diagnostic) {
				t.Fatalf("compile returned %d, stdout %q, stderr %q; want %q", status, &stdout, &stderr, tc.diagnostic)
			}
			if got, err := os.ReadFile(image); err != nil || string(got) != previous {
				t.Fatalf("existing output after failure: %q, %v", got, err)
			}
		})
	}
}

func TestFreestandingExecutableStaticLibrary(t *testing.T) {
	driver := freestandingTestCompiler(t)
	archiver, err := exec.LookPath("ar")
	if err != nil {
		t.Skip("system archiver unavailable")
	}
	dir := t.TempDir()
	peer := writeExecutableTestSource(t, dir, "peer.c", "int peer(void) { return 63; }\n")
	object := filepath.Join(dir, "peer.o")
	if out, err := exec.Command(driver, "-ffreestanding", "-fno-stack-protector", "-c", peer, "-o", object).CombinedOutput(); err != nil {
		t.Fatalf("compile library: %v\n%s", err, out)
	}
	library := filepath.Join(dir, "libpeer.a")
	if out, err := exec.Command(archiver, "rcs", library, object).CombinedOutput(); err != nil {
		t.Fatalf("create archive: %v\n%s", err, out)
	}
	start := writeExecutableTestSource(t, dir, "start.c", `
#if __STDC_HOSTED__ != 1
#error expected hosted translation unless requested separately
#endif
int peer(void);
int _start(void) { return peer(); }
`)
	image := filepath.Join(dir, "image")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-nostdlib", "-o", image, "-cc", driver, "-L", dir, "-lpeer", start}, &stdout, &stderr); status != 0 {
		t.Fatalf("link returned %d, stdout %q, stderr %q", status, &stdout, &stderr)
	}
	if status := runFreestandingImage(t, image); status != 63 {
		t.Errorf("image returned %d, want 63", status)
	}
}
