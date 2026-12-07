//go:build linux && (amd64 || arm64)

package nyancc

import (
	"encoding/binary"
	"math"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestComplexProgramArithmetic(t *testing.T) {
	const source = `
#include <complex.h>
static double complex stored = CMPLX(3.0, 4.0);
static float complex float_roundtrip(float complex x, float complex y) { return (x*y)/y; }
static double complex double_roundtrip(double complex x, double complex y) { return (x*y)/y; }
static long double complex long_roundtrip(long double complex x, long double complex y) { return (x*y)/y; }
int arithmetic(void) {
    float complex narrow = float_roundtrip(CMPLXF(3, 4), CMPLXF(1, 1));
    double complex middle = double_roundtrip(stored, CMPLX(1, 1));
    long double complex wide = long_roundtrip(stored, CMPLXL(1, 1));
    double complex old = middle;
    middle += 2.0;
    middle *= 3;
    return narrow == stored && old == stored && wide == stored && middle == CMPLX(15, 12)
           && (double)middle == 15 && (int)middle == 15 && (bool)middle && !CMPLX(0.0, -0.0)
           && -middle == CMPLX(-15, -12) && (1 ? middle : 1.0) == middle;
}
double complex huge_divide(double complex x) { return x / x; }
double complex overflow_product(double complex x, double complex y) { return x * y; }
float complex mixed_zero(float complex x) { return 1.0F + x; }
long double complex preserve(long double complex x) { return x * 0.5L; }
double complex project(double complex x) { return cproj(x); }
long double complex project_wide(long double complex x) { return cprojl(x); }
int library_values(void) {
    double (*imaginary)(double complex) = &cimag;
    double complex z = CMPLX(3, -4);
    return creal(z) == 3 && imaginary(z) == -4 && conj(z) == stored;
}
`
	for _, entry := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(entry.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, entry.flavor)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := p.Close(); err != nil {
					t.Error(err)
				}
			})
			assertProgramResult(t, p, "arithmetic", 1)
			assertProgramResult(t, p, "library_values", 1)

			var large, largeResult [16]byte
			binary.LittleEndian.PutUint64(large[:], math.Float64bits(0x1p700))
			binary.LittleEndian.PutUint64(large[8:], math.Float64bits(0x1p700))
			_, err = p.CallWithRecords("huge_divide", largeResult[:], []RecordCallArgument{{Record: large[:]}})
			if real := binary.LittleEndian.Uint64(largeResult[:]); err != nil || real != math.Float64bits(1) || binary.LittleEndian.Uint64(largeResult[8:])<<1 != 0 {
				t.Fatalf("huge_divide = %x, %v, want 1 + 0i", largeResult, err)
			}
			var factor [16]byte
			binary.LittleEndian.PutUint64(large[:], math.Float64bits(1e200))
			binary.LittleEndian.PutUint64(large[8:], math.Float64bits(1e199))
			binary.LittleEndian.PutUint64(factor[:], math.Float64bits(1.8e108))
			binary.LittleEndian.PutUint64(factor[8:], math.Float64bits(2e107))
			_, err = p.CallWithRecords("overflow_product", largeResult[:], []RecordCallArgument{{Record: large[:]}, {Record: factor[:]}})
			r := math.Float64frombits(binary.LittleEndian.Uint64(largeResult[:]))
			i := math.Float64frombits(binary.LittleEndian.Uint64(largeResult[8:]))
			if err != nil || !(math.Abs(r/1.78e308-1) < 1e-15 && math.Abs(i/3.8e307-1) < 1e-15) {
				t.Fatalf("overflow_product = %g + %gi, %v, want representable components", r, i, err)
			}

			var zero, zeroResult [8]byte
			binary.LittleEndian.PutUint32(zero[4:], 1<<31)
			_, err = p.CallWithRecords("mixed_zero", zeroResult[:], []RecordCallArgument{{Record: zero[:]}})
			if err != nil || binary.LittleEndian.Uint32(zeroResult[:]) != math.Float32bits(1) || binary.LittleEndian.Uint32(zeroResult[4:]) != 1<<31 {
				t.Fatalf("mixed_zero = %x, %v, want 1 with negative imaginary zero", zeroResult, err)
			}

			var precise, preciseResult [32]byte
			store := func(dst []byte, spelling string) {
				t.Helper()
				words, err := frontend.ParseLongDoubleLiteral(frontend.PpToken{Kind: frontend.PpNumber, Text: spelling}, frontend.HostTarget())
				if err != nil {
					t.Fatal(err)
				}
				binary.LittleEndian.PutUint64(dst[:], words[0])
				binary.LittleEndian.PutUint64(dst[8:], words[1])
			}
			store(precise[:], "0x1.0000000000000002p0L")
			store(precise[16:], "0x1.0000000000000004p0L")
			_, err = p.CallWithRecords("preserve", preciseResult[:], []RecordCallArgument{{Record: precise[:]}})
			store(precise[:], "0x1.0000000000000002p-1L")
			store(precise[16:], "0x1.0000000000000004p-1L")
			if err != nil || preciseResult != precise {
				t.Fatalf("preserve = %x, %v, want %x", preciseResult, err, precise)
			}

			binary.LittleEndian.PutUint64(large[:], 0x7ff8000000000001)
			binary.LittleEndian.PutUint64(large[8:], math.Float64bits(math.Inf(-1)))
			_, err = p.CallWithRecords("project", largeResult[:], []RecordCallArgument{{Record: large[:]}})
			if err != nil || binary.LittleEndian.Uint64(largeResult[:]) != math.Float64bits(math.Inf(1)) || binary.LittleEndian.Uint64(largeResult[8:]) != 1<<63 {
				t.Fatalf("project = %x, %v, want positive infinity with negative imaginary zero", largeResult, err)
			}
			if runtime.GOARCH == "amd64" {
				binary.LittleEndian.PutUint64(precise[16:], 1<<63)
				binary.LittleEndian.PutUint64(precise[24:], 0xffff)
			} else {
				binary.LittleEndian.PutUint64(precise[16:], 0)
				binary.LittleEndian.PutUint64(precise[24:], 0xffff000000000000)
			}
			_, err = p.CallWithRecords("project_wide", preciseResult[:], []RecordCallArgument{{Record: precise[:]}})
			var wantProjection [32]byte
			if runtime.GOARCH == "amd64" {
				binary.LittleEndian.PutUint64(wantProjection[:], 1<<63)
				binary.LittleEndian.PutUint64(wantProjection[8:], 0x7fff)
			} else {
				binary.LittleEndian.PutUint64(wantProjection[8:], 0x7fff000000000000)
			}
			binary.LittleEndian.PutUint64(wantProjection[24:], longDoubleSign(runtime.GOARCH))
			if err != nil || preciseResult != wantProjection {
				t.Fatalf("project_wide = %x, %v, want %x", preciseResult, err, wantProjection)
			}
		})
	}
}
