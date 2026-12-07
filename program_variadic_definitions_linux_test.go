//go:build linux

package nyancc

import (
	"math"
	"runtime"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileVariadicDefinitions(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("variadic definitions require Linux amd64 or arm64")
	}
	const source = `
#include <stdarg.h>
static int next_int(va_list *ap) { return va_arg(*ap, int); }
double mixed(float scale, int base, ...) {
    va_list ap;
    va_start(ap);
    int x = next_int(&ap);
    double y = va_arg(ap, double);
    va_list copy;
    va_copy(copy, ap);
    long z = va_arg(ap, long);
    long check = va_arg(copy, long);
    va_end(copy);
    va_end(ap);
    return z == check ? scale + base + x + y + z : -1;
}
int direct(void) { return mixed(2.0f, 10, (short)4, 2.0f, 24L); }
double overflow(...) {
    va_list ap;
    va_start(ap);
    int sum = 0;
    for (int i = 0; i < 10; i++) sum += va_arg(ap, int);
    double a = va_arg(ap, double);
    double b = va_arg(ap, double);
    va_end(ap);
    return sum + a + b;
}
double floating_overflow(int fixed, ...) {
    va_list ap;
    va_start(ap);
    double sum = fixed;
    for (int i = 0; i < 10; i++) sum += va_arg(ap, double);
    va_end(ap);
    return sum;
}
int named_only(int value, ...) { return value; }
long named_spill(long a, long b, long c, long d, long e, long f, long g, long h, long i, double scale, ...) {
    va_list ap;
    va_start(ap);
    long extra = va_arg(ap, long);
    double x = va_arg(ap, double);
    va_end(ap);
    return a + i + extra + (long)(scale + x);
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
			p, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "direct", 42)
			assertProgramResult(t, p, "named_only", 42, 42)
			var words []VariadicArgument
			var nativeArgs []any
			for i := 1; i <= 10; i++ {
				words = append(words, VariadicArgument{Word: uintptr(i)})
				nativeArgs = append(nativeArgs, int32(i))
			}
			for _, f := range []float64{1.25, 2.5} {
				words = append(words, VariadicArgument{Word: uintptr(math.Float64bits(f)), Float64: true})
				nativeArgs = append(nativeArgs, f)
			}
			checkDouble := func(name string, want float64, fixed []uintptr, extra []VariadicArgument) {
				t.Helper()
				word, err := p.CallVariadic(name, fixed, extra...)
				if got := math.Float64frombits(uint64(word)); err != nil || got != want {
					t.Fatalf("CallVariadic(%q) = %g, %v; want %g", name, got, err, want)
				}
			}
			checkDouble("overflow", 58.75, nil, words)
			checkDouble("mixed", 42, []uintptr{uintptr(math.Float32bits(2)), 10}, []VariadicArgument{
				{Word: 4}, {Word: uintptr(math.Float64bits(2)), Float64: true}, {Word: 24},
			})
			floats := make([]VariadicArgument, 10)
			for i := range floats {
				floats[i] = VariadicArgument{Word: uintptr(math.Float64bits(float64(i) + 0.5)), Float64: true}
			}
			checkDouble("floating_overflow", 52, []uintptr{2}, floats)

			// Exercise actual C register and stack argument passing as well as
			// the packed entry API. The linked C entry is present in both modes.
			address, err := p.native.codes["overflow"].EntryAddress()
			if err != nil {
				t.Fatal(err)
			}
			var native func(...any) float64
			purego.RegisterFunc(&native, address)
			if got := native(nativeArgs...); got != 58.75 {
				t.Fatalf("native C overflow = %g; want 58.75", got)
			}
			address, err = p.native.codes["named_spill"].EntryAddress()
			if err != nil {
				t.Fatal(err)
			}
			var namedSpill func(...any) int64
			purego.RegisterFunc(&namedSpill, address)
			if got := namedSpill(int64(1), int64(2), int64(3), int64(4), int64(5), int64(6), int64(7), int64(8), int64(9), 3.0, int64(24), 5.0); got != 42 {
				t.Fatalf("native C named spill = %d; want 42", got)
			}
			runtime.KeepAlive(p)
		})
	}
}

func TestBitIntVariadicArguments(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("variadic definitions require Linux amd64 or arm64")
	}
	const source = `
#include <stdarg.h>
int read_bits(int n, ...) {
    va_list ap;
    va_start(ap);
    int sum = 0;
    for (int i = 0; i < n; i++) sum += va_arg(ap, signed _BitInt(13));
    unsigned _BitInt(13) last = va_arg(ap, unsigned _BitInt(13));
    va_end(ap);
    return sum + last;
}

int call_bits(void) {
    return read_bits(8, (signed _BitInt(13))-3, (signed _BitInt(13))-3,
        (signed _BitInt(13))-3, (signed _BitInt(13))-3,
        (signed _BitInt(13))-3, (signed _BitInt(13))-3,
        (signed _BitInt(13))-3, (signed _BitInt(13))-3,
        (unsigned _BitInt(13))8191);
}
`
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, p, "call_bits", 8167)
		args := make([]VariadicArgument, 9)
		for i := 0; i < 8; i++ {
			args[i].Word = 0x1ffd
		}
		args[8].Word = 8191
		got, err := p.CallVariadic("read_bits", []uintptr{8}, args...)
		if err != nil || got != 8167 {
			t.Errorf("CallVariadic = %d, %v; want 8167", got, err)
		}
		p.Close()
	}
}
