//go:build linux

package main

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

// The 386 tests run programs that nyancc generated for -target 386. They need
// a 32-bit toolchain, which scripts/i386-sysroot.sh installs without root
// under ~/.cache/nyancc-i386 (NYANCC_I386_DIR names another directory): cc32
// is gcc -m32 -nostdlib, which links the executables and is the oracle that
// compiles the same programs, ld32, objdump32 and readelf32 are the binutils,
// and qemu-i386 runs the results. On a 386 or amd64 host with a multilib gcc
// the host tools are used instead. Without a toolchain the tests skip.
type i386Env struct {
	cc, ld, objdump, readelf string
	args                     []string // flags that make cc a freestanding -m32 oracle
	qemu                     string
	include                  string // gcc's own headers, for the freestanding oracle
	native                   bool   // the host's multilib gcc: its system headers are 32-bit capable
}

func i386Tools(t *testing.T) *i386Env {
	t.Helper()
	dir := os.Getenv("NYANCC_I386_DIR")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".cache", "nyancc-i386")
	}
	bin := filepath.Join(dir, "ccbin")
	env := &i386Env{}
	if _, err := os.Stat(filepath.Join(bin, "cc32")); err == nil {
		env.cc = filepath.Join(bin, "cc32")
		env.ld = filepath.Join(bin, "ld32")
		env.objdump = filepath.Join(bin, "objdump32")
		env.readelf = filepath.Join(bin, "readelf32")
	} else if runtime.GOARCH == "amd64" || runtime.GOARCH == "386" {
		cc, err := exec.LookPath("cc")
		if err != nil {
			t.Skip("no 32-bit toolchain (scripts/i386-sysroot.sh)")
		}
		probe := filepath.Join(t.TempDir(), "probe.c")
		os.WriteFile(probe, []byte("int f(void) { return 0; }\n"), 0o600)
		if err := exec.Command(cc, "-m32", "-ffreestanding", "-c", "-o", probe+".o", probe).Run(); err != nil {
			t.Skip("the host compiler cannot produce 32-bit code (scripts/i386-sysroot.sh)")
		}
		env.cc = cc
		env.args = []string{"-m32", "-nostdlib", "-fno-stack-protector", "-fcf-protection=none"}
		env.ld, env.objdump, env.readelf = "ld", "objdump", "readelf"
		env.native = true
	} else {
		t.Skip("no 32-bit toolchain (scripts/i386-sysroot.sh)")
	}
	if q, err := exec.LookPath("qemu-i386"); err == nil {
		env.qemu = q
	} else if runtime.GOARCH != "amd64" && runtime.GOARCH != "386" {
		t.Skip("qemu-i386 unavailable")
	}
	out, err := env.output(nil, env.cc, append(append([]string(nil), env.args...), "-print-file-name=include")...)
	if err != nil {
		t.Skipf("cannot locate gcc's headers: %v", err)
	}
	env.include = strings.TrimSpace(out)
	return env
}

func (e *i386Env) output(t *testing.T, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil {
		err = errors.New(err.Error() + ": " + stderr.String())
	}
	return stdout.String(), err
}

// gccFlags compile as the oracle: gcc -m32 for freestanding code with SSE2
// arithmetic (nyancc's float model: docs/IMPLEMENTATION_DEFINED.md, 386).
func (e *i386Env) gccFlags() []string {
	flags := append([]string(nil), e.args...)
	flags = append(flags, "-O0", "-msse2", "-mfpmath=sse", "-ffreestanding", "-fno-pic")
	if e.native {
		// A multilib gcc finds gcc's own headers and the system's (limits.h
		// chains to the latter); -nostdinc would leave it nothing to search.
		return flags
	}
	// The cross wrappers run on another architecture: the host's /usr/include
	// must not leak in, so give gcc's headers and the i386 sysroot's.
	flags = append(flags, "-nostdinc", "-isystem", e.include)
	// The headers of the i386 sysroot, when there is one, supply limits.h.
	if home, err := os.UserHomeDir(); err == nil {
		sysroot := filepath.Join(home, ".cache", "nyancc-i386", "sysroot", "usr", "i686-linux-gnu", "include")
		if _, err := os.Stat(sysroot); err == nil {
			flags = append(flags, "-isystem", sysroot)
		}
	}
	return flags
}

