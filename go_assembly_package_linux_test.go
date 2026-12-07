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

func TestEmitGoAssemblyPackage(t *testing.T) {
	const source = `
static long state = 3;
static long increment(long n) { return n + 1; }
void write_state(long n) { state = increment(n); }
long read_state(void) { return state; }
double scale(double n, int factor) { return n * factor; }
`
	exports := map[string]string{"write_state": "WriteState", "read_state": "ReadState", "scale": "Scale"}
	for _, arch := range []string{"amd64", "arm64"} {
		t.Run(arch, func(t *testing.T) {
			spec := compile.TargetSpec{Architecture: arch}
			decl, asm, err := EmitGoAssemblyPackage(TranslationUnit{Source: source}, spec, "main", exports)
			if err != nil {
				t.Fatal(err)
			}
			d2, a2, err := EmitGoAssemblyPackage(TranslationUnit{Source: source}, spec, "main", exports)
			if err != nil || d2 != decl || a2 != asm {
				t.Fatalf("nondeterministic output: %v", err)
			}
			if strings.Count(asm, "GLOBL nyancc_data_") != 1 {
				t.Fatalf("static data was not shared:\n%s", asm)
			}
			files := map[string]string{
				"go.mod":                 "module fixture\n\ngo 1.26.0\n",
				"entries.go":             decl,
				"entries_" + arch + ".s": asm,
				"main.go": `package main
import "runtime"
func main() {
 if ReadState() != 3 { panic("initial") }
 WriteState(41)
 runtime.GC()
 if ReadState() != 42 || Scale(1.5, 4) != 6 { panic("shared data or mixed signature") }
}`,
			}
			dir := t.TempDir()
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
			vet := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "vet", ".")
			vet.Dir, vet.Env = dir, cmd.Env
			if output, err := vet.CombinedOutput(); err != nil {
				t.Fatalf("vet: %v\n%s", err, output)
			}
		})
	}
}

func TestEmitGoAssemblyPackageRejectsInvalidEntries(t *testing.T) {
	source := TranslationUnit{Source: "static int hidden(void) { return 0; } int one(void) { return 1; } int two(void) { return 2; }"}
	for _, exports := range []map[string]string{nil, {"missing": "Missing"}, {"hidden": "Hidden"}, {"one": "Same", "two": "Same"}, {"one": "_"}, {"one": "for"}, {"one": "init"}} {
		if _, _, err := EmitGoAssemblyPackage(source, compile.TargetSpec{}, "fixture", exports); err == nil {
			t.Errorf("accepted %v", exports)
		}
	}
}

func TestEmitGoAssemblyPackageMarkedEntries(t *testing.T) {
	source := TranslationUnit{Source: `
extern "Go" int Add(int x);
int Add(int x) { return x + 1; }
int unmarked(void) { return 2; }
extern "Go" double Twice(double x) { return x * 2; }
`}
	decl, asm, err := EmitGoAssemblyPackage(source, compile.TargetSpec{}, "fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(decl, "func Add(") || !strings.Contains(decl, "func Twice(") || strings.Contains(decl, "func unmarked(") {
		t.Fatalf("unexpected declarations: %s", decl)
	}
	if strings.Contains(asm, "·unmarked(SB)") {
		t.Fatalf("unmarked entry emitted: %s", asm)
	}
}

func TestEmitGoAssemblyPackageRejectsInvalidMarkedGoName(t *testing.T) {
	source := TranslationUnit{Source: `extern "Go" int type(void) { return 1; }`}
	if _, _, err := EmitGoAssemblyPackage(source, compile.TargetSpec{}, "fixture", nil); err == nil {
		t.Fatal("accepted a Go keyword as an entry name")
	}
}
