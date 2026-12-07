package main

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/moriyoshi/bao/linuxelf"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/nyanjit/nyancc"
)

func TestParseArgs(t *testing.T) {
	o, err := parseArgs([]string{"first.c", "-Iheaders", "-I", "other", "-abi", "go", "second.c", "--", "-x", "value"})
	if err != nil {
		t.Fatal(err)
	}
	if o.cfg.ABI.Flavor() != abi.Go || !reflect.DeepEqual(o.cfg.IncludeDirs, []string{"headers", "other"}) || !reflect.DeepEqual(o.sources, []string{"first.c", "second.c"}) || !reflect.DeepEqual(o.inv.ProgramArgs, []string{"-x", "value"}) {
		t.Fatalf("unexpected options: %+v", o)
	}
	for _, args := range [][]string{nil, {"-abi", "other"}, {"-I"}, {"-unknown"}} {
		if _, err := parseArgs(args); err == nil {
			t.Errorf("parseArgs(%q) succeeded", args)
		}
	}
	if o, err := parseArgs([]string{"--help"}); err != nil || o.inv.Info != nyancc.InfoHelp {
		t.Fatalf("help: %v %+v", err, o.inv)
	}
}

// The hosted entry exits the process, so exercise it in a child process.
func TestDriverProcess(t *testing.T) {
	if os.Getenv("NYANCC_DRIVER_CHILD") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			os.Exit(run(os.Args[i+1:], os.Stdout, os.Stderr))
		}
	}
	os.Exit(2)
}

func TestHostedDriver(t *testing.T) {
	dir := t.TempDir()
	write := func(name, contents string) string {
		t.Helper()
		filename := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		return filename
	}
	first := write("src/main.c", `#include "local.h"
#include <string.h>
#include <stdio.h>
int helper(void);
int main(int argc, char **argv) {
  if (argc != 2 || strcmp(argv[1], "hello") || helper() != VALUE) return 4;
  puts("driver works");
  return 37;
}
`)
	write("src/local.h", "#include <nested/value.h>\n")
	write("inc/nested/value.h", "#define VALUE 42\n")
	second := write("src/helper.c", "int helper(void) { return 42; }\n")
	for _, flavor := range []string{"c", "go"} {
		t.Run(flavor, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestDriverProcess$", "--", "-abi", flavor, "-I", filepath.Join(dir, "inc"), first, second, "--", "hello")
			cmd.Env = append(os.Environ(), "NYANCC_DRIVER_CHILD=1")
			output, err := cmd.CombinedOutput()
			var exitErr *exec.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 37 || !strings.Contains(string(output), "driver works") {
				t.Fatalf("output %q, error %v; want output and exit 37", output, err)
			}
		})
	}
}

