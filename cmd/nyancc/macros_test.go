package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nyanjit/nyancc"
)

// driver runs the command in a child process and returns its output and exit
// status.
func driver(t *testing.T, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"-test.run=^TestDriverProcess$", "--"}, args...)...)
	cmd.Env = append(os.Environ(), "NYANCC_DRIVER_CHILD=1")
	output, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return string(output), 0
	case errors.As(err, &exitErr):
		return string(output), exitErr.ExitCode()
	}
	t.Fatal(err)
	return "", 0
}

func writeSource(t *testing.T, source string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "m.c")
	if err := os.WriteFile(path, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestParseArgsMacros(t *testing.T) {
	o, err := parseArgs([]string{"-DA", "-D", "B=2", "-UC", "-U", "D", "-DF(x)=x+1", "-undef", "x.c"})
	if err != nil {
		t.Fatal(err)
	}
	want := []nyancc.MacroOption{nyancc.DefineMacro("A"), nyancc.DefineMacro("B=2"), nyancc.UndefineMacro("C"), nyancc.UndefineMacro("D"), nyancc.DefineMacro("F(x)=x+1")}
	if !reflect.DeepEqual(o.cfg.Macros, want) || !o.cfg.NoPlatformMacros {
		t.Fatalf("macros %+v, undef %v", o.cfg.Macros, o.cfg.NoPlatformMacros)
	}
	for _, args := range [][]string{{"-D"}, {"-U"}, {"-D", ""}, {"x.c", "-U"}} {
		if _, err := parseArgs(args); err == nil {
			t.Errorf("parseArgs(%q) succeeded", args)
		}
	}
}

func TestDriverMacroOptions(t *testing.T) {
	const check = `#include <stdio.h>
#ifndef EXPECT
#define EXPECT 0
#endif
int main(void) {
  printf("%d %d\n", (int)(VALUE), EXPECT);
  return (VALUE) == EXPECT ? 11 : 1;
}
`
	for _, tc := range []struct {
		name   string
		args   []string
		status int
		text   string
	}{
		{"bare name is 1", []string{"-DVALUE", "-DEXPECT=1"}, 11, "1 1"},
		{"value", []string{"-DVALUE=42", "-DEXPECT=42"}, 11, "42 42"},
		{"separate argument", []string{"-D", "VALUE=7", "-D", "EXPECT=7"}, 11, "7 7"},
		{"expression", []string{"-DVALUE=(2 * 21)", "-DEXPECT=42"}, 11, "42 42"},
		{"function-like", []string{"-DADD(a,b)=a+b", "-DVALUE=ADD(40,2)", "-DEXPECT=42"}, 11, "42 42"},
		{"last define wins", []string{"-DVALUE=1", "-DVALUE=5", "-DEXPECT=5"}, 11, "5 5"},
		{"undef after define", []string{"-DVALUE=1", "-UVALUE", "-DVALUE=3", "-DEXPECT=3"}, 11, "3 3"},
		{"undef separate", []string{"-DVALUE=1", "-DEXPECT=0", "-U", "EXPECT"}, 1, "1 0"},
		{"undef of predefined platform macro", []string{"-U__linux__", "-DVALUE=__linux__", "-DEXPECT=0"}, 0, ""},
		{"redefine platform macro", []string{"-D__linux__=5", "-DVALUE=__linux__", "-DEXPECT=5"}, 11, "5 5"},
		{"freestanding keeps platform macros", []string{"-ffreestanding", "-DVALUE=__linux__", "-DEXPECT=1"}, 11, "1 1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := writeSource(t, check)
			output, status := driver(t, append(append([]string{}, tc.args...), source)...)
			if tc.name == "undef of predefined platform macro" {
				// VALUE is the identifier __linux__ itself: an error, not a run.
				if status != 1 || !strings.Contains(output, "__linux__") {
					t.Fatalf("status %d, output %q", status, output)
				}
				return
			}
			if tc.name == "freestanding keeps platform macros" {
				// Freestanding main is still run through the compatibility path.
				if status != tc.status {
					t.Fatalf("status %d, output %q", status, output)
				}
				return
			}
			if status != tc.status || !strings.Contains(output, tc.text) {
				t.Fatalf("status %d, output %q; want status %d with %q", status, output, tc.status, tc.text)
			}
		})
	}
}

