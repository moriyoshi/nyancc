//go:build linux && (amd64 || arm64)

package nyancc

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/moriyoshi/bao/linuxelf"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestSysoAggregateRoundTrip(t *testing.T) {
	sysroot := os.Getenv("QEMU_LD_PREFIX")
	if sysroot == "" {
		sysroot = "/"
	}
	if err := linuxelf.ValidateSysrootTarget(sysroot, runtime.GOARCH); err != nil {
		t.Skipf("Bao target sysroot unavailable: %v", err)
	}
	dir := t.TempDir()
	src := `
struct integers { long a; int b; };
struct floats { double a; double b; };
extern "Go" struct integers AInteger(struct integers x) { x.a += 7; x.b -= 3; return x; }
extern "Go" struct floats BFloat(struct floats x) { x.a *= 2; x.b += 1.5; return x; }
`
	main := `package main
import "fixture/native"
func main() {
 a := native.AInteger(native.NyanccStruct0{A: 20, B: 9})
 if a.A != 27 || a.B != 6 { panic("integer struct") }
 b := native.BFloat(native.NyanccStruct1{A: 1.25, B: 2.5})
 if b.A != 2.5 || b.B != 4 { panic("float struct") }
`
	if runtime.GOARCH == "amd64" {
		src += `
struct mixed { long a; double b; };
struct padded { char a; long b; };
extern "Go" struct mixed CMixed(struct mixed x) { x.a += 5; x.b *= 3; return x; }
extern "Go" struct padded DPadded(struct padded x) { x.a += 2; x.b += 17; return x; }
`
		main += `c := native.CMixed(native.NyanccStruct2{A: 4, B: 2.25}); if c.A != 9 || c.B != 6.75 { panic("mixed struct") }
d := native.DPadded(native.NyanccStruct3{A: 4, B: 100}); if d.A != 6 || d.B != 117 { panic("padded struct") }
`
	}
	if runtime.GOARCH == "arm64" {
		src += `
struct hfa { double a; double b; double c; };
extern "Go" struct hfa CHfa(struct hfa x) { x.a += 1; x.b *= 2; x.c -= 3; return x; }
struct f4 { float a; float b; float c; float d; };
extern "Go" struct f4 DFloat4(struct f4 x) { x.a += 1; x.b += 2; x.c += 3; x.d += 4; return x; }
`
		main += `c := native.CHfa(native.NyanccStruct2{A: 1.5, B: 2.5, C: 7}); if c.A != 2.5 || c.B != 5 || c.C != 4 { panic("large HFA") }
d := native.DFloat4(native.NyanccStruct3{A: 1, B: 2, C: 3, D: 4}); if d.A != 2 || d.B != 4 || d.C != 6 || d.D != 8 { panic("four float HFA") }
`
	}
	main += "}\n"
	if err := EmitSysoPackage(t.Context(), TranslationUnit{Source: src}, compile.TargetSpec{}, SysoOptions{Output: filepath.Join(dir, "native"), Package: "native", Sysroot: sysroot}); err != nil {
		t.Fatal(err)
	}
	sums, err := os.ReadFile("go.sum")
	if err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{"go.mod": "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n", "go.sum": string(sums), "main.go": main} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "run", "-mod=mod", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+runtime.GOARCH)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("run aggregate bindings: %v\n%s", err, output)
	}
}