func TestFreestandingDriver(t *testing.T) {
	if runtime.GOOS != "linux" || (runtime.GOARCH != "arm64" && runtime.GOARCH != "amd64") {
		t.Skip("requires Linux arm64 or amd64")
	}
	dir := t.TempDir()
	peer := filepath.Join(dir, "peer.c")
	if err := os.WriteFile(peer, []byte("thread_local int saved = 29;\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, source, diagnostic string
		status                   int
	}{
		{"arguments", `#include <string.h>
#if __STDC_HOSTED__
#error expected freestanding translation
#endif
extern thread_local int saved;
int _start(int argc, char **argv) {
    if (argc != 2 || argv[2] || strcmp(argv[1], "hello")) return 2;
    size_t length = strlen(argv[0]);
    if (length < 8 || strcmp(argv[0] + length - 8, "/start.c")) return 3;
    argv[1][0] = 'H';
    return argv[1][0] == 'H' && saved == 29 ? 37 : 4;
}
int main(void) { return 5; }
`, "", 37},
		{"void", "void _start(void) {}\n", "", 0},
		{"invalid", "long _start(void) { return 42; }\n", "freestanding _start must take", 1},
		{"main compatibility", "int main(void) { return 23; }\n", "", 23},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := filepath.Join(t.TempDir(), "start.c")
			if err := os.WriteFile(source, []byte(tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			for _, flavor := range []string{"c", "go"} {
				t.Run(flavor, func(t *testing.T) {
					cmd := exec.Command(os.Args[0], "-test.run=^TestDriverProcess$", "--",
						"-ffreestanding", "-abi", flavor, source, peer, "--", "hello")
					cmd.Env = append(os.Environ(), "NYANCC_DRIVER_CHILD=1")
					output, err := cmd.CombinedOutput()
					status := 0
					if err != nil {
						var exitErr *exec.ExitError
						if !errors.As(err, &exitErr) {
							t.Fatalf("run driver: %v", err)
						}
						status = exitErr.ExitCode()
					}
					if status != tc.status || tc.diagnostic == "" && len(output) != 0 || !strings.Contains(string(output), tc.diagnostic) {
						t.Fatalf("exit %d, output %q, want exit %d and diagnostic %q", status, output, tc.status, tc.diagnostic)
					}
				})
			}
		})
	}
}

func TestRawDriver(t *testing.T) {
	if runtime.GOOS != "linux" || (runtime.GOARCH != "arm64" && runtime.GOARCH != "amd64") {
		t.Skip("requires Linux arm64 or amd64")
	}
	source := filepath.Join(t.TempDir(), "compute.c")
	if err := os.WriteFile(source, []byte(`#if __STDC_HOSTED__
#error expected freestanding translation
#endif
long compute(long x, long y) { return x * 10 + y; }
`), 0600); err != nil {
		t.Fatal(err)
	}
	long := abi.Word{Kind: abi.WordSigned, Bits: 64}
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"c", abi.C}, {"go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if status := run([]string{"-emit-raw", "-abi", tc.name, source}, &stdout, &stderr); status != 0 || stderr.Len() != 0 {
				t.Fatalf("exit %d, stderr %s", status, &stderr)
			}
			code, err := execution.NewCode(stdout.Bytes(), execution.CodeOptions{ABI: tc.flavor, Signature: abi.Signature{Params: []abi.Word{long, long}, Results: []abi.Word{long}}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer code.Close()
			if answer, err := code.Call(4, 2); err != nil || answer != 42 {
				t.Fatalf("call returned %d, %v", answer, err)
			}

			stdout.Reset()
			if status := run([]string{"-emit-raw", "-target=arm64", "-abi=" + tc.name, source}, &stdout, &stderr); status != 0 || stderr.Len() != 0 {
				t.Fatalf("arm64 target exited %d, stderr %s", status, &stderr)
			}
			machineCode := stdout.Bytes()
			if len(machineCode) < 4 || len(machineCode)%4 != 0 || binary.LittleEndian.Uint32(machineCode[len(machineCode)-4:]) != 0xd65f03c0 {
				t.Fatalf("expected arm64 instructions ending in RET, got %x", machineCode)
			}
		})
	}
}

