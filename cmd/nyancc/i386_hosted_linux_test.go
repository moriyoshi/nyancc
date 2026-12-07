//go:build linux

package main

import (
	"bytes"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Hosted 386 programs: nyancc output linked with glibc's i386 libc, run under
// qemu-i386 (or natively), and compared with the same sources built by gcc
// -m32 against glibc's own headers. The toolchain is the one of
// scripts/i386-sysroot.sh: gcc32 (hosted gcc -m32 with the sysroot's headers
// and libraries) next to cc32, and QEMU_LD_PREFIX for the dynamic loader. On a
// 386 or amd64 host with a multilib gcc and 32-bit glibc the host tools are
// used. Without them these tests skip.
type i386Hosted struct {
	*i386Env
	gcc     string   // hosted gcc -m32
	gccArgs []string // its flags before the oracle's
	include string   // directory of glibc's i386 headers for -isystem ("" when the host's are found by default)
}

func i386HostedTools(t *testing.T) *i386Hosted {
	t.Helper()
	env := i386Tools(t)
	h := &i386Hosted{i386Env: env}
	if env.native {
		cc, _ := exec.LookPath("cc")
		probe := filepath.Join(t.TempDir(), "probe.c")
		os.WriteFile(probe, []byte("#include <stdio.h>\nint main(void) { return puts(\"x\") < 0; }\n"), 0o600)
		if err := exec.Command(cc, "-m32", "-no-pie", "-o", probe+".out", probe).Run(); err != nil {
			t.Skip("the host has no 32-bit glibc (libc6-dev-i386)")
		}
		h.gcc, h.gccArgs = cc, []string{"-m32"}
		if _, err := os.Stat("/usr/include/i386-linux-gnu/bits"); err == nil {
			h.include = "/usr/include"
		}
		return h
	}
	dir := filepath.Dir(env.cc)
	h.gcc = filepath.Join(dir, "gcc32")
	if _, err := os.Stat(h.gcc); err != nil {
		t.Skip("no hosted gcc -m32 wrapper (scripts/i386-sysroot.sh)")
	}
	sysroot := filepath.Join(filepath.Dir(dir), "sysroot", "usr", "i686-linux-gnu")
	if _, err := os.Stat(filepath.Join(sysroot, "include", "stdio.h")); err != nil {
		t.Skip("no i386 glibc sysroot (scripts/i386-sysroot.sh)")
	}
	t.Setenv("QEMU_LD_PREFIX", sysroot)
	h.include = filepath.Join(sysroot, "include")
	return h
}

func (h *i386Hosted) nyancc(t *testing.T, image string, extra []string, sources ...string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	args := append(append([]string{"-target", "386", "-cc", h.gcc, "-o", image}, extra...), sources...)
	if status := run(args, &stdout, &stderr); status != 0 {
		t.Fatalf("nyancc %v returned %d: %s%s", args, status, &stdout, &stderr)
	}
}

func (h *i386Hosted) oracleFlags() []string {
	return append(append([]string(nil), h.gccArgs...), "-std=gnu2x", "-w", "-O0", "-msse2", "-mfpmath=sse", "-fno-pic", "-no-pie")
}

func (h *i386Hosted) gccBuild(t *testing.T, image string, sources ...string) {
	t.Helper()
	args := append(append(h.oracleFlags(), "-o", image), sources...)
	args = append(args, "-lm")
	if _, err := h.output(t, h.gcc, args...); err != nil {
		t.Fatalf("gcc -m32: %v", err)
	}
}

// run32 runs an image with fixed arguments and environment.
func (h *i386Hosted) run32(t *testing.T, image string) ([]byte, int) {
	t.Setenv("NYANCC_HOSTED_TEST", "ok")
	return h.execute(t, image, "a", "b", "c")
}

// Each program prints through glibc and exits with a status: both builds must
// print the same bytes. Operands that are not sequenced are never printed
// together, because gcc and nyancc order them differently.
func TestI386HostedDifferential(t *testing.T) {
	h := i386HostedTools(t)
	for _, tc := range []struct {
		name   string
		glibc  bool // the program includes headers that nyancc does not bundle
		status int
	}{
		{"stdio", false, 0},
		{"stdlib", false, 42},
		{"math", false, 0},
		{"time", false, 0},
		{"signal", true, 0},
		{"varargs", false, 3},
		{"atomics", false, 0},
		{"longdouble", false, 0},
		{"longdouble_rand", false, 0},
		{"tls", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.glibc && h.include == "" {
				t.Skip("no glibc i386 headers to include")
			}
			dir := t.TempDir()
			source := filepath.Join(i386Dir, "hosted", tc.name+".c")
			var extra []string
			if tc.glibc {
				extra = []string{"-isystem", h.include}
			}
			nc, gcc := filepath.Join(dir, "nc"), filepath.Join(dir, "gcc")
			h.nyancc(t, nc, extra, source)
			h.gccBuild(t, gcc, source)
			wantOut, wantStatus := h.run32(t, gcc)
			gotOut, gotStatus := h.run32(t, nc)
			if len(wantOut) < 20 {
				t.Fatalf("the oracle printed %q", wantOut)
			}
			if wantStatus != tc.status {
				t.Fatalf("the oracle exited with %d, want %d", wantStatus, tc.status)
			}
			if !bytes.Equal(gotOut, wantOut) || gotStatus != wantStatus {
				t.Errorf("status %d, want %d; output differs:\n--- nyancc\n%s\n--- gcc\n%s", gotStatus, wantStatus, gotOut, wantOut)
			}
		})
	}
}

