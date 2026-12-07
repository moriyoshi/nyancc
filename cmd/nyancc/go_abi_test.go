package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// [[nyancc::go_abi]] needs the Go runtime of the running process, so only the JIT
// carries it; every other output refuses it with a located reason.
func TestDriverRefusesGoABIOutsideTheJIT(t *testing.T) {
	skipOnILP32Host(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "abi.c")
	if err := os.WriteFile(source, []byte("int abs(int);\n\n[[nyancc::go_abi]] int twice(int x) { return 2 * abs(x); }\nint main(void) { return 0; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	raw := filepath.Join(dir, "raw.c")
	if err := os.WriteFile(raw, []byte("\n\n[[nyancc::go_abi]] int twice(int x) { return 2 * x; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"-o", []string{"-o", filepath.Join(dir, "a.out"), source}, []string{"ELF object"}},
		{"-emit-object", []string{"-emit-object", source}, []string{"ELF object"}},
		{"-emit-object -abi go", []string{"-emit-object", "-abi=go", source}, []string{"JIT programs"}},
		{"-emit-syso", []string{"-emit-syso", "pkg", filepath.Join(dir, "syso"), source}, []string{"pclntab"}},
		{"-emit-go-asm", []string{"-emit-go-asm", "pkg", source}, []string{"R4"}},
		{"-emit-go-decl", []string{"-emit-go-decl", "pkg", source}, []string{"R4"}},
		{"-emit-raw", []string{"-emit-raw", raw}, []string{"requires CompileProgram"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if status := run(tc.args, &stdout, &stderr); status != 1 {
				t.Fatalf("status %d, stdout %q, stderr %q", status, stdout.String(), stderr.String())
			}
			text := stderr.String()
			if !regexp.MustCompile(`(abi|raw)\.c:3:\d+: go_abi function "twice"`).MatchString(text) {
				t.Errorf("diagnostic has no position of the attribute: %s", text)
			}
			for _, word := range tc.want {
				if !strings.Contains(text, word) {
					t.Errorf("diagnostic lacks %q: %s", word, text)
				}
			}
			if stdout.Len() != 0 {
				t.Errorf("wrote output %q", stdout.Bytes())
			}
		})
	}
}

// A go_abi function that C code calls is a compile error in the JIT too.
func TestDriverGoABICalledFromMain(t *testing.T) {
	source := filepath.Join(t.TempDir(), "abi.c")
	if err := os.WriteFile(source, []byte("[[nyancc::go_abi]] int twice(int x) { return 2 * x; }\nint main(void) { return twice(2); }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if status := run([]string{source}, &stdout, &stderr); status != 1 || !strings.Contains(stderr.String(), `go_abi function "twice" is called from "main"`) {
		t.Fatalf("status %d, stderr %q", status, stderr.String())
	}
}

// A go_abi function that nothing in C calls does not get in the way of the
// program's own main (it exists for Go callers).
func TestDriverGoABIBesideMain(t *testing.T) {
	source := filepath.Join(t.TempDir(), "abi.c")
	if err := os.WriteFile(source, []byte("int abs(int);\n[[nyancc::go_abi]] int twice(int x) { return 2 * abs(x); }\nint main(void) { return 37; }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestDriverProcess$", "--", source)
	cmd.Env = append(os.Environ(), "NYANCC_DRIVER_CHILD=1")
	output, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 37 {
		t.Fatalf("output %q, error %v; want exit 37", output, err)
	}
}

// <nyancc/go.h> is the Go runtime of a JIT program: every other output
// refuses it with the reason, and the driver's own JIT run (whose main is a C
// function) names the call it cannot make.
func TestDriverGoHeaderOutsideAGoABIFunction(t *testing.T) {
	skipOnILP32Host(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "go.c")
	if err := os.WriteFile(source, []byte("#include <nyancc/go.h>\nint main(void) { go_chan c = go_chan_make(4, 1); return (int)go_chan_len(c); }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"-o", []string{"-o", filepath.Join(dir, "a.out"), source}, []string{"<nyancc/go.h> is available only in JIT programs", "ELF object"}},
		{"-emit-object", []string{"-emit-object", source}, []string{"<nyancc/go.h> is available only in JIT programs"}},
		{"-emit-syso", []string{"-emit-syso", "pkg", filepath.Join(dir, "syso"), source}, []string{"<nyancc/go.h> is available only in JIT programs", ".syso"}},
		{"-emit-go-asm", []string{"-emit-go-asm", "pkg", source}, []string{"<nyancc/go.h> is available only in JIT programs", "Go assembly"}},
		{"run", []string{source}, []string{"go_chan_make (<nyancc/go.h>)", `"main"`, "not a go_abi function"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "-emit-go-asm" && runtime.GOARCH == "386" {
				t.Skip("Go assembly is not generated in a 386 process, which refuses it before it reaches the header")
			}
			var stdout, stderr bytes.Buffer
			if status := run(tc.args, &stdout, &stderr); status != 1 {
				t.Fatalf("status %d, stdout %q, stderr %q", status, stdout.String(), stderr.String())
			}
			for _, word := range tc.want {
				if !strings.Contains(stderr.String(), word) {
					t.Errorf("diagnostic lacks %q: %s", word, stderr.String())
				}
			}
			if stdout.Len() != 0 {
				t.Errorf("wrote output %q", stdout.Bytes())
			}
		})
	}
}
