package main

import (
	"bytes"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// cliDir makes a directory with a.c, b.c and inc/h.h, and makes it the
// working directory of the test.
func cliDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"a.c":     "#include <h.h>\nint f(void) { return VALUE + FOO; }\n",
		"b.c":     "int g(void) { return 2; }\n",
		"inc/h.h": "#define VALUE 40\n",
	}
	for name, text := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	return dir
}

func runCLI(t *testing.T, args ...string) (stdout, stderr string, status int) {
	t.Helper()
	var out, errOut bytes.Buffer
	status = run(args, &out, &errOut)
	return out.String(), errOut.String(), status
}

func isObject(t *testing.T, path string) {
	t.Helper()
	f, err := elf.Open(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	defer f.Close()
	if f.Type != elf.ET_REL {
		t.Fatalf("%s is %v, not a relocatable object", path, f.Type)
	}
}

func TestCLIGccStyleCompile(t *testing.T) {
	cliDir(t)
	_, stderr, status := runCLI(t, "-c", "-O2", "-Wall", "-Wextra", "-I", "inc", "-DFOO=1", "-std=c2x", "-fno-strict-aliasing", "a.c", "-o", "a.o")
	if status != 0 {
		t.Fatalf("status %d: %s", status, stderr)
	}
	isObject(t, "a.o")
	// Options after the input, joined forms, long forms.
	_, stderr, status = runCLI(t, "a.c", "-c", "-Iinc", "-D", "FOO=2", "-g", "-fPIC", "-pipe", "-march=native", "-m64", "-ooutput.o", "--std=gnu23", "-fdiagnostics-color=never")
	if status != 0 {
		t.Fatalf("status %d: %s", status, stderr)
	}
	isObject(t, "output.o")
	// A missing -I makes the include fail with a gcc-like exit status.
	if _, stderr, status = runCLI(t, "-c", "-DFOO=1", "a.c"); status != 1 || !strings.Contains(stderr, "h.h") {
		t.Fatalf("status %d: %s", status, stderr)
	}
}

func TestCLIDefaultObjectNames(t *testing.T) {
	cliDir(t)
	if _, stderr, status := runCLI(t, "-c", "-Iinc", "-DFOO=1", "a.c", "b.c"); status != 0 {
		t.Fatalf("status %d: %s", status, stderr)
	}
	isObject(t, "a.o")
	isObject(t, "b.o")
	if _, stderr, status := runCLI(t, "-c", "-o", "x.o", "a.c", "b.c"); status != 2 || !strings.Contains(stderr, "multiple files") {
		t.Fatalf("status %d: %s", status, stderr)
	}
	// A source in another directory writes into the working directory.
	os.Mkdir("sub", 0o755)
	os.WriteFile("sub/c.c", []byte("int h(void){return 1;}\n"), 0o644)
	if _, stderr, status := runCLI(t, "-c", "sub/c.c"); status != 0 {
		t.Fatalf("status %d: %s", status, stderr)
	}
	isObject(t, "c.o")
	// -o - writes the object to standard output.
	out, _, status := runCLI(t, "-c", "-o", "-", "b.c")
	if status != 0 || !strings.HasPrefix(out, "\x7fELF") {
		t.Fatalf("status %d, %d bytes", status, len(out))
	}
}

func TestCLIOldSpellings(t *testing.T) {
	skipOnILP32Host(t)
	cliDir(t)
	out, stderr, status := runCLI(t, "-emit-object", "-I", "inc", "-DFOO=1", "a.c", "b.c")
	if status != 0 || !strings.HasPrefix(out, "\x7fELF") {
		t.Fatalf("-emit-object: status %d: %s", status, stderr)
	}
	out, stderr, status = runCLI(t, "-emit-raw", "-target", "amd64", "b.c")
	if status != 0 || len(out) == 0 {
		t.Fatalf("-emit-raw: status %d: %s", status, stderr)
	}
	// -target accepts triples as well.
	a, _, s1 := runCLI(t, "-emit-object", "-target", "x86_64-linux-gnu", "b.c")
	b, _, s2 := runCLI(t, "-emit-object", "--target=amd64", "b.c")
	if s1 != 0 || s2 != 0 || a != b {
		t.Fatalf("triple and name differ: %d %d", s1, s2)
	}
	f, err := elf.NewFile(strings.NewReader(a))
	if err != nil || f.Machine != elf.EM_X86_64 {
		t.Fatalf("machine %v, %v", f, err)
	}
	if _, stderr, status = runCLI(t, "-emit-object", "-target", "nosuch", "b.c"); status != 1 {
		t.Fatalf("unknown arch: status %d: %s", status, stderr)
	}
}

func TestCLIFreestandingExecutable(t *testing.T) {
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("requires a Linux amd64 or arm64 linker")
	}
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("system compiler driver unavailable")
	}
	dir := cliDir(t)
	os.WriteFile("start.c", []byte("#if __STDC_HOSTED__\n#error hosted\n#endif\nint _start(void) { return 42; }\n"), 0o644)
	_, stderr, status := runCLI(t, "-ffreestanding", "-nostdlib", "-o", "a.out", "start.c")
	if status != 0 {
		t.Fatalf("status %d: %s", status, stderr)
	}
	err := exec.Command(filepath.Join(dir, "a.out")).Run()
	var exit *exec.ExitError
	if !asExit(err, &exit) || exit.ExitCode() != 42 {
		t.Fatalf("a.out: %v", err)
	}
	// gcc-style link options are passed through.
	if _, stderr, status = runCLI(t, "-ffreestanding", "-nostdlib", "-nostartfiles", "-static", "-Wl,--build-id=none", "-o", "b.out", "start.c"); status != 0 {
		t.Fatalf("status %d: %s", status, stderr)
	}
}

