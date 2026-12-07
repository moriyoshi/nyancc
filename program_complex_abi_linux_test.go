//go:build linux && (amd64 || arm64)

package nyancc

import (
	"bytes"
	"encoding/binary"
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestComplexNativeABI(t *testing.T) {
	requireJITHost(t)
	lib, err := purego.Dlopen("libm.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libm unavailable: %v", err)
	}
	defer purego.Dlclose(lib)
	symbols := make(map[string]uintptr)
	for _, name := range []string{"conjf", "conj", "conjl", "cabsf"} {
		symbols[name], err = purego.Dlsym(lib, name)
		if err != nil {
			t.Fatal(err)
		}
	}
	const source = `
#include <stdarg.h>
extern float _Complex conjf(float _Complex);
extern double _Complex conj(double _Complex);
extern long double _Complex conjl(long double _Complex);
extern float cabsf(float _Complex);
float _Complex native_f(float _Complex z) { return conjf(z); }
double _Complex native_d(double _Complex z) { return conj(z); }
long double _Complex native_l(long double _Complex z) { return conjl(z); }
float native_abs(float _Complex z) { return cabsf(z); }
double _Complex read_var(int n, ...) {
    va_list ap; va_start(ap);
    double _Complex z = va_arg(ap, double _Complex);
    va_end(ap); return z;
}
long double _Complex read_var_l(int n, ...) {
    va_list ap; va_start(ap);
    long double _Complex z = va_arg(ap, long double _Complex);
    va_end(ap); return z;
}
double _Complex var_d(double _Complex z) { return read_var(0, z); }
long double _Complex var_l(long double _Complex z) { return read_var_l(0, z); }
`
	floatBytes := func(x, y float32) []byte {
		b := make([]byte, 8)
		binary.LittleEndian.PutUint32(b, math.Float32bits(x))
		binary.LittleEndian.PutUint32(b[4:], math.Float32bits(y))
		return b
	}
	doubleBytes := func(x, y float64) []byte {
		b := make([]byte, 16)
		binary.LittleEndian.PutUint64(b, math.Float64bits(x))
		binary.LittleEndian.PutUint64(b[8:], math.Float64bits(y))
		return b
	}
	longBytes := func(x, y string) []byte {
		b := make([]byte, 32)
		for i, s := range []string{x, y} {
			negative := strings.HasPrefix(s, "-")
			s = strings.TrimPrefix(s, "-")
			w, err := frontend.ParseLongDoubleLiteral(frontend.PpToken{Kind: frontend.PpNumber, Text: s}, frontend.HostTarget())
			if err != nil {
				t.Fatal(err)
			}
			if negative {
				w[1] ^= longDoubleSign(runtime.GOARCH)
			}
			binary.LittleEndian.PutUint64(b[i*16:], w[0])
			binary.LittleEndian.PutUint64(b[i*16+8:], w[1])
		}
		return b
	}
	for _, entry := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(entry.name, func(t *testing.T) {
			p, err := CompileProgramWithSymbols([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, entry.flavor, NativeSymbols{Functions: symbols})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			for _, tc := range []struct {
				name        string
				input, want []byte
			}{
				{"native_f", floatBytes(3, 4), floatBytes(3, -4)},
				{"native_d", doubleBytes(3, 4), doubleBytes(3, -4)},
				{"native_l", longBytes("3.0L", "4.0L"), longBytes("3.0L", "-4.0L")},
				{"var_d", doubleBytes(3, 4), doubleBytes(3, 4)},
				{"var_l", longBytes("3.0L", "4.0L"), longBytes("3.0L", "4.0L")},
			} {
				t.Run(tc.name, func(t *testing.T) {
					got := make([]byte, len(tc.want))
					_, err := p.CallWithRecords(tc.name, got, []RecordCallArgument{{Record: tc.input}})
					if err != nil || !bytes.Equal(got, tc.want) {
						t.Fatalf("got %x, %v; want %x", got, err, tc.want)
					}
				})
			}
			got, err := p.CallWithRecords("native_abs", nil, []RecordCallArgument{{Record: floatBytes(3, 4)}})
			if err != nil || math.Float32frombits(uint32(got)) != 5 {
				t.Fatalf("native_abs = %g, %v", math.Float32frombits(uint32(got)), err)
			}
		})
	}
}
