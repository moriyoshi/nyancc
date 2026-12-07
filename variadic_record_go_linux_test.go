//go:build linux && (amd64 || arm64)

package nyancc

import "testing"

func TestVariadicRecordGoBindings(t *testing.T) {
	// The fixed signatures register the carriers in a predictable order. The
	// mixed record uses both integer and floating-point register classes; Big
	// exceeds 16 bytes and is passed indirectly on AArch64.
	const source = `
#include <stdarg.h>
struct Mixed { long a; double b; };
struct Big { long a; double b; long c; };
union Aligned { alignas(32) unsigned long word; unsigned char raw[32]; };
extern "Go" struct Mixed AIdentity(struct Mixed x) { return x; }
extern "Go" struct Big BIdentity(struct Big x) { return x; }
extern "Go" int NyanccStruct2(void) { return 2; }
static unsigned long read_aligned(va_list *args) {
    union Aligned value = va_arg(*args, union Aligned);
    return value.word;
}
extern "Go" int CheckRecords(int gp, int fp, ...) {
    va_list ap;
    va_start(ap);
    for (int i = 0; i < gp; ++i)
        if (va_arg(ap, long) != 100 + i) return 1;
    for (int i = 0; i < fp; ++i)
        if (va_arg(ap, double) != i + 0.5) return 2;
    int before = va_arg(ap, int);
    struct Mixed first = va_arg(ap, struct Mixed);
    long middle = va_arg(ap, long);
    struct Big big = va_arg(ap, struct Big);
    double after = va_arg(ap, double);
    unsigned long word = read_aligned(&ap);
    struct Mixed second = va_arg(ap, struct Mixed);
    int end = va_arg(ap, int);
    va_end(ap);
    if (before != -7 || middle != 1234 || after != 9.25 || end != -11) return 3;
    if (first.a != 17 || first.b != 2.5) return 4;
    if (big.a != -30 || big.b != 6.75 || big.c != 81) return 5;
    if (second.a != -42 || second.b != -1.25) return 6;
    if (word != 0x0102030405060708UL) return 7;
    return 0;
}
`
	const caller = `package main
import (
    "encoding/binary"
    "fixture/native"
)
func main() {
    first := native.NyanccStruct0{A: 17, B: 2.5}
    big := native.NyanccStruct1{A: -30, B: 6.75, C: 81}
    second := native.NyanccStruct0{A: -42, B: -1.25}
    if native.NyanccStruct2() != 2 { panic("export name") }
    var aligned native.NyanccStruct3
    binary.LittleEndian.PutUint64(aligned[:], 0x0102030405060708)
    for _, gp := range []int{0, 4, 5, 6, 8} {
        for _, fp := range []int{0, 7, 8, 9} {
            var args []any
            for i := 0; i < gp; i++ { args = append(args, int64(100 + i)) }
            for i := 0; i < fp; i++ { args = append(args, float64(i) + 0.5) }
            args = append(args, int8(-7), first, int64(1234), big, float64(9.25), aligned, second, int8(-11))
            if n := native.CheckRecords(int32(gp), int32(fp), args...); n != 0 { panic(n) }
            if first != (native.NyanccStruct0{A: 17, B: 2.5}) || big != (native.NyanccStruct1{A: -30, B: 6.75, C: 81}) { panic("argument changed") }
        }
    }
}
`
	checkGeneratedGoBindings(t, source, caller)
}
