//go:build linux

package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var cliCharDefaults = map[string]bool{ // plain char is unsigned
	"amd64": false, "loong64": false, "arm64": true, "riscv64": true, "ppc64le": true,
}

var cliCharFlags = [][]string{
	nil,
	{"-fsigned-char"},
	{"-funsigned-char"},
	{"-funsigned-char", "-fsigned-char"}, // last wins
	{"-fsigned-char", "-funsigned-char"},
	{"-fno-unsigned-char"},
	{"-fno-signed-char"},
}

// cliCharUnsigned is the expectation for a flag list on an architecture.
func cliCharUnsigned(arch string, flags []string) bool {
	unsigned := cliCharDefaults[arch]
	for _, f := range flags {
		switch f {
		case "-fsigned-char", "-fno-unsigned-char":
			unsigned = false
		case "-funsigned-char", "-fno-signed-char":
			unsigned = true
		}
	}
	return unsigned
}

func TestCharFlagsHelpAndDocs(t *testing.T) {
	out, _, status := runCLI(t, "--help")
	if status != 0 || !strings.Contains(out, "-fsigned-char") || !strings.Contains(out, "-funsigned-char") {
		t.Fatalf("--help does not describe the char flags (status %d)", status)
	}
	doc, err := os.ReadFile("../../docs/CLI.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(doc), "`-fsigned-char`") || strings.Contains(string(doc), "Rejected: `-fsigned-char`") {
		t.Error("docs/CLI.md must list the char flags as honoured")
	}
}

// -c -target for every architecture: the flags change __CHAR_UNSIGNED__, the
// constant folding of char and the object, and the opposite expectation
// fails.
func TestCharFlagsCompileOnlyPerTarget(t *testing.T) {
	skipOnILP32Host(t)
	const probe = `
#include <limits.h>
#ifdef __CHAR_UNSIGNED__
#define U 1
#else
#define U 0
#endif
_Static_assert(U == EXPECT);
_Static_assert((char)200 == (EXPECT ? 200 : -56));
_Static_assert('\xe9' == (EXPECT ? 233 : -23));
_Static_assert(CHAR_MIN == (EXPECT ? 0 : -128));
_Static_assert(((char)200 < 0) == !EXPECT);
_Static_assert(_Generic((char)0, char: 1, signed char: 2, unsigned char: 3) == 1);
int f(char c) { return c < 0; }
`
	for _, arch := range []string{"amd64", "arm64", "riscv64", "loong64", "ppc64le"} {
		for _, flags := range cliCharFlags {
			name := arch + "/" + strings.Join(flags, "+")
			t.Run(name, func(t *testing.T) {
				unsigned := cliCharUnsigned(arch, flags)
				dir := t.TempDir()
				write := func(expect bool) string {
					v := 0
					if expect {
						v = 1
					}
					p := filepath.Join(dir, fmt.Sprintf("p%d.c", v))
					if err := os.WriteFile(p, []byte(strings.ReplaceAll(probe, "EXPECT", fmt.Sprint(v))), 0o600); err != nil {
						t.Fatal(err)
					}
					return p
				}
				// riscv64, loong64 and ppc64le have no object output: -emit-raw.
				mode := []string{"-emit-raw"}
				if arch == "amd64" || arch == "arm64" {
					mode = []string{"-c", "-o", filepath.Join(dir, "o.o")}
				}
				args := append(append(append([]string{}, mode...), "-target", arch), flags...)
				if _, stderr, status := runCLI(t, append(args, write(unsigned))...); status != 0 {
					t.Fatalf("compile failed: %s", stderr)
				}
				if _, _, status := runCLI(t, append(args, write(!unsigned))...); status == 0 {
					t.Fatal("the wrong expectation compiled")
				}
			})
		}
	}
}

func TestCharFlagsMacroViaPreprocessor(t *testing.T) {
	src := writeSource(t, "#ifdef __CHAR_UNSIGNED__\nunsigned_char\n#else\nsigned_char\n#endif\n")
	for _, arch := range []string{"amd64", "arm64", "riscv64", "loong64", "ppc64le"} {
		for _, flags := range cliCharFlags {
			unsigned := cliCharUnsigned(arch, flags)
			out, stderr, status := runCLI(t, append(append([]string{"-E", "-target", arch}, flags...), src)...)
			if status != 0 {
				t.Fatalf("%s %v: %s", arch, flags, stderr)
			}
			want := "signed_char"
			if unsigned {
				want = "unsigned_char"
			}
			if strings.TrimSpace(out) != want {
				t.Errorf("%s %v: -E printed %q, want %s", arch, flags, out, want)
			}
		}
	}
}

// Both flags reach every output mode: the object and the Go assembly of a
// function that depends on the signedness differ between the two flags.
func TestCharFlagsReachEveryMode(t *testing.T) {
	skipOnILP32Host(t)
	dir := t.TempDir()
	plain := writeExecutableTestSource(t, dir, "p.c", "int plain(char c) { return c < 0; }\nint widen(const char *p) { return *p; }\n")
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch+"/-emit-object", func(t *testing.T) {
			a, stderr, status := runCLI(t, "-emit-object", "-target", arch, "-fsigned-char", plain)
			if status != 0 {
				t.Fatal(stderr)
			}
			b, stderr, status := runCLI(t, "-emit-object", "-target", arch, "-funsigned-char", plain)
			if status != 0 {
				t.Fatal(stderr)
			}
			if a == b {
				t.Error("-emit-object output does not depend on the char flag")
			}
		})
		t.Run(arch+"/-c", func(t *testing.T) {
			var objects [2][]byte
			for i, flag := range []string{"-fsigned-char", "-funsigned-char"} {
				o := filepath.Join(dir, fmt.Sprintf("%s%d.o", arch, i))
				if _, stderr, status := runCLI(t, "-c", "-target", arch, flag, "-o", o, plain); status != 0 {
					t.Fatal(stderr)
				}
				objects[i], _ = os.ReadFile(o)
			}
			if bytes.Equal(objects[0], objects[1]) {
				t.Error("-c object does not depend on the char flag")
			}
		})
	}
}

