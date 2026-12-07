//go:build linux && (amd64 || arm64)

package nyancc

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/moriyoshi/bao/linuxelf"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestEmitSysoPackage(t *testing.T) {
	sysroot := sysoTestSysroot(t)
	dir := t.TempDir()
	native := filepath.Join(dir, "native")
	const source = `
static long count = 7;
static long add_state(long n) { return n + count; }
extern "Go" long next(long a, long b) { ++count; return add_state(a) + b; }
extern "Go" bool Ready(void) { return count >= 9; }
long Unmarked(void) { return count; }
`
	options := SysoOptions{Output: native, Package: "native", Sysroot: sysroot}
	if err := EmitSysoPackage(t.Context(), TranslationUnit{Source: source}, compile.TargetSpec{}, options); err != nil {
		t.Fatal(err)
	}
	checkSysoPackage(t, dir, native)
}

func TestEmitSysoPackageWithCgo(t *testing.T) {
	if os.Getenv("QEMU_LD_PREFIX") != "" {
		t.Skip("cgo test requires a native C toolchain")
	}
	goTool := filepath.Join(runtime.GOROOT(), "bin", "go")
	ccOutput, err := exec.Command(goTool, "env", "CC").Output()
	if err != nil || len(strings.Fields(string(ccOutput))) == 0 {
		t.Skipf("C compiler unavailable: %v", err)
	}
	if _, err := exec.LookPath(strings.Fields(string(ccOutput))[0]); err != nil {
		t.Skipf("C compiler unavailable: %v", err)
	}
	dir := t.TempDir()
	const source = `
#include <stdarg.h>
#include <string.h>
int main(void) { return 42; }
extern "Go" long Length(void) { return strlen("forty-two"); }
extern "Go" double Add(double x, int count, ...) {
    va_list args;
    va_start(args, count);
    for (int i = 0; i < count; ++i) x += va_arg(args, double);
    va_end(args);
    return x;
}
`
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	if err := EmitSysoPackage(t.Context(), unit, compile.TargetSpec{}, SysoOptions{
		Output: filepath.Join(dir, "native"), Package: "native", Sysroot: sysoTestSysroot(t),
	}); err != nil {
		t.Fatal(err)
	}
	other := TranslationUnit{Source: `extern "Go" bool CheckAnswer(int n, ...) { return n == 42; }` + "\n"}
	if err := EmitSysoPackage(t.Context(), other, compile.TargetSpec{}, SysoOptions{
		Output: filepath.Join(dir, "other"), Package: "other", Sysroot: sysoTestSysroot(t),
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "cgodep"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"go.mod":        "module fixture\n\ngo 1.26.0\n",
		"cgodep/cgo.go": "package cgodep\n/* static int answer(void) { return 42; } */\nimport \"C\"\nfunc Answer() int { return int(C.answer()) }\n",
		"main.go": `package main
import ("fixture/cgodep"; "fixture/native"; "fixture/other")
var length = native.Length()
var sum = native.Add(1.5, 2, float32(2.5), float64(38))
func main() {
    if cgodep.Answer() != 42 || length != 9 || sum != 42 || !other.CheckAnswer(42) || other.CheckAnswer(41) { panic("cgo syso integration") }
}
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(goTool, "run", "-ldflags=-linkmode=internal", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "CGO_ENABLED=1", "GOARCH="+runtime.GOARCH)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run generated Bao package with cgo: %v\n%s", err, output)
	}
}

func TestSysoPackagesIsolateNativeSymbols(t *testing.T) {
	sysroot := sysoTestSysroot(t)
	dir := t.TempDir()
	const source = `
int counter;
extern "Go" int main(void) { return ++counter; }
extern "Go" int ReadCounter(void) { return counter; }
`
	for _, image := range []string{"first", "second"} {
		parent := filepath.Join(dir, image)
		if err := os.Mkdir(parent, 0755); err != nil {
			t.Fatal(err)
		}
		options := SysoOptions{Output: filepath.Join(parent, "native"), Package: "native", Sysroot: sysroot}
		if err := EmitSysoPackage(t.Context(), TranslationUnit{Source: source}, compile.TargetSpec{}, options); err != nil {
			t.Fatal(err)
		}
	}
	runSysoCaller(t, dir, `package main
import (
    first "fixture/first/native"
    second "fixture/second/native"
)
func main() {
    if first.Main() != 1 || first.Main() != 2 || second.Main() != 1 ||
        first.ReadCounter() != 2 || second.ReadCounter() != 1 {
        panic("native globals must be independent across packages")
    }
}
`)
}

func TestEmitSysoPackageUnits(t *testing.T) {
	sysroot := sysoTestSysroot(t)
	dir := t.TempDir()
	native := filepath.Join(dir, "native")
	const first = `
extern "Go" long next(long a, long b);
extern long count;
static long add_state(long n) { return n + 100; }
extern "Go" bool Ready(void) { return count >= 9 && add_state(1) == 101; }
`
	const second = `
#include <stdlib.h>
long count = 7;
static long add_state(long n) { return n + count; }
long next(long a, long b) { ++count; return add_state(a) + b + strtol("0b101010", 0, 0) - 42; }
long Unmarked(void) { return count; }
`
	options := SysoOptions{Output: native, Package: "native", Sysroot: sysroot}
	sources := []TranslationUnit{
		{Source: first},
		{Source: second, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}},
	}
	if err := EmitSysoPackageUnits(t.Context(), sources, compile.TargetSpec{}, options); err != nil {
		t.Fatal(err)
	}
	checkSysoPackage(t, dir, native)
}

func TestEmitSysoPackageUnitsRejectsConflictingDeclarations(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "native")
	sources := []TranslationUnit{
		{Source: "extern \"Go\" int entry(int);\n", Options: SourceOptions{Name: "declare.c"}},
		{Source: "long entry(int x) { return x; }\n", Options: SourceOptions{Name: "define.c"}},
	}
	err := EmitSysoPackageUnits(t.Context(), sources, compile.TargetSpec{}, SysoOptions{Output: dir})
	if err == nil || !strings.Contains(err.Error(), `conflicting types for function "entry"`) {
		t.Fatalf("unexpected result: %v", err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("output directory exists after rejected declarations: %v", err)
	}
}

func TestEmitSysoExitCallbacks(t *testing.T) {
	dir := t.TempDir()
	const source = `
#include <stdlib.h>
long write(int, const void *, size_t);
static void first(void) { write(1, "A", 1); }
static void second(void) { write(1, "B", 1); }
static void quick_first(void) { write(1, "1", 1); }
static void quick_second(void) { write(1, "2", 1); }
extern "Go" int Install(void) {
    return atexit(first) || atexit(second) || at_quick_exit(quick_first) || at_quick_exit(quick_second);
}
extern "Go" void Finish(int quick) {
    if (quick) quick_exit(23);
    exit(19);
}
`
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	options := SysoOptions{Output: filepath.Join(dir, "native"), Sysroot: sysoTestSysroot(t)}
	if err := EmitSysoPackage(t.Context(), unit, compile.TargetSpec{}, options); err != nil {
		t.Fatal(err)
	}
	writeSysoCaller(t, dir, `package main
import ("fixture/native"; "os")
func main() {
    if native.Install() != 0 { panic("failed to register callbacks") }
    native.Finish(int32(len(os.Args) - 1))
}
`)
	binary := filepath.Join(dir, "caller")
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-mod=mod", "-o", binary, ".")
	build.Dir, build.Env = dir, append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+runtime.GOARCH)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build generated Bao package: %v\n%s", err, output)
	}
	for _, tc := range []struct {
		name, output string
		args         []string
		status       int
	}{
		{"normal", "BA", nil, 19},
		{"quick", "21", []string{"quick"}, 23},
	} {
		t.Run(tc.name, func(t *testing.T) {
			output, err := exec.Command(binary, tc.args...).CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != tc.status || string(output) != tc.output {
				t.Fatalf("exit = %v, output = %q, want status %d and output %q", err, output, tc.status, tc.output)
			}
		})
	}
}

func TestEmitSysoWideAtomics(t *testing.T) {
	sysroot := sysoTestSysroot(t)
	libraries, err := linuxelf.SearchableLibraries(sysroot, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(libraries, "libatomic.so.1") {
		t.Skip("target sysroot does not have libatomic.so.1")
	}
	const source = `
#include <stdatomic.h>
struct Pair { long a, b; };
static _Atomic(struct Pair) cell;
extern "Go" long Fill(long a, long b) {
    struct Pair value = {a, b};
    atomic_store(&cell, value);
    value = atomic_load(&cell);
    return value.a + value.b;
}
`
	const main = `package main
import "fixture/native"
func main() { if native.Fill(19, 23) != 42 { panic("atomic store and load") } }
`
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	for _, tc := range []struct {
		name      string
		libraries []string
	}{
		{"automatic", nil},
		{"explicit", []string{"libatomic.so.1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			options := SysoOptions{Output: filepath.Join(dir, "native"), Sysroot: sysroot, SystemLibraries: tc.libraries}
			if err := EmitSysoPackage(t.Context(), unit, compile.TargetSpec{}, options); err != nil {
				t.Fatal(err)
			}
			runSysoCaller(t, dir, main)
		})
	}
}

func sysoTestSysroot(t *testing.T) string {
	t.Helper()
	sysroot := os.Getenv("QEMU_LD_PREFIX")
	if sysroot == "" {
		sysroot = "/"
	}
	if err := linuxelf.ValidateSysrootTarget(sysroot, runtime.GOARCH); err != nil {
		t.Skipf("Bao target sysroot unavailable: %v", err)
	}
	return sysroot
}

func checkSysoPackage(t *testing.T, dir, native string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(native, "*.syso"))
	if err != nil || len(files) == 0 {
		t.Fatalf("Bao output contains no .syso files: %v", err)
	}
	generated, err := os.ReadFile(filepath.Join(native, "nyancc_entries_linux_"+runtime.GOARCH+".go"))
	if err != nil || strings.Contains(string(generated), "Unmarked") {
		t.Fatalf("invalid Go entry wrappers: %s, %v", generated, err)
	}
	const main = `package main
import "fixture/native"
func main() {
 if native.Ready() || native.Next(20, 14) != 42 || native.Next(20, 14) != 43 || !native.Ready() { panic("Nyancc syso state") }
}
`
	runSysoCaller(t, dir, main)
}

func runSysoCaller(t *testing.T, dir, main string) {
	t.Helper()
	writeSysoCaller(t, dir, main)
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "run", "-mod=mod", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+runtime.GOARCH)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run generated Bao package: %v\n%s", err, output)
	}
}

func writeSysoCaller(t *testing.T, dir, main string) {
	t.Helper()
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"go.mod":  "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
		"go.sum":  string(sums),
		"main.go": main,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
}