func TestRawDriverRejectsUnsupportedInputs(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "multiple.c")
	if err := os.WriteFile(source, []byte("int a(void) { return 1; } int b(void) { return a(); }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	stack := filepath.Join(dir, "stack.c")
	if err := os.WriteFile(stack, []byte(`long f(long n) {
  volatile long a[2] = { n, 1 };
  return a[(unsigned long)n % 2];
}
`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"-emit-raw", source}, 1},
		{[]string{"-emit-raw", "-target=arm64", stack}, 1},
		{[]string{"-emit-raw", source, source}, 2},
		{[]string{"-emit-raw", source, "--", "arg"}, 2},
		{[]string{"-target", "arm64", source}, 2},
	} {
		var stdout, stderr bytes.Buffer
		if status := run(tc.args, &stdout, &stderr); status != tc.want || stdout.Len() != 0 || stderr.Len() == 0 {
			t.Errorf("run(%q) returned %d, stdout %x, stderr %q", tc.args, status, stdout.Bytes(), stderr.String())
		}
	}
}
func TestObjectDriver(t *testing.T) {
	skipOnILP32Host(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "object.c")
	peer := filepath.Join(dir, "peer.c")
	if err := os.WriteFile(filepath.Join(dir, "value.h"), []byte("#define VALUE 42\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte(`#include <value.h>
#if !__STDC_HOSTED__
#error expected hosted translation
#endif
int object_function(void) { return VALUE; }
`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(peer, []byte("int peer_function(void) { return 7; }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []struct {
		name    string
		machine elf.Machine
	}{{"amd64", elf.EM_X86_64}, {"arm64", elf.EM_AARCH64}} {
		for _, flavor := range []string{"c", "go"} {
			t.Run(target.name+"/"+flavor, func(t *testing.T) {
				var stdout, stderr bytes.Buffer
				args := []string{"-emit-object", "-target=" + target.name, "-abi", flavor, "-I", dir, source, peer}
				if status := run(args, &stdout, &stderr); status != 0 || stderr.Len() != 0 {
					t.Fatalf("exit %d, stderr %s", status, &stderr)
				}
				object, err := elf.NewFile(bytes.NewReader(stdout.Bytes()))
				if err != nil {
					t.Fatal(err)
				}
				defer object.Close()
				if object.Type != elf.ET_REL || object.Machine != target.machine || object.Class != elf.ELFCLASS64 {
					t.Fatalf("unexpected ELF header: %+v", object.FileHeader)
				}
				syms, err := object.Symbols()
				if err != nil {
					t.Fatal(err)
				}
				found := make(map[string]bool)
				for _, sym := range syms {
					if elf.ST_TYPE(sym.Info) == elf.STT_FUNC && sym.Section != elf.SHN_UNDEF {
						found[sym.Name] = true
					}
				}
				if !found["object_function"] || !found["peer_function"] {
					t.Fatalf("missing defined function symbols: %+v", syms)
				}
			})
		}
	}
}

func TestFreestandingObjectDriver(t *testing.T) {
	skipOnILP32Host(t)
	source := filepath.Join(t.TempDir(), "vla.c")
	if err := os.WriteFile(source, []byte(`#if __STDC_HOSTED__ != 0
#error expected freestanding translation
#endif
int vla(int n) { int a[n]; a[n-1] = 42; return a[n-1]; }
`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"amd64", "arm64"} {
		t.Run(target, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if status := run([]string{"-emit-object", "-ffreestanding", "-target=" + target, source}, &stdout, &stderr); status != 0 || stderr.Len() != 0 {
				t.Fatalf("exit %d, stderr %s", status, &stderr)
			}
			object, err := elf.NewFile(bytes.NewReader(stdout.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			defer object.Close()
			syms, err := object.Symbols()
			if err != nil {
				t.Fatal(err)
			}
			for _, sym := range syms {
				if sym.Section == elf.SHN_UNDEF && sym.Name != "" {
					t.Errorf("undefined symbol %q in freestanding object", sym.Name)
				}
			}
		})
	}
}

func TestObjectDriverRejectsInvalidOptions(t *testing.T) {
	for _, args := range [][]string{
		{"-emit-object"},
		{"-emit-object", "a.c", "--", "arg"},
		{"-emit-object", "-emit-raw", "a.c"},
		{"-emit-object", "-target", "a.c"},
		{"-emit-object", "-abi=invalid", "a.c"},
		{"-go-system-stack", "a.c"},
		{"-go-system-stack", "-abi=go", "a.c"},
		{"-go-system-stack", "-emit-raw", "-abi=go", "a.c"},
		{"-go-system-stack", "-emit-object", "a.c"},
		{"-go-system-stack", "-emit-object", "-abi=c", "a.c"},
		{"-go-system-stack", "-emit-go-asm", "pkg", "-abi=go", "a.c"},
	} {
		var stdout, stderr bytes.Buffer
		if status := run(args, &stdout, &stderr); status != 2 || stdout.Len() != 0 || stderr.Len() == 0 {
			t.Errorf("run(%q) returned %d, stdout %x, stderr %q", args, status, stdout.Bytes(), stderr.String())
		}
	}
}

func TestGoSystemStackObjectDriver(t *testing.T) {
	skipOnILP32Host(t)
	dir := t.TempDir()
	entry := filepath.Join(dir, "entry.c")
	worker := filepath.Join(dir, "worker.c")
	if err := os.WriteFile(entry, []byte("long worker(long); long entry(long x) { return worker(x) + 1; }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(worker, []byte("long worker(long x) { return x * 2; }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []struct {
		arch    string
		machine elf.Machine
	}{{"amd64", elf.EM_X86_64}, {"arm64", elf.EM_AARCH64}} {
		t.Run(target.arch, func(t *testing.T) {
			args := []string{"-emit-object", "-abi=go", "-target=" + target.arch, entry, worker}
			var stdout, stderr bytes.Buffer
			if status := run(args, &stdout, &stderr); status != 1 || stdout.Len() != 0 {
				t.Fatalf("default Go object should reject calls: exit %d, stderr %s", status, &stderr)
			}
			stdout.Reset()
			stderr.Reset()
			args = append([]string{"-go-system-stack"}, args...)
			if status := run(args, &stdout, &stderr); status != 0 || stderr.Len() != 0 {
				t.Fatalf("exit %d, stderr %s", status, &stderr)
			}
			object, err := elf.NewFile(bytes.NewReader(stdout.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			defer object.Close()
			if object.Type != elf.ET_REL || object.Machine != target.machine {
				t.Fatalf("unexpected ELF header: %+v", object.FileHeader)
			}
			syms, err := object.Symbols()
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, sym := range syms {
				if sym.Name == "entry" && elf.ST_TYPE(sym.Info) == elf.STT_FUNC && sym.Section != elf.SHN_UNDEF {
					found = true
				}
			}
			if !found {
				t.Fatalf("missing entry function: %+v", syms)
			}
		})
	}
}

func TestMarkedGoDriver(t *testing.T) {
	skipOnILP32Host(t)
	source := filepath.Join(t.TempDir(), "entry.c")
	if err := os.WriteFile(source, []byte(`extern "Go" int Entry(int n) { return n + 1; }
int Unmarked(int n) { return n - 1; }
`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ flag, expected string }{
		{"-emit-go-decl", "package generated\n\nfunc Entry("},
		{"-emit-go-asm", "TEXT ·Entry(SB)"},
	} {
		var stdout, stderr bytes.Buffer
		if status := run([]string{tc.flag, "generated", "-target=amd64", source}, &stdout, &stderr); status != 0 || stderr.Len() != 0 {
			t.Fatalf("%s exited %d, stderr %q", tc.flag, status, stderr.String())
		}
		if !strings.Contains(stdout.String(), tc.expected) || strings.Contains(stdout.String(), "Unmarked") {
			t.Errorf("%s produced %q", tc.flag, stdout.String())
		}
	}
	if _, err := parseArgs([]string{"-emit-go-asm", "generated", "-emit-object", source}); err == nil {
		t.Fatal("conflicting output modes accepted")
	}
}

func TestSysoDriverRejectsInvalidOptions(t *testing.T) {
	for _, args := range [][]string{
		{"-emit-syso", "native"},
		{"-emit-syso", "native", "out", "-abi=go", "a.c"},
		{"-emit-syso", "native", "out", "a.c", "--", "arg"},
		{"-emit-syso", "native", "out", "-emit-object", "a.c"},
	} {
		var stdout, stderr bytes.Buffer
		if status := run(args, &stdout, &stderr); status != 2 || stdout.Len() != 0 || stderr.Len() == 0 {
			t.Errorf("run(%q) returned %d, stdout %q, stderr %q", args, status, &stdout, &stderr)
		}
	}
}

func TestSysoDriverLinksGoPackage(t *testing.T) {
	if runtime.GOOS != "linux" || (runtime.GOARCH != "arm64" && runtime.GOARCH != "amd64") {
		t.Skip("requires Linux arm64 or amd64")
	}
	sysroot := os.Getenv("QEMU_LD_PREFIX")
	args := []string{"-target", runtime.GOARCH}
	if sysroot == "" {
		sysroot = "/"
	} else {
		args = append(args, "-sysroot", sysroot)
	}
	if err := linuxelf.ValidateSysrootTarget(sysroot, runtime.GOARCH); err != nil {
		t.Skipf("Bao target sysroot unavailable: %v", err)
	}
	sums, err := os.ReadFile("../../go.sum")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "src"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{
		"src/api.c":  "extern \"Go\" long add(long x);\n",
		"src/impl.c": "static long counter = 40; long add(long x) { return ++counter + x; }\n",
		"go.mod":     "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
		"go.sum":     string(sums),
		"main.go": `package main
import "fixture/native"
func main() { if native.Add(1) != 42 || native.Add(1) != 43 { panic("native state") } }
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	native := filepath.Join(dir, "native")
	args = append(args, "-emit-syso", "native", native+string(os.PathSeparator), filepath.Join(dir, "src", "api.c"), filepath.Join(dir, "src", "impl.c"))
	var stdout, stderr bytes.Buffer
	if status := run(args, &stdout, &stderr); status != 0 || stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("nyancc exited %d, stdout %q, stderr %q", status, &stdout, &stderr)
	}
	files, err := filepath.Glob(filepath.Join(native, "*.syso"))
	if err != nil || len(files) == 0 {
		t.Fatalf("Bao output contains no .syso files: %v", err)
	}
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "run", "-mod=mod", ".")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+runtime.GOARCH)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run generated Bao package: %v\n%s", err, output)
	}
}