// Every combination of nyancc and gcc objects for a program with structures,
// long long, double, variadics and callbacks in both directions.
func TestI386HostedCrossABI(t *testing.T) {
	for _, prefix := range []string{"cross", "ldcross", "vlacross", "tlscross"} {
		t.Run(prefix, func(t *testing.T) { crossABI(t, prefix) })
	}
}

func crossABI(t *testing.T, prefix string) {
	h := i386HostedTools(t)
	dir := t.TempDir()
	objs := map[string]string{}
	for _, unit := range []string{prefix + "_main", prefix + "_lib"} {
		source := filepath.Join(i386Dir, "hosted", unit+".c")
		n, g := filepath.Join(dir, unit+".n.o"), filepath.Join(dir, unit+".g.o")
		var stdout, stderr bytes.Buffer
		// alloca is a built-in of the GNU mode only.
		if status := run([]string{"-std=gnu23", "-c", "-target", "386", "-o", n, source}, &stdout, &stderr); status != 0 {
			t.Fatalf("nyancc -c %s: %s%s", unit, &stdout, &stderr)
		}
		args := append(append(h.oracleFlags(), "-O1", "-c", "-o", g), source)
		if _, err := h.output(t, h.gcc, args...); err != nil {
			t.Fatal(err)
		}
		objs[unit+"n"], objs[unit+"g"] = n, g
	}
	var want []byte
	for _, combo := range []string{"gg", "nn", "ng", "gn"} {
		image := filepath.Join(dir, combo)
		args := append(append([]string(nil), h.gccArgs...), "-no-pie", "-o", image, objs[prefix+"_main"+combo[:1]], objs[prefix+"_lib"+combo[1:]], "-lm")
		if _, err := h.output(t, h.gcc, args...); err != nil {
			t.Fatalf("link %s: %v", combo, err)
		}
		out, status := h.run32(t, image)
		if status != 0 || len(out) == 0 {
			t.Fatalf("%s: status %d, output %q", combo, status, out)
		}
		if combo == "gg" {
			want = out
		} else if !bytes.Equal(out, want) {
			t.Errorf("%s: output differs from the all-gcc build:\n%s\nwant\n%s", combo, out, want)
		}
	}
}

// A hosted object: ELF32, calls and data through relocations against the
// libc names, no definition of what glibc provides, and it links.
func TestI386HostedObject(t *testing.T) {
	h := i386HostedTools(t)
	dir := t.TempDir()
	source := filepath.Join(dir, "x.c")
	os.WriteFile(source, []byte(`#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <errno.h>
int main(int argc, char **argv) {
	char *p = malloc(32);
	strcpy(p, "object");
	fprintf(stderr, "%s %d\n", p, errno);
	printf("%s\n", p);
	free(p);
	return argc;
}
`), 0o600)
	object := filepath.Join(dir, "x.o")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-c", "-target", "386", "-o", object, source}, &stdout, &stderr); status != 0 {
		t.Fatalf("%s%s", &stdout, &stderr)
	}
	f, err := elf.Open(object)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.Class != elf.ELFCLASS32 || f.Machine != elf.EM_386 || f.Type != elf.ET_REL {
		t.Fatalf("class %v machine %v type %v", f.Class, f.Machine, f.Type)
	}
	symbols, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	undefined, defined := map[string]bool{}, map[string]bool{}
	for _, s := range symbols {
		if s.Section == elf.SHN_UNDEF {
			undefined[s.Name] = true
		} else if elf.ST_BIND(s.Info) == elf.STB_GLOBAL {
			defined[s.Name] = true
		}
	}
	for _, name := range []string{"malloc", "strcpy", "vfprintf", "free", "stderr", "stdout", "__errno_location"} {
		if !undefined[name] {
			t.Errorf("%s is not an undefined symbol (undefined: %v)", name, undefined)
		}
	}
	if !defined["main"] {
		t.Error("main is not defined")
	}
	for name := range defined {
		if name == "printf" || name == "malloc" || name == "free" || name == "strcpy" {
			t.Errorf("the object defines libc's %s", name)
		}
	}
	// Absolute 32-bit relocations only: the object is not position independent.
	for _, s := range f.Sections {
		if s.Type != elf.SHT_REL {
			continue
		}
		data, err := s.Data()
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i+8 <= len(data); i += 8 {
			typ := elf.R_386(data[i+4])
			switch typ {
			case elf.R_386_32, elf.R_386_PC32:
			default:
				t.Errorf("%s: relocation %v", s.Name, typ)
			}
		}
	}
	readelf, err := h.output(t, h.readelf, "-h", object)
	if err != nil || !regexp.MustCompile(`Machine:\s+Intel 80386`).MatchString(readelf) {
		t.Errorf("readelf: %v %q", err, readelf)
	}
	image := filepath.Join(dir, "x")
	args := append(append([]string(nil), h.gccArgs...), "-no-pie", "-o", image, object)
	if _, err := h.output(t, h.gcc, args...); err != nil {
		t.Fatalf("link: %v", err)
	}
	out, status := h.run32(t, image)
	if string(out) != "object\n" || status != 1+3 {
		t.Errorf("output %q status %d", out, status)
	}
}

