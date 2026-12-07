//go:build linux && (amd64 || arm64)

package nyancc

import "testing"

func TestEmitGoVariadicBindings(t *testing.T) {
	const source = `
#include <stdarg.h>
static int calls;
extern "Go" int CallCount(void) { return calls; }
extern "Go" double Mixed(double fixed, int marker, ...) {
    ++calls;
    va_list ap; va_start(ap, marker);
    int a = va_arg(ap, int);
    int b = va_arg(ap, int);
    int c = va_arg(ap, int);
    int d = va_arg(ap, int);
    int e = va_arg(ap, int);
    double x = va_arg(ap, double);
    double y = va_arg(ap, double);
    va_end(ap);
    return fixed + marker + a + b + c + d + e + x + y;
}
extern "Go" long Typed(int marker, ...) {
    ++calls;
    va_list ap; va_start(ap, marker);
    int a = va_arg(ap, int);
    unsigned int b = va_arg(ap, unsigned int);
    long c = va_arg(ap, long);
    unsigned long d = va_arg(ap, unsigned long);
    unsigned long e = va_arg(ap, unsigned long);
    va_end(ap);
    return marker + a + b + c + d + e;
}
extern "Go" int Sum(int n, ...) {
    ++calls;
    va_list ap; va_start(ap, n);
    int result = 0;
    for (int i = 0; i < n; ++i) result += va_arg(ap, int);
    va_end(ap);
    return result;
}
extern "Go" int Complex(int padding, bool short_first, ...) {
    va_list ap; va_start(ap);
    for (int i = 0; i < padding; ++i)
        if (va_arg(ap, double) != i + 0.5) return 1;
    double _Complex a;
    float _Complex b;
    double x;
    if (short_first) {
        b = va_arg(ap, float _Complex);
        x = va_arg(ap, double);
        a = va_arg(ap, double _Complex);
    } else {
        a = va_arg(ap, double _Complex);
        x = va_arg(ap, double);
        b = va_arg(ap, float _Complex);
    }
    int n = va_arg(ap, int);
    va_end(ap);
    if (a != __nyancc_cmplx(1.25, -3.5)) return 2;
    if (x != -2.75) return 3;
    if (b != __nyancc_cmplxf(-4.5f, 5.25f)) return 4;
    return n == -10 ? 0 : 5;
}
`
	const caller = `package main
import "fixture/native"
func mustPanic(f func()) {
    defer func() { if recover() == nil { panic("expected panic") } }()
    f()
}
func main() {
    got := native.Mixed(0.5, 1, true, int8(-2), uint8(3), int16(-4), uint16(5), float32(1.5), float64(2))
    if got != 8 { panic(got) }
    if native.Typed(1, int32(-2), uint32(3), int64(-4), uint64(5), uintptr(6)) != 9 { panic("typed arguments") }
    if native.Sum(0) != 0 { panic("empty variadic tail") }
    args := make([]any, 126)
    for i := range args { args[i] = int32(1) }
    if native.Sum(126, args...) != 126 { panic("127-argument call") }
    long, short := complex(1.25, -3.5), complex64(complex(-4.5, 5.25))
    for _, padding := range []int{0, 6, 7, 8} {
        fp := make([]any, padding)
        for i := range fp { fp[i] = float64(i) + 0.5 }
        if n := native.Complex(int32(padding), false, append(fp, long, float32(-2.75), short, int8(-10))...); n != 0 { panic(n) }
        if n := native.Complex(int32(padding), true, append(fp, short, float32(-2.75), long, int8(-10))...); n != 0 { panic(n) }
    }
    count := native.CallCount()
    mustPanic(func() { native.Sum(1, "unsupported") })
    mustPanic(func() { native.Sum(1, nil) })
    if native.CallCount() != count { panic("rejected call entered C") }
}
`
	checkGeneratedGoBindings(t, source, caller)
}
