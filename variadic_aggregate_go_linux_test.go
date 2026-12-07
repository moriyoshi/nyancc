//go:build linux && (amd64 || arm64)

package nyancc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/compile"
)

func TestVariadicAggregateGoBindings(t *testing.T) {
	const source = `
#include <stdarg.h>
struct Big { long a, b, c; };
extern "Go" struct Big Transform(struct Big in, int marker, ...) {
    va_list ap;
    va_start(ap, marker);
    int a = va_arg(ap, int);
    double b = va_arg(ap, double);
    int c = va_arg(ap, int);
    double d = va_arg(ap, double);
    int e = va_arg(ap, int);
    double f = va_arg(ap, double);
    int g = va_arg(ap, int);
    double h = va_arg(ap, double);
    int i = va_arg(ap, int);
    double j = va_arg(ap, double);
    int k = va_arg(ap, int);
    double l = va_arg(ap, double);
    int m = va_arg(ap, int);
    double n = va_arg(ap, double);
    int o = va_arg(ap, int);
    double p = va_arg(ap, double);
    int q = va_arg(ap, int);
    double r = va_arg(ap, double);
    va_end(ap);
    in.a += marker + a + c + e + g + i + k + m + o + q;
    in.b += (long)(b + d + f + h + j + l + n + p + r);
    in.c += in.a + in.b;
    return in;
}
extern "Go" long Check(struct Big in, int marker, ...) {
    va_list ap;
    va_start(ap, marker);
    int x = va_arg(ap, int);
    double y = va_arg(ap, double);
    va_end(ap);
    return in.a + in.b + in.c + marker + x + (long)y;
}
struct Mixed { long a; float b, c; };
extern "Go" struct Mixed Mixed(int marker, ...) {
    va_list ap;
    va_start(ap, marker);
    float b = va_arg(ap, double);
    float c = va_arg(ap, double);
    struct Mixed out = { marker, b, c };
    va_end(ap);
    return out;
}
extern "Go" long CallFromC(int marker) {
    struct Mixed out = Mixed(marker, 2.25, 3.5);
    return out.a + (long)(out.b + out.c);
}
extern "Go" double Sum(struct Big in, int count, ...) {
    va_list ap;
    va_start(ap, count);
    double sum = in.a;
    for (int i = 0; i < count; ++i) sum += va_arg(ap, double);
    va_end(ap);
    return sum;
}
extern "Go" long double Wide(void) { return 0x1.0000000000000002p0L; }
extern "Go" long double SelectWide(long double x, int marker, ...) {
    va_list ap;
    va_start(ap, marker);
    int take = va_arg(ap, int);
    va_end(ap);
    return take == marker ? x : 0.0L;
}
extern "Go" long double _Complex Pair(void) {
    return __nyancc_cmplxl(0x1.0000000000000002p0L, -0x1.0000000000000002p0L);
}
extern "Go" long double _Complex SelectPair(long double _Complex x, int marker, ...) {
    va_list ap;
    va_start(ap, marker);
    int take = va_arg(ap, int);
    va_end(ap);
    return take == marker ? x : 0.0L;
}
extern "Go" int CheckWide(int count, bool pair_first,
    long p0, long p1, long p2, long p3, long p4, long p5, long p6, ...) {
    va_list ap;
    va_start(ap);
    for (int i = 0; i < count; ++i)
        if (va_arg(ap, double) != i + 0.5) return 1;
    long double x;
    long double _Complex pair;
    long middle;
    if (pair_first) {
        pair = va_arg(ap, long double _Complex);
        middle = va_arg(ap, long);
        x = va_arg(ap, long double);
    } else {
        x = va_arg(ap, long double);
        middle = va_arg(ap, long);
        pair = va_arg(ap, long double _Complex);
    }
    double end = va_arg(ap, double);
    va_end(ap);
    if (x != Wide()) return 2;
    if (pair != Pair()) return 3;
    return middle == -3 && end == 2.75 ? 0 : 4;
}
extern "Go" _BitInt(5) AddBits(_BitInt(5) x, ...) {
    va_list ap;
    va_start(ap);
    int n = va_arg(ap, int);
    va_end(ap);
    return x + n;
}
`
	const caller = `package main
import (
    "fixture/native"
    "runtime"
)
func main() {
    input := native.NyanccStruct0{A: 10, B: 20, C: 30}
    got := native.Transform(input, 2,
        int8(-1), float32(0.5), uint8(2), float64(1.5),
        int16(-3), float32(2.5), uint16(4), float64(3.5),
        true, float32(4.5), int32(6), float64(5.5),
        int32(7), float32(6.5), int32(8), float64(7.5),
        int32(9), float32(8.5))
    if got != (native.NyanccStruct0{A: 45, B: 60, C: 135}) { panic(got) }
    if input != (native.NyanccStruct0{A: 10, B: 20, C: 30}) { panic("input changed") }
    if native.Check(got, 3, int8(-2), float32(4.5)) != 245 { panic("aggregate parameter") }
    mixed := native.Mixed(7, float32(2.25), 3.5)
    if mixed.A != 7 || mixed.B != 2.25 || mixed.C != 3.5 { panic(mixed) }
    if native.CallFromC(9) != 14 { panic("C ABI call") }
    tail := make([]any, 40)
    for i := range tail { tail[i] = float32(0.25) }
    if native.Sum(input, int32(len(tail)), tail...) != 20 { panic("floating result") }
    wide, pair := native.Wide(), native.Pair()
    if wide == ([16]byte{}) || native.SelectWide(wide, 2, uint8(2)) != wide { panic("long double") }
    if pair == ([32]byte{}) || native.SelectPair(pair, 3, uint8(3)) != pair { panic("long double complex") }
    if runtime.GOARCH == "amd64" {
        for i := 10; i < 16; i++ {
            wide[i], pair[i], pair[i+16] = 0xAA, 0xBB, 0xCC
        }
    }
    for _, count := range []int{0, 6, 7, 8} {
        fp := make([]any, count)
        for i := range fp { fp[i] = float64(i) + 0.5 }
        if n := native.CheckWide(int32(count), false, 0, 0, 0, 0, 0, 0, 0, append(fp, wide, int64(-3), pair, 2.75)...); n != 0 { panic(n) }
        if n := native.CheckWide(int32(count), true, 0, 0, 0, 0, 0, 0, 0, append(fp, pair, int64(-3), wide, 2.75)...); n != 0 { panic(n) }
    }
    if native.AddBits(31, int8(3)) != 2 { panic("bit-precise integer") }
}
`
	checkGeneratedGoBindings(t, source, caller)
}