func asExit(err error, target **exec.ExitError) bool {
	e, ok := err.(*exec.ExitError)
	if ok {
		*target = e
	}
	return ok
}

func TestCLIPreprocessAndSyntaxOnly(t *testing.T) {
	cliDir(t)
	out, stderr, status := runCLI(t, "-E", "-Iinc", "-DFOO=1", "a.c")
	if status != 0 || !strings.Contains(out, "int f(void) { return 40 + 1") {
		t.Fatalf("-E: status %d: %q %s", status, out, stderr)
	}
	if _, _, status = runCLI(t, "-E", "-Iinc", "-DFOO=1", "-o", "a.i", "a.c"); status != 0 {
		t.Fatal(status)
	}
	if data, _ := os.ReadFile("a.i"); !strings.Contains(string(data), "return 40 + 1") {
		t.Fatalf("a.i: %q", data)
	}
	if _, stderr, status = runCLI(t, "-fsyntax-only", "-Iinc", "-DFOO=1", "a.c"); status != 0 {
		t.Fatalf("-fsyntax-only: %d %s", status, stderr)
	}
	if _, err := os.Stat("a.o"); err == nil {
		t.Fatal("-fsyntax-only wrote an object")
	}
	os.WriteFile("bad.c", []byte("int f( { \n"), 0o644)
	if _, stderr, status = runCLI(t, "-fsyntax-only", "bad.c"); status != 1 || !strings.Contains(stderr, "bad.c") {
		t.Fatalf("-fsyntax-only bad: %d %s", status, stderr)
	}
	if _, stderr, status = runCLI(t, "-E", "-nostdinc", "-Iinc", "-DFOO=1", "a.c"); status != 0 {
		t.Fatalf("-nostdinc: %d %s", status, stderr)
	}
	os.WriteFile("s.c", []byte("#include <stddef.h>\nsize_t n;\n"), 0o644)
	if _, stderr, status = runCLI(t, "-E", "-nostdinc", "s.c"); status != 1 || !strings.Contains(stderr, "stddef.h") {
		t.Fatalf("-nostdinc: %d %s", status, stderr)
	}
	if out, _, status = runCLI(t, "-E", "-include", "inc/h.h", "b.c"); status != 0 || !strings.Contains(out, "int g") {
		t.Fatalf("-include: %d %q", status, out)
	}
}