// execute runs a 386 image, natively when the kernel does, else under qemu.
func (e *i386Env) execute(t *testing.T, image string, args ...string) (stdout []byte, status int) {
	t.Helper()
	var out bytes.Buffer
	cmd := exec.Command(image, args...)
	cmd.Stdout = &out
	err := cmd.Run()
	if err != nil && (errors.Is(err, syscall.ENOEXEC) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.ENOENT)) && e.qemu != "" {
		out.Reset()
		cmd = exec.Command(e.qemu, append([]string{image}, args...)...)
		cmd.Stdout = &out
		err = cmd.Run()
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return out.Bytes(), 0
	case errors.As(err, &exit):
		return out.Bytes(), exit.ExitCode()
	}
	t.Fatalf("execute %s: %v", image, err)
	return nil, 0
}

// nyanccBuild builds a freestanding executable with the nyancc driver.
func (e *i386Env) nyanccBuild(t *testing.T, image string, sources ...string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	args := append([]string{"-ffreestanding", "-nostdlib", "-target", "386", "-cc", e.cc, "-o", image}, sources...)
	if status := run(args, &stdout, &stderr); status != 0 {
		t.Fatalf("nyancc %v returned %d: %s%s", args, status, &stdout, &stderr)
	}
}

func (e *i386Env) nyanccObject(t *testing.T, object string, source string, extra ...string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	args := append(append([]string{"-c", "-ffreestanding", "-target", "386", "-o", object}, extra...), source)
	if status := run(args, &stdout, &stderr); status != 0 {
		t.Fatalf("nyancc %v returned %d: %s%s", args, status, &stdout, &stderr)
	}
}

func (e *i386Env) gccObject(t *testing.T, object string, source string, extra ...string) {
	t.Helper()
	args := append(append(e.gccFlags(), extra...), "-c", "-o", object, source)
	if _, err := e.output(t, e.cc, args...); err != nil {
		t.Fatalf("gcc -m32 %s: %v", source, err)
	}
}

func (e *i386Env) link(t *testing.T, image string, objects ...string) {
	t.Helper()
	args := append(append([]string(nil), e.args...), "-static", "-no-pie", "-o", image)
	args = append(args, objects...)
	args = append(args, "-lgcc")
	if _, err := e.output(t, e.cc, args...); err != nil {
		t.Fatalf("link: %v", err)
	}
}

const i386Dir = "../../testdata/i386"

// The differential programs print values with put() and nothing else: the
// nyancc build and the gcc -m32 build of the same source must print the same
// bytes and exit with the same status.
func TestI386Differential(t *testing.T) {
	env := i386Tools(t)
	for _, name := range []string{"ints", "longlong", "floats", "structs", "varargs", "pointers", "library", "headers", "checked", "misc", "longdouble"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(i386Dir, name+".c")
			nc := filepath.Join(dir, "nc")
			env.nyanccBuild(t, nc, source, filepath.Join(i386Dir, "start.c"))
			var objects []string
			for _, unit := range []string{name + ".c", "sys.c", "refstring.c"} {
				object := filepath.Join(dir, unit+".o")
				env.gccObject(t, object, filepath.Join(i386Dir, unit))
				objects = append(objects, object)
			}
			gcc := filepath.Join(dir, "gcc")
			env.link(t, gcc, objects...)
			wantOut, wantStatus := env.execute(t, gcc)
			gotOut, gotStatus := env.execute(t, nc)
			if len(wantOut) == 0 {
				t.Fatal("the oracle printed nothing")
			}
			if !bytes.Equal(gotOut, wantOut) {
				gl, wl := strings.Split(string(gotOut), "\n"), strings.Split(string(wantOut), "\n")
				for i := 0; i < len(gl) && i < len(wl); i++ {
					if gl[i] != wl[i] {
						t.Fatalf("output differs at line %d: nyancc %q, gcc %q (%d and %d lines)", i+1, gl[i], wl[i], len(gl), len(wl))
					}
				}
				t.Fatalf("output differs in length: nyancc %d lines, gcc %d lines", len(gl), len(wl))
			}
			if gotStatus != wantStatus {
				t.Errorf("exit status %d, gcc %d", gotStatus, wantStatus)
			}
		})
	}
}

