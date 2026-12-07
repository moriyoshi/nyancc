//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestGoAssemblyPackageEarlyInitialization(t *testing.T) {
	tests := []struct{ name, source, call, first, second, third string }{
		{
			name: "scalar_static_tls",
			source: `
static long calls = 0;
static thread_local long value = 40;
static long add_one(long x) { return x + 1; }
extern "Go" long Next(void) { return add_one(value) + ++calls; }
`,
			call: "Next()", first: "42", second: "43", third: "44",
		},
		{
			name: "aggregate",
			source: `
struct Big { long a, b, c; };
extern "Go" struct Big Make(long n) { struct Big x = {n, n + 1, n + 2}; return x; }
`,
			call: "Make(7)", first: "(NyanccStruct0{A: 7, B: 8, C: 9})", second: "(NyanccStruct0{A: 7, B: 8, C: 9})", third: "(NyanccStruct0{A: 7, B: 8, C: 9})",
		},
		{
			name: "variadic",
			source: `
#include <stdarg.h>
extern "Go" long Sum(int marker, ...) {
    va_list ap; va_start(ap, marker);
    long n = marker + va_arg(ap, int) + va_arg(ap, long);
    va_end(ap); return n;
}
`,
			call: "Sum(5, int32(6), int64(7))", first: "18", second: "18", third: "18",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			unit := TranslationUnit{Source: tc.source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}
			decl, asm, err := EmitGoAssemblyPackage(unit, compile.TargetSpec{}, "main", nil)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			sums, err := os.ReadFile("go.sum")
			if err != nil {
				t.Fatal(err)
			}
			files := map[string]string{
				"go.mod":                               "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
				"go.sum":                               string(sums),
				"z_generated.go":                       decl,
				"z_generated_" + runtime.GOARCH + ".s": asm,
				"a_early.go":                           "package main\nvar first = " + tc.call + "\nvar second = first\nfunc init() { second = " + tc.call + " }\n",
				"main.go":                              "package main\nfunc main() { if first != " + tc.first + " || second != " + tc.second + " || " + tc.call + " != " + tc.third + " { panic(\"package initialization\") } }\n",
			}
			for name, content := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "run", ".")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+runtime.GOARCH)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("run generated Go bindings: %v\n%s", err, output)
			}
		})
	}
}

func TestSysoPackageEarlyInitialization(t *testing.T) {
	const source = `
#include <stdarg.h>
#include <string.h>
static long count = 7;
static thread_local long value = 30;
static size_t (*measure)(const char *) = strlen;
extern "Go" long Next(void) { return ++count + value + measure("abcd"); }
struct Big { long a, b, c; };
extern "Go" struct Big Make(long n) {
    return (struct Big){n, n + 1, n + 2};
}
extern "Go" long Sum(int marker, ...) {
    va_list ap; va_start(ap, marker);
    long n = marker + va_arg(ap, int) + va_arg(ap, long);
    va_end(ap); return n;
}
`
	dir := t.TempDir()
	native := filepath.Join(dir, "native")
	unit := TranslationUnit{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}
	if err := EmitSysoPackage(t.Context(), unit, compile.TargetSpec{}, SysoOptions{Output: native, Package: "native", Sysroot: sysoTestSysroot(t)}); err != nil {
		t.Fatal(err)
	}
	const early = `package native
var First = Next()
var Aggregate = Make(7)
var Variadic = Sum(5, int32(6), int64(7))
var Second int64
func init() { Second = Next() }
`
	if err := os.WriteFile(filepath.Join(native, "a_early.go"), []byte(early), 0600); err != nil {
		t.Fatal(err)
	}
	const main = `package main
import "fixture/native"
func main() {
    if native.First != 42 || native.Second != 43 || native.Next() != 44 { panic("package initialization") }
    if native.Aggregate != (native.NyanccStruct0{A: 7, B: 8, C: 9}) || native.Variadic != 18 { panic("ABI adapters") }
}
`
	runSysoCaller(t, dir, main)
}