func TestCLIStdin(t *testing.T) {
	cliDir(t)
	saved := stdin
	defer func() { stdin = saved }()
	stdin = strings.NewReader("#define X 7\nint v = X;\n")
	out, stderr, status := runCLI(t, "-E", "-")
	if status != 0 || !strings.Contains(out, "int v = 7 ;") {
		t.Fatalf("status %d: %q %s", status, out, stderr)
	}
	stdin = strings.NewReader("int main(void) { return 0; }\n")
	if _, stderr, status = runCLI(t, "-c", "-o", "stdin.o", "-x", "c", "-"); status != 0 {
		t.Fatalf("status %d: %s", status, stderr)
	}
	isObject(t, "stdin.o")
}

func TestCLIDependencies(t *testing.T) {
	cliDir(t)
	out, stderr, status := runCLI(t, "-M", "-Iinc", "-DFOO=1", "a.c")
	if status != 0 || out != "a.o: \\\n a.c \\\n inc/h.h\n" {
		t.Fatalf("-M: status %d: %q %s", status, out, stderr)
	}
	// System headers (the embedded ones) are not files; -isystem ones are.
	out, _, _ = runCLI(t, "-M", "-isystem", "inc", "-DFOO=1", "a.c")
	if !strings.Contains(out, "inc/h.h") {
		t.Fatalf("-M -isystem: %q", out)
	}
	out, _, _ = runCLI(t, "-MM", "-isystem", "inc", "-DFOO=1", "a.c")
	if strings.Contains(out, "inc/h.h") {
		t.Fatalf("-MM -isystem: %q", out)
	}
	if _, stderr, status = runCLI(t, "-c", "-MD", "-MF", "deps.d", "-MT", "target.o", "-MP", "-Iinc", "-DFOO=1", "a.c", "-o", "a.o"); status != 0 {
		t.Fatalf("-MD: %d %s", status, stderr)
	}
	isObject(t, "a.o")
	data, _ := os.ReadFile("deps.d")
	if string(data) != "target.o: \\\n a.c \\\n inc/h.h\n\ninc/h.h:\n" {
		t.Fatalf("deps.d: %q", data)
	}
	if _, stderr, status = runCLI(t, "-c", "-MMD", "-Iinc", "-DFOO=1", "a.c"); status != 0 {
		t.Fatalf("-MMD: %d %s", status, stderr)
	}
	if data, _ := os.ReadFile("a.d"); !strings.HasPrefix(string(data), "a.o:") {
		t.Fatalf("a.d: %q", data)
	}
}

func TestCLIWarningPolicy(t *testing.T) {
	cliDir(t)
	os.WriteFile("w.c", []byte("#warning careful\nint x;\n"), 0o644)
	if _, stderr, status := runCLI(t, "-c", "w.c"); status != 0 || !strings.Contains(stderr, "#warning careful") {
		t.Fatalf("plain: %d %q", status, stderr)
	}
	os.Remove("w.o")
	if _, stderr, status := runCLI(t, "-c", "-Werror", "w.c"); status != 1 || !strings.Contains(stderr, "treated as errors") {
		t.Fatalf("-Werror: %d %q", status, stderr)
	}
	if _, err := os.Stat("w.o"); err == nil {
		t.Fatal("-Werror still wrote the object")
	}
	if _, stderr, status := runCLI(t, "-c", "-Werror", "-Wno-cpp", "w.c"); status != 0 || strings.Contains(stderr, "careful") {
		t.Fatalf("-Wno-cpp: %d %q", status, stderr)
	}
	if _, stderr, status := runCLI(t, "-c", "-w", "-Werror", "w.c"); status != 0 || strings.Contains(stderr, "careful") {
		t.Fatalf("-w: %d %q", status, stderr)
	}
	if _, stderr, status := runCLI(t, "-c", "-Werror=cpp", "-Wno-bogus", "-Wunknown", "w.c"); status != 1 || !strings.Contains(stderr, "[-Werror=cpp]") {
		t.Fatalf("-Werror=cpp: %d %q", status, stderr)
	}
	if _, stderr, status := runCLI(t, "-c", "-Werror", "-Wno-error=cpp", "w.c"); status != 0 {
		t.Fatalf("-Wno-error=cpp: %d %q", status, stderr)
	}
}