// Every combination of nyancc and gcc objects for the three units of the
// cross-ABI program must link and print what the all-gcc build prints: the
// callee-pop of a hidden result pointer, stack varargs, 64-bit values, double
// results in st(0), narrow arguments and structures by value cross the
// boundary in both directions.
func TestI386CrossABI(t *testing.T) {
	env := i386Tools(t)
	dir := t.TempDir()
	objects := map[string]string{}
	for _, unit := range []string{"m", "a", "b"} {
		source := filepath.Join(i386Dir, "abi_"+unit+".c")
		env.nyanccObject(t, filepath.Join(dir, unit+".n.o"), source)
		// The gcc caller addresses its frame by the stack pointer (-O1 omits
		// the frame pointer), so a callee that leaves a word of the call on
		// the stack or removes one too many shows up at once.
		env.gccObject(t, filepath.Join(dir, unit+".g.o"), source, "-O1")
		objects[unit+"n"], objects[unit+"g"] = filepath.Join(dir, unit+".n.o"), filepath.Join(dir, unit+".g.o")
	}
	var support []string
	for _, unit := range []string{"sys.c", "refstring.c"} {
		object := filepath.Join(dir, unit+".o")
		env.gccObject(t, object, filepath.Join(i386Dir, unit))
		support = append(support, object)
	}
	var want []byte
	for _, combo := range []string{"ggg", "nnn", "ngg", "gng", "ggn", "nng", "ngn", "gnn"} {
		image := filepath.Join(dir, combo)
		env.link(t, image, append([]string{objects["m"+combo[0:1]], objects["a"+combo[1:2]], objects["b"+combo[2:3]]}, support...)...)
		out, status := env.execute(t, image)
		if status != 0 || len(out) == 0 {
			t.Fatalf("%s: status %d, %d bytes of output", combo, status, len(out))
		}
		if combo == "ggg" {
			want = out
			continue
		}
		if !bytes.Equal(out, want) {
			t.Errorf("%s: output differs from the all-gcc build", combo)
		}
	}
}

func TestI386Arguments(t *testing.T) {
	env := i386Tools(t)
	for _, tc := range []struct {
		name, source string
		args         []string
		status       int
	}{
		{"arguments", `
int _start(int argc, char **argv) {
    volatile int n = argc + 1;
    if (argc != 3 || !argv || !argv[0] || !argv[1] || !argv[2] || argv[3]) return 1;
    if (argv[1][0] != 'h' || argv[1][1] != 'i') return 2;
    if (argv[2][0] != 'x' || argv[2][1] != 0) return 3;
    return 33 + n;
}`, []string{"hi", "x"}, 37},
		{"no_arguments", `int _start(void) { return 42; }`, nil, 42},
		{"void_return", `void _start(void) { }`, nil, 0},
		{"negative_status", `int _start(void) { return -1; }`, nil, 255},
		{"raw_exit", `
long __nyancc_syscall(long, long, long, long, long, long);
int _start(void) { __nyancc_syscall(1, 7, 0, 0, 0, 0); return 3; }`, nil, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "start.c")
			os.WriteFile(source, []byte(tc.source+"\n"), 0o600)
			image := filepath.Join(dir, "image")
			env.nyanccBuild(t, image, source)
			if _, status := env.execute(t, image, tc.args...); status != tc.status {
				t.Errorf("status %d, want %d", status, tc.status)
			}
		})
	}
}