// What a hosted 386 program cannot use yet fails with the explicit message,
// whichever library it comes from.
func TestI386HostedRejections(t *testing.T) {
	i386Tools(t)
	for _, tc := range []struct{ name, source, want string }{
		{"complex_library", "#include <complex.h>\n#include <stdio.h>\nint main(void) { double _Complex z = 1.0 + 2.0 * I; return (int)creal(z * z); }", "not yet supported on 386: "},
		{"atomic_aggregate", "#include <stdio.h>\nstruct S { int a, b, c; };\n_Atomic struct S s; int main(void) { struct S t = s; return t.a; }", "not yet supported on 386: atomic aggregates"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			source := filepath.Join(dir, "x.c")
			os.WriteFile(source, []byte(tc.source+"\n"), 0o600)
			var stdout, stderr bytes.Buffer
			status := run([]string{"-c", "-std=gnu23", "-target", "386", "-o", filepath.Join(dir, "x.o"), source}, &stdout, &stderr)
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
}

// The layouts of glibc's i386 headers, member for member. gcc -m32 compiles
// testdata/i386/layout_gen.c against glibc's headers and prints every size,
// alignment and offset of layout.def; the front end, with nyancc's bundled
// headers, must compute the same numbers (and, for layout_glibc.def, with
// glibc's own headers). The checks are static assertions compiled with
// -fsyntax-only, so one failing member names itself.
func TestI386HostedLayout(t *testing.T) {
	h := i386HostedTools(t)
	for _, tc := range []struct {
		name, header, def string
		glibc             bool
	}{
		{"bundled", "layout.h", "layout.def", false},
		{"glibc", "layout_glibc.h", "layout_glibc.def", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.glibc && h.include == "" {
				t.Skip("no glibc i386 headers")
			}
			dir := t.TempDir()
			gen := filepath.Join(dir, "gen")
			args := append(h.oracleFlags(), "-I", i386Dir, `-DLAYOUT_HEADER="`+tc.header+`"`, `-DLAYOUT_DEF="`+tc.def+`"`, "-o", gen, filepath.Join(i386Dir, "layout_gen.c"))
			if _, err := h.output(t, h.gcc, args...); err != nil {
				t.Fatal(err)
			}
			oracle, status := h.execute(t, gen)
			if status != 0 || len(oracle) == 0 {
				t.Fatalf("oracle status %d", status)
			}
			def, err := os.ReadFile(filepath.Join(i386Dir, tc.def))
			if err != nil {
				t.Fatal(err)
			}
			types := map[string]string{}
			members := map[string]string{}
			for _, line := range strings.Split(string(def), "\n") {
				if m := regexp.MustCompile(`^[TA]\((\w+), (.*)\)$`).FindStringSubmatch(line); m != nil {
					types[m[1]] = m[2]
				} else if m := regexp.MustCompile(`^M\((\w+), (.*), (\w+)\)$`).FindStringSubmatch(line); m != nil {
					members[m[1]+"."+m[3]] = m[2]
				}
			}
			var expect strings.Builder
			lines := 0
			for _, line := range strings.Split(string(oracle), "\n") {
				f := strings.Fields(line)
				if len(f) == 0 {
					continue
				}
				lines++
				switch f[0] {
				case "T":
					expect.WriteString("LAYOUT_T(" + f[1] + ", " + f[2] + ", " + f[3] + ", " + types[f[1]] + ")\n")
				case "A":
					expect.WriteString("LAYOUT_A(" + f[1] + ", " + f[2] + ", " + types[f[1]] + ")\n")
				case "M":
					expect.WriteString("LAYOUT_M(" + f[1] + ", " + f[2] + ", " + f[3] + ", " + members[f[1]+"."+f[2]] + ")\n")
				}
			}
			if lines < 40 {
				t.Fatalf("only %d oracle lines", lines)
			}
			os.WriteFile(filepath.Join(dir, "layout_expect.h"), []byte(expect.String()), 0o600)
			cargs := []string{"-fsyntax-only", "-target", "386", "-I", i386Dir, "-I", dir, "-std=gnu23",
				`-DLAYOUT_HEADER="` + tc.header + `"`, `-DLAYOUT_EXPECT="layout_expect.h"`}
			if tc.glibc {
				cargs = append(cargs, "-isystem", h.include)
			}
			// One translation unit per line so that every mismatch is reported.
			var failures []string
			for i, line := range strings.Split(strings.TrimSpace(expect.String()), "\n") {
				one := filepath.Join(dir, "one.c")
				src := "#include LAYOUT_HEADER\n#include <stddef.h>\n" +
					"#define LAYOUT_T(n, size, align, t) _Static_assert(sizeof(t) == size && _Alignof(t) == align, \"layout of \" #n);\n" +
					"#define LAYOUT_A(n, align, t) _Static_assert(_Alignof(t) == align, \"alignment of \" #n);\n" +
					"#define LAYOUT_M(n, m, off, t) _Static_assert(offsetof(t, m) == off, \"offset of \" #n \".\" #m);\n" + line + "\n"
				os.WriteFile(one, []byte(src), 0o600)
				var stdout, stderr bytes.Buffer
				if status := run(append(append([]string(nil), cargs...), one), &stdout, &stderr); status != 0 {
					failures = append(failures, line+": "+strings.TrimSpace(stderr.String()))
				}
				_ = i
			}
			if !tc.glibc {
				// gcc -m32 spells wchar_t long: the type, not only its size.
				one := filepath.Join(dir, "wchar.c")
				os.WriteFile(one, []byte("#include <wchar.h>\n#include <stdint.h>\n#include <stddef.h>\n_Static_assert(_Generic((wchar_t)0, long: 1, default: 0), \"wchar_t\");\n_Static_assert(_Generic(L'a', long: 1, default: 0), \"L'a'\");\n_Static_assert(_Generic(L\"a\"[0], long: 1, default: 0), \"L\\\"a\\\"\");\n_Static_assert(WCHAR_MAX == 0x7fffffffL && WCHAR_MIN < 0, \"limits\");\n_Static_assert(_Generic((size_t)0, unsigned int: 1, default: 0) && _Generic((ptrdiff_t)0, int: 1, default: 0), \"size_t\");\n"), 0o600)
				var stdout, stderr bytes.Buffer
				if status := run([]string{"-fsyntax-only", "-target", "386", one}, &stdout, &stderr); status != 0 {
					t.Errorf("wchar_t: %s", &stderr)
				}
			}
			if len(failures) != 0 {
				t.Errorf("%d layouts differ from glibc's:\n%s", len(failures), strings.Join(failures, "\n"))
			}
		})
	}
}

// library/signal.c is bound to signal on 386 like on the other targets: the
// handler runs behind the entry thunk (errno is the caller's after it), and
// reaching a function that is not async-signal-safe through a pointer from a
// handler stops the program.
func TestI386HostedSignalGuard(t *testing.T) {
	h := i386HostedTools(t)
	if h.include == "" {
		t.Skip("no glibc i386 headers to include")
	}
	image := filepath.Join(t.TempDir(), "guard")
	h.nyancc(t, image, []string{"-isystem", h.include}, filepath.Join(i386Dir, "hosted", "signal_guard.c"))
	out, status := h.execute(t, image)
	if string(out) != "[handler]back 10 7\n" || status != 0 {
		t.Errorf("status %d, output %q", status, out)
	}
	out, status = h.execute(t, image, "stop")
	if status == 0 || strings.Contains(string(out), "not safe") || strings.Contains(string(out), "survived") {
		t.Errorf("the unsafe call was not stopped: status %d, output %q", status, out)
	}
}

// The bundled mbrtoc8 and c8rtomb (thread-local conversion states) on 386.
func TestI386HostedUchar(t *testing.T) {
	h := i386HostedTools(t)
	image := filepath.Join(t.TempDir(), "uchar")
	h.nyancc(t, image, []string{"-std=gnu23"}, filepath.Join(i386Dir, "hosted", "uchar.c"))
	out, status := h.run32(t, image)
	if string(out) != "ok\n" || status != 0 {
		t.Errorf("status %d, output %q", status, out)
	}
}
