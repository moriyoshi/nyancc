//go:build linux

package nyancc

import (
	"bytes"
	"math"
	"runtime"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestARM64VariadicRecordPassedToLibc(t *testing.T) {
	if runtime.GOARCH != "arm64" {
		t.Skip("requires Linux arm64 AAPCS64 va_list")
	}
	requireJITHost(t)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	vsnprintf, err := purego.Dlsym(libc, "vsnprintf")
	if err != nil {
		t.Fatal(err)
	}
	const source = `
#include <stddef.h>
#include <stdarg.h>
int vsnprintf(char * restrict, size_t, const char * restrict, va_list);
int format(char *out, const char *fmt, ...) {
    va_list ap;
    va_start(ap);
    int n = vsnprintf(out, 128, fmt, ap);
    va_end(ap);
    return n;
}
`
	format := append([]byte("%d %.1f %d %.1f %d %.1f %d %.1f %d %.1f %d %.1f %d %.1f %d %.1f %d %.1f %d %.1f"), 0)
	const want = "1 1.5 2 2.5 3 3.5 4 4.5 5 5.5 6 6.5 7 7.5 8 8.5 9 9.5 10 10.5"
	var args []VariadicArgument
	var nativeArgs []any
	for i := 1; i <= 10; i++ {
		args = append(args, VariadicArgument{Word: uintptr(i)})
		nativeArgs = append(nativeArgs, int32(i))
		f := float64(i) + 0.5
		args = append(args, VariadicArgument{Word: uintptr(math.Float64bits(f)), Float64: true})
		nativeArgs = append(nativeArgs, f)
	}
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.flavor, NativeSymbols{Functions: map[string]uintptr{"vsnprintf": vsnprintf}})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			check := func(out []byte, n uintptr) {
				t.Helper()
				if n != uintptr(len(want)) || !bytes.Equal(out[:len(want)+1], append([]byte(want), 0)) {
					t.Fatalf("format = %d, %q; want %d, %q", n, out[:len(want)+1], len(want), want)
				}
			}
			t.Run("packed", func(t *testing.T) {
				out := make([]byte, 128)
				var pin runtime.Pinner
				pin.Pin(&out[0])
				pin.Pin(&format[0])
				defer pin.Unpin()
				n, err := p.CallVariadic("format", []uintptr{uintptr(unsafe.Pointer(&out[0])), uintptr(unsafe.Pointer(&format[0]))}, args...)
				if err != nil {
					t.Fatal(err)
				}
				check(out, n)
			})
			t.Run("native", func(t *testing.T) {
				address, err := p.native.codes["format"].EntryAddress()
				if err != nil {
					t.Fatal(err)
				}
				var call func(*byte, *byte, ...any) int32
				purego.RegisterFunc(&call, address)
				out := make([]byte, 128)
				n := call(&out[0], &format[0], nativeArgs...)
				check(out, uintptr(n))
				runtime.KeepAlive(p)
			})
		})
	}
}
