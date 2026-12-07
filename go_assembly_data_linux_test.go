//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestGoAssemblyData(t *testing.T) {
	const source = `
alignas(32) static long values[3] = {1, 7, 99};
static long *position = values + 1;
static long calls;
long tick(int n) {
  if ((unsigned long)values % 32) return -1;
  if (n < 0) return values[0] + values[2];
  if (n == 0) return *position + calls;
  ++calls;
  *position += n;
  return *position + calls;
}
`
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			decl, asm, err := EmitGoAssembly(TranslationUnit{Source: source}, compile.TargetSpec{Architecture: arch}, "main", "Tick")
			if err != nil {
				t.Fatal(err)
			}
			files := map[string]string{
				"go.mod":              "module fixture\n\ngo 1.26.0\n",
				"data_" + arch + ".s": asm,
				"entry.go":            decl,
				"main.go": `package main
import "runtime"
func main() {
 if Tick(-1) != 100 || Tick(0) != 7 || Tick(4) != 12 { panic("linked data") }
 runtime.GC()
 if Tick(0) != 12 || Tick(1) != 14 { panic("writable storage") }
}
`,
			}
			dir := t.TempDir()
			for name, body := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			action := "build"
			if arch == runtime.GOARCH {
				action = "run"
			}
			cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), action, ".")
			cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+arch)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("Go caller: %v\n%s\n%s", err, output, asm)
			}
			if arch != runtime.GOARCH {
				if emulator, err := exec.LookPath("qemu-" + map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[arch]); err == nil {
					run := exec.Command(emulator, filepath.Join(dir, "fixture"))
					run.Env = cmd.Env
					if output, err := run.CombinedOutput(); err != nil {
						t.Fatalf("emulated caller: %v\n%s", err, output)
					}
				}
			}
		})
	}
}

func TestStaticCompoundLiteralsInUnevaluatedExpressions(t *testing.T) {
	const source = `
extern int missing;
static int **value = &(static int *){ &(static int){20} };
extern "Go" int Total(void) {
    typeof((static int *){&missing}) p = *value;
    return *p + sizeof (static int *){&missing}
        + _Generic((static int *){&missing}, int *: (static int){14})
        + _Generic(0, int: 0, default: *(static int *){&missing});
}
`
	unit := TranslationUnit{Source: source}
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C ABI", abi.C}, {"Go ABI", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "Total", 42)
		})
	}
	const caller = `package main
import "fixture/native"
func main() { if native.Total() != 42 { panic("compound literals") } }
`
	checkGeneratedGoBindings(t, source, caller)
}

func TestGoAssemblyDataRejectsUnsupported(t *testing.T) {
	for _, tc := range []struct{ source, diagnostic string }{
		{`extern thread_local int x; extern "Go" int Entry(void) { return x; }`, `cannot resolve symbol "x"`},
		{`extern int x; int *p = &x; extern "Go" int Entry(void) { return *p; }`, `initializer symbol "x"`},
		{`int f(void); int (*p)(void) = f; extern "Go" int Entry(void) { return p(); }`, `initializer symbol "f"`},
	} {
		_, _, err := EmitGoAssemblyPackage(TranslationUnit{Source: tc.source + "\n"}, compile.TargetSpec{Architecture: "amd64"}, "fixture", nil)
		if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
			t.Errorf("%s: got %v, want %q", tc.source, err, tc.diagnostic)
		}
	}
}

// Const objects and string literals are RODATA in Go assembly: a write faults,
// a read (including through pointers stored in read-only data) works.
func TestGoAssemblyReadOnlyData(t *testing.T) {
	const source = `
static const long table[3] = {4, 5, 6};
static const char *const names[] = {"alpha", "beta"};
static const volatile long vol = 3;
static long counter;
long probe(int n) {
  if (n == 0) return table[2] + names[1][0] + vol;
  if (n == 1) { counter += 2; return counter; }
  if (n == 2) { char *volatile p = (char *)"literal"; p[0] = 'L'; return 1; }
  long *volatile q = (long *)table; q[0] = 1; return 2;
}
`
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			decl, asm, err := EmitGoAssembly(TranslationUnit{Source: source}, compile.TargetSpec{Architecture: arch}, "main", "Probe")
			if err != nil {
				t.Fatal(err)
			}
			// table, names, "alpha", "beta" and "literal" are read-only.
			if got := strings.Count(asm, "RODATA|NOPTR"); got != 5 {
				t.Errorf("RODATA symbols: %d, want 5\n%s", got, asm)
			}
			if strings.Count(asm, ", NOPTR,") != 2 {
				t.Errorf("writable symbols: want 2 (volatile object and counter)\n%s", asm)
			}
			if arch != runtime.GOARCH {
				return
			}
			files := map[string]string{
				"go.mod":              "module fixture\n\ngo 1.26.0\n",
				"data_" + arch + ".s": asm,
				"entry.go":            decl,
				"main.go": `package main
import ("os"; "runtime")
func main() {
 if len(os.Args) > 1 {
  switch os.Args[1] { case "literal": Probe(2); case "const": Probe(3) }
  os.Exit(0)
 }
 if Probe(0) != 6+'b'+3 || Probe(1) != 2 || Probe(1) != 4 { panic("read") }
 runtime.GC()
}
`,
			}
			dir := t.TempDir()
			for name, body := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", "fixture", ".")
			cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+arch)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("Go caller: %v\n%s\n%s", err, output, asm)
			}
			if output, err := exec.Command(filepath.Join(dir, "fixture")).CombinedOutput(); err != nil {
				t.Fatalf("read: %v\n%s", err, output)
			}
			for _, mode := range []string{"literal", "const"} {
				output, err := exec.Command(filepath.Join(dir, "fixture"), mode).CombinedOutput()
				if err == nil || !strings.Contains(string(output), "SIGSEGV") && !strings.Contains(string(output), "unexpected fault address") {
					t.Errorf("write to %s: err %v, output %q; want a fault", mode, err, output)
				}
			}
		})
	}
}