func TestCLIInfoAndErrors(t *testing.T) {
	cliDir(t)
	if out, _, status := runCLI(t, "--version"); status != 0 || !strings.HasPrefix(out, "nyancc ") {
		t.Fatalf("--version: %d %q", status, out)
	}
	if out, _, status := runCLI(t, "--help"); status != 0 || !strings.Contains(out, "Usage: nyancc") {
		t.Fatalf("--help: %d", status)
	}
	if out, _, status := runCLI(t, "-dumpmachine"); status != 0 || !strings.HasSuffix(out, "-linux-gnu\n") {
		t.Fatalf("-dumpmachine: %d %q", status, out)
	}
	if out, _, status := runCLI(t, "-target", "riscv64-linux-gnu", "-dumpmachine"); status != 0 || out != "riscv64-linux-gnu\n" {
		t.Fatalf("-dumpmachine riscv: %d %q", status, out)
	}
	_, stderr, status := runCLI(t, "-fno-such-thing", "-c", "b.c")
	if status != 1 || stderr != "nyancc: error: unrecognized command-line option '-fno-such-thing'\n" {
		t.Fatalf("unknown option: %d %q", status, stderr)
	}
	if _, stderr, status = runCLI(t, "-S", "b.c"); status != 1 || !strings.Contains(stderr, "assembly output") {
		t.Fatalf("-S: %d %q", status, stderr)
	}
	if _, stderr, status = runCLI(t, "-m32", "-c", "b.c"); status != 1 || !strings.Contains(stderr, "-m32") {
		t.Fatalf("-m32: %d %q", status, stderr)
	}
	if _, stderr, status = runCLI(t, "-std=c17", "-c", "b.c"); status != 1 || !strings.Contains(stderr, "only C23") {
		t.Fatalf("-std=c17: %d %q", status, stderr)
	}
	if _, stderr, status = runCLI(t, "-c", "missing.c"); status != 1 || !strings.Contains(stderr, "missing.c") {
		t.Fatalf("missing: %d %q", status, stderr)
	}
	if _, stderr, status = runCLI(t, "-c"); status != 2 || !strings.Contains(stderr, "no input files") {
		t.Fatalf("no input: %d %q", status, stderr)
	}
}

func TestCLIResponseFile(t *testing.T) {
	cliDir(t)
	os.WriteFile("args.rsp", []byte("-c -I 'inc' -DFOO=\"1\"\n-o 'out file.o' a.c\n"), 0o644)
	if _, stderr, status := runCLI(t, "@args.rsp"); status != 0 {
		t.Fatalf("status %d: %s", status, stderr)
	}
	isObject(t, "out file.o")
}

func TestCLILimits(t *testing.T) {
	cliDir(t)
	if _, stderr, status := runCLI(t, "-c", "-fmax-source-bytes=10", "-Iinc", "-DFOO=1", "a.c"); status != 1 || !strings.Contains(stderr, "larger than 10 bytes") {
		t.Fatalf("%d %q", status, stderr)
	}
}

// The JIT run mode keeps working with gcc-style options in any position.
func TestCLIRunModeWithGccOptions(t *testing.T) {
	source := writeSource(t, "#include <stdio.h>\nint main(int argc, char **argv) { printf(\"%d %d %s\\n\", X, argc, argv[argc - 1]); return 0; }\n")
	output, status := driver(t, "-O2", "-Wall", "-fno-strict-aliasing", "-std=c23", "-DX=3", source, "-pipe", "--", "a", "b")
	if status != 0 || output != "3 3 b\n" {
		t.Fatalf("status %d, output %q", status, output)
	}
	output, status = driver(t, "-Wl,-x", source)
	if status != 2 || !strings.Contains(output, "require -o") {
		t.Fatalf("status %d, output %q", status, output)
	}
}