func TestCharFlagsGoAssembly(t *testing.T) {
	dir := t.TempDir()
	src := writeExecutableTestSource(t, dir, "g.c", "extern \"Go\" int widen(char c) { return c; }\n")
	var outs [2]string
	for i, flag := range []string{"-fsigned-char", "-funsigned-char"} {
		out, stderr, status := runCLI(t, "-emit-go-asm", "pkg", "-abi=go", "-target", runtime.GOARCH, flag, src)
		if status != 0 {
			t.Skipf("-emit-go-asm unavailable for this probe: %s", stderr)
		}
		outs[i] = out
	}
	if outs[0] == outs[1] {
		t.Error("-emit-go-asm output does not depend on the char flag")
	}
}

// A hosted executable written by -o runs correctly under every flag.
func TestCharFlagsHostedExecutable(t *testing.T) {
	if runtime.GOARCH != "arm64" && runtime.GOARCH != "amd64" {
		t.Skip("requires a supported Linux object target")
	}
	driver, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("system compiler driver unavailable")
	}
	skipForeignCompiler(t, driver)
	crt, err := exec.Command(driver, "-print-file-name=Scrt1.o").Output()
	if err != nil {
		t.Skipf("could not locate C startup objects: %v", err)
	}
	if _, err := os.Stat(strings.TrimSpace(string(crt))); err != nil {
		t.Skipf("C startup object unavailable: %v", err)
	}
	const source = `
#include <string.h>
#include <stdlib.h>
static const char text[] = "a\xe9z";
struct B { char c : 3; };
static int cmp(const void *x, const void *y) { return *(const char *)x - *(const char *)y; }
int main(void) {
    int negative = EXPECT_UNSIGNED ? 0 : 1;
    char c = 200;
    if ((c < 0) != negative) return 1;
    int x = c;
    if (x != (EXPECT_UNSIGNED ? 200 : -56)) return 2;
    if ('\xe9' != (EXPECT_UNSIGNED ? 233 : -23)) return 3;
    int n = 0;
    for (const char *p = text; *p; p++) if (*p < 0) n++;
    if (n != negative) return 4;
    if (memchr(text, 0xe9, 3) != text + 1 || strchr(text, 0xe9) != text + 1) return 5;
    if (strcmp("\xe9", "a") <= 0) return 6;
    struct B b; b.c = 7;
    if (b.c != (EXPECT_UNSIGNED ? 7 : -1)) return 7;
    char v[3] = {(char)0xe9, 'a', 'b'};
    qsort(v, 3, 1, cmp);
    if ((v[0] == 'a') != (negative == 0)) return 8;
#ifdef __CHAR_UNSIGNED__
    return EXPECT_UNSIGNED ? 0 : 9;
#else
    return EXPECT_UNSIGNED ? 9 : 0;
#endif
}
`
	for _, flags := range cliCharFlags {
		t.Run(strings.Join(flags, "+"), func(t *testing.T) {
			unsigned := cliCharUnsigned(runtime.GOARCH, flags)
			dir := t.TempDir()
			v := 0
			if unsigned {
				v = 1
			}
			src := writeExecutableTestSource(t, dir, "c.c", "#define EXPECT_UNSIGNED "+fmt.Sprint(v)+"\n"+source)
			image := filepath.Join(dir, "image")
			var stdout, stderr bytes.Buffer
			args := append(append([]string{}, flags...), "-o", image, "-cc", driver, src)
			if status := run(args, &stdout, &stderr); status != 0 {
				t.Fatalf("compile returned %d, stdout %q, stderr %q", status, &stdout, &stderr)
			}
			if status := runFreestandingImage(t, image); status != 0 {
				t.Errorf("image returned %d, want 0", status)
			}
		})
	}
}

func TestCharFlagsConflictFreeParsing(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-fsigned-char"}, "-fsigned-char"},
		{[]string{"-funsigned-char"}, "-funsigned-char"},
		{[]string{"-fsigned-char", "-funsigned-char"}, "-funsigned-char"},
		{[]string{"-funsigned-char", "-fsigned-char"}, "-fsigned-char"},
		{[]string{"-fno-signed-char"}, "-funsigned-char"},
		{[]string{"-fno-unsigned-char"}, "-fsigned-char"},
		{nil, ""},
	} {
		cfg, err := parseArgs(append(append([]string{"-c"}, tc.args...), "a.c"))
		if err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		args := strings.Join(cfg.cfg.Args(), " ")
		if tc.want == "" {
			if strings.Contains(args, "char") {
				t.Errorf("%v: Args() = %q", tc.args, args)
			}
		} else if !strings.Contains(args, tc.want) {
			t.Errorf("%v: Args() = %q, want %s", tc.args, args, tc.want)
		}
	}
}
