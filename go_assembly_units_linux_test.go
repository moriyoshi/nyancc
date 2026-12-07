//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestEmitGoAssemblyPackageUnits(t *testing.T) {
	units := []TranslationUnit{
		{Source: `static long state = 3; static long adjust(long x) { return x + state; }
long helper(long); extern "Go" long Run(long x) { return adjust(x) + helper(x); }`},
		{Source: `static long state = 7; static long adjust(long x) { state += x; return state; }
long helper(long x) { return adjust(x); }`},
	}
	for i := range units {
		units[i].Source += "\n"
	}
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			spec := compile.TargetSpec{Architecture: arch}
			decl, asm, err := EmitGoAssemblyPackageUnits(units, spec, "main", nil)
			if err != nil {
				t.Fatal(err)
			}
			d2, a2, err := EmitGoAssemblyPackageUnits(units, spec, "main", nil)
			if err != nil || decl != d2 || asm != a2 {
				t.Fatalf("nondeterministic output: %v", err)
			}
			if strings.Count(asm, "GLOBL nyancc_data_") != 2 {
				t.Fatalf("static data not isolated:\n%s", asm)
			}
			dir := t.TempDir()
			files := map[string]string{
				"go.mod":                 "module fixture\n\ngo 1.26.0\n",
				"entries.go":             decl,
				"entries_" + arch + ".s": asm,
				"main.go": `package main
func main() { if Run(2) != 14 || Run(1) != 14 { panic("cross-unit linkage") } }
`,
			}
			for name, contents := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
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
					if output, err := run.CombinedOutput(); err != nil {
						t.Fatalf("emulated caller: %v\n%s", err, output)
					}
				}
			}
		})
	}
}

func TestEmitGoAssemblyPackageUnitsRejectsInvalidLinkage(t *testing.T) {
	cases := [][]TranslationUnit{
		{{Source: `int f(void) { return 1; }`}, {Source: `int f(void) { return 2; }`}},
		{{Source: `int missing(void); int f(void) { return missing(); }`}},
		{{Source: `int g(int); int f(int x) { return g(x); }`}, {Source: `long g(int x) { return x; }`}},
	}
	for _, units := range cases {
		for i := range units {
			units[i].Source += "\n"
		}
		if _, _, err := EmitGoAssemblyPackageUnits(units, compile.TargetSpec{}, "fixture", map[string]string{"f": "F"}); err == nil {
			t.Errorf("accepted invalid linkage: %v", units)
		}
	}
}

func TestGoAssemblyInlineArgumentStorage(t *testing.T) {
	const source = `
static long counter;
static long changed(long x) { return (x += 2, x); }
static long increment(long *x) { return ++*x; }
static long addressed(long x) { return increment(&x); }
static long choose(long x, long y) { return x ? y : ++counter; }
extern "Go" long Check(long x) {
    return changed(x) + addressed(x) + choose(x, x + 7);
}
`
	const caller = `package main
import "fixture/native"
func main() {
    if native.Check(4) != 22 || native.Check(0) != 4 || native.Check(0) != 5 {
        panic("inline argument storage")
    }
}
`
	checkGeneratedGoBindings(t, source, caller)
}

func TestGoAssemblyCrossUnitDataRelocationAndRecursion(t *testing.T) {
	units := []TranslationUnit{
		{Source: `
extern long shared[2];
long step(int);
static long *position = shared + 1;
extern "Go" long Run(int n) { return n ? ++*position + step(n-1) : *position; }
`},
		{Source: `
long shared[2] = {40, 2};
long Run(int);
long step(int n) { shared[0]++; return Run(n); }
`},
	}
	separate := TranslationUnit{Source: `static long shared[2] = {90, 9};
long other(void) { return ++shared[1]; }
`}
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	spec := compile.TargetSpec{}
	decl, asm, err := EmitGoAssemblyPackageUnits(units, spec, "main", nil)
	if err != nil {
		t.Fatal(err)
	}
	otherDecl, otherAsm, err := EmitGoAssembly(separate, spec, "main", "Other")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"go.mod": "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
		"go.sum": string(sums), "entries.go": decl, "entries.s": asm,
		"other.go": otherDecl, "other.s": otherAsm,
		"main.go": `package main
import "runtime"
func main() {
 if Other() != 10 || Run(3) != 17 { panic("initial recursive relocation") }
 runtime.GC()
 if Other() != 11 || Run(2) != 20 { panic("relocation or symbol isolation") }
}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}

	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "run", "-mod=mod", ".")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+runtime.GOARCH)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Go caller: %v\n%s", err, output)
	}
}
