//go:build linux

package nyancc

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestVariadicLongDoubleTransport(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	const source = `
#include <stdarg.h>
struct wrapped { long double x; };
void receive(long double *out, struct wrapped *wrapped_out, ...) {
 va_list ap; va_start(ap);
 *out = va_arg(ap, long double);
 *wrapped_out = va_arg(ap, struct wrapped);
 va_end(ap);
}
void call_receive(long double *in, long double *out, struct wrapped *wrapped_out) {
 struct wrapped w; w.x = *in;
 receive(out, wrapped_out, *in, w);
}
`
	p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var in, out, wrapped [16]byte
	var pin runtime.Pinner
	pin.Pin(&in)
	pin.Pin(&out)
	pin.Pin(&wrapped)
	defer pin.Unpin()
	// Valid encodings with nonzero upper and lower words on each architecture.
	if runtime.GOARCH == "amd64" {
		copy(in[:], []byte{1, 2, 3, 4, 5, 6, 7, 0x80, 0xff, 0x3f})
	} else {
		copy(in[:], []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 0xff, 0x3f})
	}
	_, err = p.Call("call_receive", uintptr(unsafe.Pointer(&in)), uintptr(unsafe.Pointer(&out)), uintptr(unsafe.Pointer(&wrapped)))
	if err != nil {
		t.Fatal(err)
	}
	n := 16
	if runtime.GOARCH == "amd64" {
		n = 10
	}
	if !bytes.Equal(out[:n], in[:n]) || !bytes.Equal(wrapped[:n], in[:n]) {
		t.Fatalf("input %x, scalar %x, aggregate %x", in, out, wrapped)
	}
	runtime.KeepAlive(&in)
	runtime.KeepAlive(&out)
	runtime.KeepAlive(&wrapped)
}

func TestLongDoubleLibcInterop(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	snprintf, err := purego.Dlsym(libc, "snprintf")
	if err != nil {
		t.Fatal(err)
	}
	vsnprintf, err := purego.Dlsym(libc, "vsnprintf")
	if err != nil {
		t.Fatal(err)
	}
	strtold, err := purego.Dlsym(libc, "strtold")
	if err != nil {
		t.Fatal(err)
	}
	const source = `
#include <stdio.h>
#include <stdarg.h>
int vsnprintf(char * restrict, size_t, const char * restrict, va_list);
long double strtold(const char * restrict, char ** restrict);
int through_va(char *out, ...) {
 va_list ap; va_start(ap);
 int n = vsnprintf(out, 128, "%.2Lf %.2Lf %.2Lf %.2Lf %.2Lf %.2Lf %.2Lf %.2Lf %.2Lf", ap);
 va_end(ap); return n;
}
int direct(char *out) {
 return snprintf(out, 128, "%.2Lf %.2Lf %.2Lf %.2Lf %.2Lf %.2Lf %.2Lf %.2Lf %.2Lf", 1.25L, 2.5L, 3.75L, 4.0L, 5.0L, 6.0L, 7.0L, 8.0L, 9.0L);
}
int forward(char *out) {
 return through_va(out, 1.25L, 2.5L, 3.75L, 4.0L, 5.0L, 6.0L, 7.0L, 8.0L, 9.0L);
}
long double parse(void) { return strtold("0x1.0000000000000002p0", 0); }
`
	symbols := NativeSymbols{Functions: map[string]uintptr{"snprintf": snprintf, "vsnprintf": vsnprintf, "strtold": strtold}}
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor, symbols)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"direct", "forward"} {
			var out [128]byte
			var pin runtime.Pinner
			pin.Pin(&out)
			n, err := p.Call(name, uintptr(unsafe.Pointer(&out[0])))
			pin.Unpin()
			want := "1.25 2.50 3.75 4.00 5.00 6.00 7.00 8.00 9.00"
			if err != nil || n != uintptr(len(want)) || string(out[:len(want)]) != want {
				t.Errorf("%s flavor %v: %d %q: %v", name, flavor, n, out[:len(want)], err)
			}
			runtime.KeepAlive(&out)
		}
		var output [16]byte
		_, err = p.CallWithRecords("parse", output[:], nil)
		got := [2]uint64{binary.LittleEndian.Uint64(output[:]), binary.LittleEndian.Uint64(output[8:])}
		want := [2]uint64{1 << 49, 0x3fff000000000000}
		if runtime.GOARCH == "amd64" {
			want = [2]uint64{0x8000000000000001, 0x3fff}
		}
		if err != nil || got != want {
			t.Errorf("strtold result with flavor %v = %x, %v, want %x", flavor, got, err, want)
		}
		p.Close()
	}
}