func TestDriverMacroOptionsAppliedToEverySourceAndBeforeSource(t *testing.T) {
	dir := t.TempDir()
	first := filepath.Join(dir, "a.c")
	second := filepath.Join(dir, "b.c")
	// a.c redefines nothing and sees the option; b.c undefines it in source.
	os.WriteFile(first, []byte("int helper(void);\nint main(void) { return helper() + N; }\n"), 0600)
	os.WriteFile(second, []byte("#ifndef N\n#error missing\n#endif\n#undef N\nint helper(void) { return 30; }\n"), 0600)
	if output, status := driver(t, "-DN=7", first, second); status != 37 {
		t.Fatalf("status %d, output %q", status, output)
	}
	// A #define of the same name with another value is an error: the option
	// came first.
	bad := writeSource(t, "#define N 8\nint main(void) { return N; }\n")
	if output, status := driver(t, "-DN=7", bad); status != 1 || !strings.Contains(output, "incompatible redefinition") {
		t.Fatalf("status %d, output %q", status, output)
	}
}

func TestDriverMacroOptionErrors(t *testing.T) {
	source := writeSource(t, "int main(void) { return 0; }\n")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-D1X"}, "-D1X: invalid macro name"},
		{[]string{"-DA-B"}, "invalid macro name"},
		{[]string{"-UA=1"}, "-UA=1: invalid macro name"},
		{[]string{"-D__STDC_VERSION__=1"}, "cannot define predefined macro __STDC_VERSION__"},
		{[]string{"-U__STDC_VERSION__"}, "cannot undefine predefined macro __STDC_VERSION__"},
		{[]string{"-U__STDC__"}, "cannot undefine predefined macro __STDC__"},
		{[]string{"-D__FILE__=1"}, "predefined macro __FILE__"},
		{[]string{"-D__LINE__"}, "predefined macro __LINE__"},
		{[]string{"-U__DATE__"}, "predefined macro __DATE__"},
		{[]string{"-D__TIME__=1"}, "predefined macro __TIME__"},
		{[]string{"-D__STDC_HOSTED__=0"}, "predefined macro __STDC_HOSTED__"},
		{[]string{"-DF(x"}, "-DF(x"},
		{[]string{"-DA", "-UB", "-D__has_include=1"}, "predefined macro __has_include"},
	} {
		output, status := driver(t, append(append([]string{}, tc.args...), source)...)
		if status != 1 || !strings.Contains(output, tc.want) {
			t.Errorf("%q: status %d, output %q; want status 1 with %q", tc.args, status, output, tc.want)
		}
	}
	for _, args := range [][]string{{"-D"}, {"-U"}} {
		output, status := driver(t, append(args, source)...)
		_ = output
		if status == 0 {
			t.Errorf("%q succeeded", args)
		}
	}
	if output, status := driver(t, "-D"); status != 2 || !strings.Contains(output, "-D requires a macro name") {
		t.Errorf("status %d, output %q", status, output)
	}
}

