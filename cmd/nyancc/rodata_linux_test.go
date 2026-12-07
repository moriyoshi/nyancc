//go:build linux

package main

import (
	"bytes"
	"debug/elf"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

const rodataSource = `
#include <string.h>
const int table[4] = {10, 20, 30, 40};
const int zero;
int mutable_value = 5;
const volatile int cv = 7;
struct holder { int a; volatile int b; };
const struct holder mixed = {1, 2};
const char *const names[] = {"alpha", "beta"};
const char *message = "hello";
static const char local_text[] = "local";
int run_read(void) {
    if (table[2] != 30 || zero != 0 || mutable_value != 5 || cv != 7 || mixed.a != 1) return 1;
    if (strcmp(names[1], "beta") || strcmp(message, "hello") || strcmp(local_text, "local")) return 2;
    if (message[1] != 'e' || sizeof("abc") != 4) return 3;
    return 0;
}
int main(int argc, char **argv) {
    const char *mode = argc > 1 ? argv[1] : "read";
    if (!strcmp(mode, "read")) return run_read();
    if (!strcmp(mode, "write-literal")) {
        char *volatile p = (char *)"hello";
        p[0] = 'j';
        return 10;
    }
    if (!strcmp(mode, "write-const")) {
        int *volatile p = (int *)table;
        p[1] = 99;
        return 11;
    }
    if (!strcmp(mode, "write-reloc-const")) {
        const char **volatile p = (const char **)names;
        p[0] = "x";
        return 12;
    }
    if (!strcmp(mode, "write-local")) {
        char *volatile p = (char *)local_text;
        p[0] = 'L';
        return 13;
    }
    if (!strcmp(mode, "write-volatile")) {
        *(volatile int *)&cv = 8;
        return *(volatile int *)&cv == 8 ? 0 : 20;
    }
    if (!strcmp(mode, "write-mixed")) {
        *(volatile int *)&mixed.b = 3;
        return mixed.b == 3 ? 0 : 21;
    }
    if (!strcmp(mode, "write-mutable")) {
        mutable_value = 6;
        message = "other";
        return mutable_value == 6 && !strcmp(message, "other") ? 0 : 22;
    }
    return 99;
}
`

func rodataDriver(t *testing.T) string {
	t.Helper()
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("requires a supported Linux target")
	}
	driver, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("system compiler driver unavailable")
	}
	skipForeignCompiler(t, driver)
	return driver
}

func exitOrSignal(t *testing.T, image string, args ...string) (status int, signal syscall.Signal) {
	t.Helper()
	out, err := exec.Command(image, args...).CombinedOutput()
	if err == nil {
		return 0, 0
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("run %s: %v, output %q", image, err, out)
	}
	if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return -1, ws.Signal()
	}
	return exit.ExitCode(), 0
}

// Read-only data faults on a write and stays readable, in hosted and
// freestanding executables alike; volatile and mutable objects stay writable.
func TestReadOnlyDataExecutable(t *testing.T) {
	driver := rodataDriver(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "rodata.c", rodataSource)
	image := filepath.Join(dir, "image")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-o", image, "-cc", driver, source}, &stdout, &stderr); status != 0 {
		t.Fatalf("compile returned %d, stderr %q", status, &stderr)
	}
	for _, tc := range []struct {
		mode   string
		status int
		fault  bool
	}{
		{"read", 0, false},
		{"write-literal", 0, true},
		{"write-const", 0, true},
		{"write-reloc-const", 0, true},
		{"write-local", 0, true},
		{"write-volatile", 0, false},
		{"write-mixed", 0, false},
		{"write-mutable", 0, false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			status, sig := exitOrSignal(t, image, tc.mode)
			if tc.fault {
				if sig != syscall.SIGSEGV {
					t.Errorf("status %d, signal %v; want SIGSEGV", status, sig)
				}
			} else if status != tc.status || sig != 0 {
				t.Errorf("status %d, signal %v; want exit %d", status, sig, tc.status)
			}
		})
	}
}

const rodataFreestandingSource = `
const int table[3] = {1, 2, 3};
const char *const names[] = {"ab", "cd"};
static char buffer[4] = "xyz";
int _start(int argc, char **argv) {
    if (table[1] != 2 || names[1][1] != 'd' || buffer[0] != 'x') return 1;
    buffer[0] = 'y';
    if (argc > 2) { char *volatile p = (char *)names[0]; p[0] = 'z'; return 2; }
    if (argc > 1) { int *volatile p = (int *)table; p[0] = 9; return 3; }
    return 40;
}
`

func TestReadOnlyDataFreestanding(t *testing.T) {
	driver := freestandingTestCompiler(t)
	dir := t.TempDir()
	source := writeExecutableTestSource(t, dir, "start.c", rodataFreestandingSource)
	image := filepath.Join(dir, "image")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, source}, &stdout, &stderr); status != 0 {
		t.Fatalf("compile returned %d, stderr %q", status, &stderr)
	}
	if status, sig := exitOrSignal(t, image); status != 40 || sig != 0 {
		t.Errorf("read: status %d signal %v", status, sig)
	}
	if _, sig := exitOrSignal(t, image, "x"); sig != syscall.SIGSEGV {
		t.Errorf("write to const: signal %v, want SIGSEGV", sig)
	}
	if _, sig := exitOrSignal(t, image, "x", "y"); sig != syscall.SIGSEGV {
		t.Errorf("write to literal: signal %v, want SIGSEGV", sig)
	}
}

// Section placement in the emitted object, for both architectures.
func TestReadOnlyDataSections(t *testing.T) {
	skipOnILP32Host(t)
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			dir := t.TempDir()
			source := writeExecutableTestSource(t, dir, "rodata.c", rodataSource)
			var object, stderr bytes.Buffer
			if status := run([]string{"-emit-object", "-target", arch, source}, &object, &stderr); status != 0 {
				t.Fatalf("emit returned %d, stderr %q", status, &stderr)
			}
			file, err := elf.NewFile(bytes.NewReader(object.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			symbols, err := file.Symbols()
			if err != nil {
				t.Fatal(err)
			}
			placement := map[string]string{}
			for _, s := range symbols {
				if int(s.Section) < len(file.Sections) && s.Section != elf.SHN_UNDEF {
					placement[s.Name] = file.Sections[s.Section].Name
				}
			}
			want := map[string]string{
				"table": ".rodata", "zero": ".rodata",
				"names": ".data.rel.ro", "message": ".data",
				"mutable_value": ".data", "cv": ".data", "mixed": ".data",
			}
			for name, section := range want {
				if placement[name] != section {
					t.Errorf("%s in %q, want %q", name, placement[name], section)
				}
			}
			ro := file.Section(".rodata")
			if ro == nil || ro.Type != elf.SHT_PROGBITS || ro.Flags != elf.SHF_ALLOC {
				t.Fatalf(".rodata section: %+v", ro)
			}
			data, _ := ro.Data()
			for _, text := range []string{"hello\x00", "alpha\x00", "beta\x00"} {
				if !bytes.Contains(data, []byte(text)) {
					t.Errorf(".rodata lacks %q", text)
				}
			}
			if n := bytes.Count(data, []byte("hello\x00")); n != 1 {
				t.Errorf("identical literals are stored %d times, want 1 (merged)", n)
			}
			if rd, _ := file.Section(".data").Data(); bytes.Contains(rd, []byte("hello")) {
				t.Error(".data holds a string literal")
			}
		})
	}
}