func TestIncludeRoots(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "header.h"), []byte("contents"), 0600); err != nil {
		t.Fatal(err)
	}
	roots := includeFS{"include0": os.DirFS(dir)}
	data, err := fs.ReadFile(roots, "include0/header.h")
	if err != nil || string(data) != "contents" {
		t.Fatalf("read: %q, %v", data, err)
	}
	for _, name := range []string{"header.h", "unknown/header.h", "include0/../header.h"} {
		if _, err := fs.ReadFile(roots, name); err == nil {
			t.Errorf("unexpected access to %q", name)
		}
	}
}

func TestMarkedGoDriverMultipleSources(t *testing.T) {
	if runtime.GOOS != "linux" || (runtime.GOARCH != "arm64" && runtime.GOARCH != "amd64") {
		t.Skip("requires Linux arm64 or amd64")
	}
	dir := t.TempDir()
	write := func(name, contents string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	first := write("one/entry.c", "#include \"value.h\"\nlong helper(long); extern \"Go\" long Entry(long x) { return helper(x) + VALUE; }\n")
	write("one/value.h", "#define VALUE 2\n")
	second := write("two/helper.c", "#include \"value.h\"\nlong helper(long x) { return x + VALUE; }\n")
	write("two/value.h", "#define VALUE 3\n")
	for _, flag := range []string{"-emit-go-decl", "-emit-go-asm"} {
		parsed, err := parseArgs([]string{flag, "main", first, second})
		if err != nil || !reflect.DeepEqual(parsed.sources, []string{first, second}) {
			t.Fatalf("parse %s: %+v, %v", flag, parsed, err)
		}
		if _, err := parseArgs([]string{flag, "main", first, second, "--", "argument"}); err == nil {
			t.Fatalf("%s accepted program arguments", flag)
		}
		var stdout, stderr bytes.Buffer
		if status := run([]string{flag, "main", first, second}, &stdout, &stderr); status != 0 || stderr.Len() != 0 {
			t.Fatalf("%s exited %d: %s", flag, status, &stderr)
		}
		name := "generated.go"
		if flag == "-emit-go-asm" {
			name = "generated.s"
		}
		write(name, stdout.String())
	}
	write("go.mod", "module fixture\n\ngo 1.26.0\n")
	write("main.go", "package main\nfunc main() { if Entry(37) != 42 { panic(\"wrong result\") } }\n")
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "run", ".")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated Go program: %v\n%s", err, output)
	}
}