// The object file of -c is a plain non-PIC ELF32 relocatable object for the
// 80386 whose relocations are REL entries of the types a static link of such
// code needs, and its code disassembles as i386.
func TestI386ObjectFormat(t *testing.T) {
	env := i386Tools(t)
	dir := t.TempDir()
	object := filepath.Join(dir, "floats.o")
	env.nyanccObject(t, object, filepath.Join(i386Dir, "floats.c"))
	// A second object adds data, a jump table, function pointers and strings.
	object2 := filepath.Join(dir, "pointers.o")
	env.nyanccObject(t, object2, filepath.Join(i386Dir, "pointers.c"))
	for _, path := range []string{object, object2} {
		file, err := elf.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if file.Class != elf.ELFCLASS32 || file.Machine != elf.EM_386 || file.Type != elf.ET_REL || file.Data != elf.ELFDATA2LSB {
			t.Errorf("%s: class %v machine %v type %v", path, file.Class, file.Machine, file.Type)
		}
		sawRel, sawStack := false, false
		for _, s := range file.Sections {
			switch {
			case s.Type == elf.SHT_RELA:
				t.Errorf("%s: RELA section %s in a 386 object", path, s.Name)
			case s.Type == elf.SHT_REL:
				sawRel = true
				data, err := s.Data()
				if err != nil {
					t.Fatal(err)
				}
				for i := 0; i+8 <= len(data); i += 8 {
					typ := elf.R_386(binary.LittleEndian.Uint32(data[i+4:]) & 0xff)
					if typ != elf.R_386_32 && typ != elf.R_386_PC32 && typ != elf.R_386_PLT32 {
						t.Errorf("%s: %s has relocation %v", path, s.Name, typ)
					}
				}
			case s.Name == ".note.GNU-stack":
				sawStack = true
				if s.Flags&elf.SHF_EXECINSTR != 0 {
					t.Error("executable stack")
				}
			}
		}
		if !sawRel || !sawStack {
			t.Errorf("%s: relocations %v, .note.GNU-stack %v", path, sawRel, sawStack)
		}
		file.Close()
	}
	out, err := env.output(t, env.objdump, "-d", "-r", "-w", object)
	if err != nil {
		t.Fatalf("objdump: %v", err)
	}
	if !strings.Contains(out, "file format elf32-i386") || strings.Contains(out, "(bad)") || strings.Contains(out, "rex.") {
		t.Errorf("objdump output is not clean i386 code")
	}
	// Code addresses data and functions with absolute R_386_32 immediates.
	if !regexp.MustCompile(`R_386_32\s+\$slot\$`).MatchString(out) {
		t.Errorf("no R_386_32 reference to a function slot in the disassembly")
	}
	// readelf agrees with debug/elf about the header.
	header, err := env.output(t, env.readelf, "-h", object)
	if err != nil || !strings.Contains(header, "ELF32") || !strings.Contains(header, "Intel 80386") {
		t.Errorf("readelf -h: %v\n%s", err, header)
	}
	// The object links with the system linker as a 386 object.
	image := filepath.Join(dir, "linked")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-ffreestanding", "-nostdlib", "-target", "386", "-cc", env.cc, "-o", image, filepath.Join(i386Dir, "ints.c"), filepath.Join(i386Dir, "start.c")}, &stdout, &stderr); status != 0 {
		t.Fatalf("link: %s%s", &stdout, &stderr)
	}
	file, err := elf.Open(image)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if file.Class != elf.ELFCLASS32 || file.Machine != elf.EM_386 || file.Type != elf.ET_EXEC {
		t.Errorf("executable: class %v machine %v type %v", file.Class, file.Machine, file.Type)
	}
	for _, prog := range file.Progs {
		if prog.Type == elf.PT_INTERP {
			t.Error("freestanding executable has a PT_INTERP program header")
		}
	}
}