// -emit-raw compiles for the -target architecture and is freestanding by
// default, so the macros there follow the target, not the host.
func TestDriverPlatformMacrosPerTarget(t *testing.T) {
	skipOnILP32Host(t)
	type target struct {
		arch    string
		defined []string
		absent  []string
		long    string
		char    bool // plain char is unsigned
		ldbl    bool
	}
	targets := []target{
		{"arm64", []string{"__aarch64__"}, []string{"__x86_64__", "__amd64__", "__riscv", "__powerpc64__", "__loongarch__"}, "8", true, true},
		{"amd64", []string{"__x86_64__", "__amd64__"}, []string{"__aarch64__", "__riscv", "__powerpc64__", "__loongarch__"}, "8", false, true},
		{"riscv64", []string{"__riscv", "__riscv_xlen"}, []string{"__aarch64__", "__x86_64__"}, "8", true, false},
		{"loong64", []string{"__loongarch__", "__loongarch_grlen"}, []string{"__aarch64__", "__x86_64__"}, "8", false, false},
		{"ppc64le", []string{"__powerpc64__", "__PPC64__", "__ppc64__", "_CALL_ELF"}, []string{"__aarch64__", "__x86_64__"}, "8", true, false},
	}
	for _, tg := range targets {
		t.Run(tg.arch, func(t *testing.T) {
			var src strings.Builder
			src.WriteString("#if !defined(__linux__) || !defined(__gnu_linux__) || !defined(__unix__) || !defined(__ELF__) || defined(linux) || defined(unix)\n#error os macros\n#endif\n")
			for _, name := range tg.defined {
				src.WriteString("#ifndef " + name + "\n#error " + name + " missing\n#endif\n")
			}
			for _, name := range tg.absent {
				src.WriteString("#ifdef " + name + "\n#error " + name + " defined\n#endif\n")
			}
			src.WriteString("#if __SIZEOF_LONG__ != " + tg.long + " || __SIZEOF_POINTER__ != 8 || !defined(__LP64__) || __STDC_HOSTED__ != 0 || __BYTE_ORDER__ != __ORDER_LITTLE_ENDIAN__\n#error sizes\n#endif\n")
			if tg.char {
				src.WriteString("#ifndef __CHAR_UNSIGNED__\n#error char\n#endif\n")
			} else {
				src.WriteString("#ifdef __CHAR_UNSIGNED__\n#error char\n#endif\n")
			}
			if tg.ldbl {
				src.WriteString("#if __SIZEOF_LONG_DOUBLE__ != 16\n#error long double\n#endif\n")
			}
			src.WriteString("int f(void) { return __SIZEOF_INT__; }\n")
			path := writeSource(t, src.String())
			output, status := driver(t, "-emit-raw", "-target", tg.arch, path)
			if status != 0 {
				t.Fatalf("status %d, output %q", status, output)
			}
			// -undef removes the platform macros: the same file now fails.
			if output, status := driver(t, "-emit-raw", "-undef", "-target", tg.arch, path); status != 1 || !strings.Contains(output, "os macros") {
				t.Fatalf("-undef: status %d, output %q", status, output)
			}
			// A -D on the command line reaches the target's source too.
			sized := writeSource(t, "#if X != 3\n#error x\n#endif\nint f(void) { return X; }\n")
			if output, status := driver(t, "-emit-raw", "-target", tg.arch, "-DX=3", sized); status != 0 {
				t.Fatalf("-D: status %d, output %q", status, output)
			}
		})
	}
}

// A small program that uses only nyancc's own headers and branches on the
// platform macros runs under the JIT (hosted).
func TestDriverPlatformBranches(t *testing.T) {
	skipOnILP32Host(t)
	source := writeSource(t, `#include <stdio.h>
#include <stddef.h>
#ifdef __linux__
#define OS 1
#else
#define OS 0
#endif
#if defined(__aarch64__) || defined(__x86_64__)
#define KNOWN 1
#endif
int main(void) {
  printf("os=%d known=%d ptr=%d\n", OS, KNOWN, (int)__SIZEOF_POINTER__);
  return sizeof(size_t) == __SIZEOF_SIZE_T__ ? 21 : 1;
}
`)
	output, status := driver(t, source)
	if status != 21 || !strings.Contains(output, "os=1 known=1 ptr=8") {
		t.Fatalf("status %d, output %q", status, output)
	}
	// -undef takes them away again.
	output, status = driver(t, "-undef", "-DKNOWN=1", "-D__SIZEOF_POINTER__=8", "-D__SIZEOF_SIZE_T__=8", source)
	if status != 21 || !strings.Contains(output, "os=0 known=1 ptr=8") {
		t.Fatalf("-undef: status %d, output %q", status, output)
	}
}