func TestGoBindingsOveralignedRecord(t *testing.T) {
	const source = `
#include <stdarg.h>
struct cell { unsigned char tag; alignas(32) int value; unsigned char tail; };
struct group { unsigned char before; struct cell cells[2]; alignas(64) double total; };
static_assert(sizeof(struct cell) == 64);
static_assert(sizeof(struct group) == 256);
extern "Go" int Read(struct group fixed, ...) {
    va_list args;
    va_start(args);
    struct group tail = va_arg(args, struct group);
    va_end(args);
    return fixed.cells[0].value + tail.cells[1].value + tail.cells[1].tail;
}
extern "Go" struct group Update(struct group input) {
    input.before += 1;
    input.cells[0].tag += 2;
    input.cells[0].value += 3;
    input.cells[1].value += 4;
    input.cells[1].tail += 5;
    input.total += 0.5;
    return input;
}
`
	dir := emitRecordBindings(t, source)
	runSysoCaller(t, dir, `package main
import (
    "fixture/assembled"
    "fixture/native"
    "unsafe"
)
func main() {
    in := native.NyanccStruct1{
        Before: 10, Cells: [2]native.NyanccStruct0{{Tag: 11, Value: 12}, {Value: 13, Tail: 14}}, Total: 15,
    }
    if unsafe.Sizeof(in) != 256 || unsafe.Offsetof(in.Cells) != 32 || unsafe.Offsetof(in.Total) != 192 ||
        unsafe.Sizeof(in.Cells[0]) != 64 || unsafe.Offsetof(in.Cells[0].Value) != 32 {
        panic("incorrect carrier layout")
    }
    want := native.NyanccStruct1{
        Before: 11, Cells: [2]native.NyanccStruct0{{Tag: 13, Value: 15}, {Value: 17, Tail: 19}}, Total: 15.5,
    }
    if native.Update(in) != want { panic("incorrect Bao result") }
    if native.Read(in, want) != 48 { panic("incorrect Bao variadic arguments") }
    assemblyIn := assembled.NyanccStruct1{
        Before: in.Before, Cells: [2]assembled.NyanccStruct0{
            {Tag: 11, Value: 12}, {Value: 13, Tail: 14},
        }, Total: in.Total,
    }
    assemblyWant := assembled.NyanccStruct1{
        Before: 11, Cells: [2]assembled.NyanccStruct0{{Tag: 13, Value: 15}, {Value: 17, Tail: 19}}, Total: 15.5,
    }
    if assembled.Update(assemblyIn) != assemblyWant { panic("incorrect assembly result") }
    if assembled.Read(assemblyIn, assemblyWant) != 48 { panic("incorrect assembly variadic arguments") }
}
`)
}

func TestGoBindingsAtomicMembers(t *testing.T) {
	const source = `
#include <stdarg.h>
struct pair { int first, second; };
struct message {
    unsigned char tag;
    _Atomic(struct pair) pair;
    int id;
    _Atomic(double _Complex) samples[2];
    _Atomic int counts[2];
    _Atomic double scale;
};
static_assert(sizeof(struct message) == 80);
static_assert(alignof(struct message) == 16);
extern "Go" int Read(int bias, ...) {
    va_list args;
    va_start(args);
    struct message m = va_arg(args, struct message);
    va_end(args);
    return bias + m.id + m.counts[1];
}
extern "Go" struct message Update(struct message m) {
    m.tag += 2;
    m.counts[1] += 3;
    m.scale *= 2;
    return m;
}
`
	dir := emitRecordBindings(t, source)
	runSysoCaller(t, dir, `package main
import (
    "fixture/assembled"
    "fixture/native"
    "unsafe"
)
func main() {
    in := native.NyanccStruct1{
        Tag: 7, Pair: native.NyanccStruct0{First: 17, Second: 19}, Id: 23,
        Samples: [2]complex128{1 + 2i, 3 + 4i}, Counts: [2]int32{29, 31}, Scale: 2.25,
    }
    if unsafe.Sizeof(in) != 80 || unsafe.Offsetof(in.Pair) != 8 || unsafe.Offsetof(in.Samples) != 32 ||
        unsafe.Offsetof(in.Counts) != 64 || unsafe.Offsetof(in.Scale) != 72 {
        panic("incorrect atomic member layout")
    }
    want := in
    want.Tag, want.Counts[1], want.Scale = 9, 34, 4.5
    if native.Update(in) != want || native.Read(5, want) != 62 { panic("incorrect Bao atomic record") }

    assemblyIn := assembled.NyanccStruct1{
        Tag: in.Tag, Pair: assembled.NyanccStruct0{First: in.Pair.First, Second: in.Pair.Second}, Id: in.Id,
        Samples: in.Samples, Counts: in.Counts, Scale: in.Scale,
    }
    assemblyWant := assemblyIn
    assemblyWant.Tag, assemblyWant.Counts, assemblyWant.Scale = want.Tag, want.Counts, want.Scale
    if assembled.Update(assemblyIn) != assemblyWant || assembled.Read(5, assemblyWant) != 62 {
        panic("incorrect assembly atomic record")
    }
}
`)
}

func emitRecordBindings(t *testing.T, source string) string {
	t.Helper()
	sysroot := sysoTestSysroot(t)
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	dir := t.TempDir()
	options := SysoOptions{Output: filepath.Join(dir, "native"), Package: "native", Sysroot: sysroot}
	if err := EmitSysoPackage(t.Context(), unit, compile.TargetSpec{}, options); err != nil {
		t.Fatal(err)
	}
	decl, assembly, err := EmitGoAssemblyPackage(unit, compile.TargetSpec{}, "assembled", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "assembled"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, contents := range map[string]string{"entry.go": decl, "entry.s": assembly} {
		if err := os.WriteFile(filepath.Join(dir, "assembled", name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