// Constructs the 386 code generator does not cover must be rejected with an
// error that says so, never compiled to something else.
func TestI386Rejections(t *testing.T) {
	i386Tools(t)
	for _, tc := range []struct{ name, source, want string }{
		{"complex_long_double", "_Complex long double f(_Complex long double x) { return x * x; }", "not yet supported on 386: complex"},
		{"long_double_atomic", "_Atomic long double a; long double f(void) { return a; }", "not yet supported on 386: atomic aggregates"},
		{"complex", "_Complex double f(_Complex double x) { return x * x; }", "not yet supported on 386: complex"},
		{"atomic_aggregate", "struct S { int a, b, c; };\n_Atomic struct S s; int f(void) { struct S t = s; return t.a; }", "not yet supported on 386: atomic aggregates"},
		{"variadic_struct_result", "#include <stdarg.h>\nstruct S { int a, b, c; };\nstruct S f(int n, ...) { struct S s = {n, 2, 3}; return s; }", "not yet supported on 386: variadic functions that return a structure"},
		{"go_abi", "[[nyancc::go_abi]] int f(int x) { return x; }", "go_abi"},
		{"library", "#include <stdbit.h>\nint f(unsigned x) { return stdc_count_ones(x); }", "not yet supported on 386: the bundled library for"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "x.c")
			os.WriteFile(source, []byte(tc.source+"\n"), 0o600)
			var stdout, stderr bytes.Buffer
			status := run([]string{"-c", "-ffreestanding", "-std=gnu23", "-target", "386", "-o", filepath.Join(dir, "x.o"), source}, &stdout, &stderr)
			if status == 0 {
				t.Fatalf("compiled; want %q", tc.want)
			}
			if !strings.Contains(stderr.String(), tc.want) {
				t.Errorf("error %q does not contain %q", stderr.String(), tc.want)
			}
			if _, err := os.Stat(filepath.Join(dir, "x.o")); err == nil {
				t.Error("an object file was written")
			}
		})
	}
	// Go assembly is not generated for 386; a .syso needs an extern "Go" entry
	// (the .syso emitter takes 386: TestEmitSysoPackage386).
	dir := t.TempDir()
	source := filepath.Join(dir, "x.c")
	os.WriteFile(source, []byte("int f(void) { return 1; }\n"), 0o600)
	for _, args := range [][]string{
		{"-emit-go-asm", "pkg", "-ffreestanding", "-target", "386", source},
	} {
		var stdout, stderr bytes.Buffer
		if status := run(args, &stdout, &stderr); status == 0 || !strings.Contains(stderr.String(), "not yet supported on 386") {
			t.Errorf("%v: status %d, stderr %q", args, status, &stderr)
		}
	}
}

// Frames above a page are probed and structures of 4000 bytes returned and
// passed through a recursion of 21 calls come out intact.
func TestI386LargeFrames(t *testing.T) {
	env := i386Tools(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "x.c")
	os.WriteFile(source, []byte(`
struct big { int v[1000]; };
static struct big make(int x) { struct big b; for (int i = 0; i < 1000; i++) b.v[i] = x + i; return b; }
static int sum(struct big b) { int s = 0; for (int i = 0; i < 1000; i++) s += b.v[i]; return s; }
static int deep(int n) { struct big b = make(n); return n == 0 ? sum(b) : sum(b) + deep(n - 1); }
int _start(void) {
    char pad[9000];
    for (int i = 0; i < 9000; i++) pad[i] = (char)i;
    int r = deep(20);
    int p = 0;
    for (int i = 0; i < 9000; i++) p += pad[i];
    /* sum of (char)i over 9000 values: 35 full periods of 256 add -128 each,
       and the remaining 40 values (0..39) add 780. */
    return (r == 21 * 499500 + 1000 * 210 ? 0 : 1) + (p == 35 * -128 + 780 ? 0 : 2);
}
`), 0o600)
	image := filepath.Join(dir, "image")
	env.nyanccBuild(t, image, source)
	if _, status := env.execute(t, image); status != 0 {
		t.Errorf("status %d", status)
	}
}

// The initial thread of a freestanding 386 program gets a thread pointer from
// the startup code: .tdata values are visible, .tbss is zero, the block is
// aligned as declared and addresses are per thread. A gcc -static -nostdlib
// program has no such setup, so the output is checked against known values.
func TestI386FreestandingTLS(t *testing.T) {
	env := i386Tools(t)
	dir := t.TempDir()
	image := filepath.Join(dir, "tls")
	env.nyanccBuild(t, image, filepath.Join(i386Dir, "tls.c"), filepath.Join(i386Dir, "start.c"))
	out, status := env.execute(t, image)
	want := strings.Join([]string{
		"11223344", "141", "0", "0", "123456789abcdef", "5", "74", "fffe", "0", "18",
		"11223345", "6", "9", "123456789abcde", "1", "29", "2a", "4000000000000000", "",
	}, "\n")
	if string(out) != want || status != 3 {
		t.Errorf("status %d, output\n%s\nwant status 3 and\n%s", status, out, want)
	}
}