func TestEmitGoLayout(t *testing.T) {
	skipOnILP32Host(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "s.c")
	header := filepath.Join(dir, "layout.h")
	if err := os.WriteFile(source, []byte("struct pt { int x; long y; };\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	args := []string{"-emit-go-layout", "pkg", "-layout", "Pt=struct pt", "-layout-c", header, "-target=amd64", source}
	if status := run(args, &stdout, &stderr); status != 0 || stderr.Len() != 0 {
		t.Fatalf("status %d: %s", status, stderr.String())
	}
	for _, want := range []string{"package pkg", "//go:build linux && amd64", "unsafe.Sizeof(Pt{})", "unsafe.Offsetof(Pt{}.Y)"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("Go output lacks %q:\n%s", want, stdout.String())
		}
	}
	c, err := os.ReadFile(header)
	if err != nil || !strings.Contains(string(c), "_Static_assert(offsetof(struct pt, y) == 8,") {
		t.Fatalf("C skeleton %v:\n%s", err, c)
	}
	stderr.Reset()
	if status := run([]string{"-emit-go-layout", "pkg", source}, &stdout, &stderr); status == 0 || !strings.Contains(stderr.String(), "-layout") {
		t.Fatalf("missing -layout accepted: %d %s", status, stderr.String())
	}
}