func TestLongGoBindingParameterLists(t *testing.T) {
	// Exercise N3220's 127-parameter translation limit across both register
	// classes and the stack, then check the variadic overflow area separately.
	const count = 127
	var parameters, arguments []string
	var checks strings.Builder
	for i := 1; i <= count; i++ {
		name := fmt.Sprintf("p%d", i)
		typ := []string{"unsigned short", "double", "int"}[i%3]
		parameters = append(parameters, typ+" "+name)
		arguments = append(arguments, fmt.Sprint(i))
		fmt.Fprintf(&checks, "if (%s != %d) return -%d;\n", name, i, i)
	}
	params := strings.Join(parameters, ",\n")
	source := fmt.Sprintf(`#include <stdarg.h>
extern "Go" int Fixed(%s) {
%s
return 127;
}
extern "Go" int Variadic(%s, ...) {
%s
va_list ap;
va_start(ap);
int n = va_arg(ap, int);
double f = va_arg(ap, double);
va_end(ap);
return n == -3 && f == 2.5 ? 127 : 0;
}
`, params, checks.String(), params, checks.String())
	args := strings.Join(arguments, ", ")
	caller := fmt.Sprintf(`package main
import "fixture/native"
func main() {
    if n := native.Fixed(%s); n != 127 { panic(n) }
    if n := native.Variadic(%s, int8(-3), float32(2.5)); n != 127 { panic(n) }
}
`, args, args)
	checkGeneratedGoBindings(t, source, caller)
}

func checkGeneratedGoBindings(t *testing.T, source, caller string) {
	t.Helper()
	unit := TranslationUnit{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}
	for _, kind := range []string{"syso", "assembly"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			native := filepath.Join(dir, "native")
			if kind == "syso" {
				if err := EmitSysoPackage(t.Context(), unit, compile.TargetSpec{}, SysoOptions{Output: native, Package: "native", Sysroot: sysoTestSysroot(t)}); err != nil {
					t.Fatal(err)
				}
			} else {
				decl, asm, err := EmitGoAssemblyPackage(unit, compile.TargetSpec{}, "native", nil)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(native, 0700); err != nil {
					t.Fatal(err)
				}
				for name, content := range map[string]string{"entries.go": decl, "entries_" + runtime.GOARCH + ".s": asm} {
					if err := os.WriteFile(filepath.Join(native, name), []byte(content), 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			sums, err := os.ReadFile("go.sum")
			if err != nil {
				t.Fatal(err)
			}
			for name, content := range map[string]string{
				"go.mod": "module fixture\n\ngo 1.26.0\n\nrequire github.com/ebitengine/purego v0.12.0-alpha.2\n",
				"go.sum": string(sums), "main.go": caller,
			} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "run", "-mod=mod", ".")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0", "GOARCH="+runtime.GOARCH)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("run generated Go bindings: %v\n%s", err, output)
			}
		})
	}
}
