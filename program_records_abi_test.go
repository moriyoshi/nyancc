package nyancc

import (
	"encoding/binary"
	"math"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramRecordABI(t *testing.T) {
	requireJITHost(t)
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("record adapters require Linux amd64 or arm64")
	}
	const source = `
struct Mixed { double d; long n; };
struct Large { long a, b, c; };
struct HFA { float x[2], y[2]; };

struct Mixed mixed(struct Mixed m, double scale, long add) {
    m.d *= scale;
    m.n += add;
    return m;
}
static struct Mixed (*operation)(struct Mixed, double, long) = mixed;

struct Large large(struct Large m, int add) {
    m.c += add;
    return m;
}

struct HFA hfa(struct HFA m, float scale) {
    m.x[0] *= scale;
    m.y[1] *= scale;
    return m;
}

double spill_fp(double a, double b, double c, double d, double e, double f, double g,
                struct HFA m, double z) {
    return a + b + c + d + e + f + g + m.x[0] + m.x[1] + m.y[0] + m.y[1] + z;
}

double spill_gp(long a, long b, long c, long d, long e, long f, long g, long h,
                struct Mixed m, double z) {
    return a + b + c + d + e + f + g + h + m.d + m.n + z;
}

int generated(void) {
    struct Mixed m = {6.0, 10};
    struct Mixed copy = (1 ? operation(m, 2.0, 20) : m);
    struct Large a = {1, 2, 30};
    struct HFA b = {{2.0f, 3.0f}, {4.0f, 5.0f}};
    return copy.d + copy.n == 42 && m.d == 6.0 && m.n == 10 &&
        large(a, 12).c == 42 && a.c == 30 && hfa(b, 2.0f).y[1] == 10.0f &&
        b.y[1] == 5.0f && spill_fp(1, 2, 3, 4, 5, 6, 7, b, 0) == 42 &&
        spill_gp(1, 2, 3, 4, 5, 6, 7, 8, m, -10) == 42;
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "generated", 1)
			var input, output [16]byte
			binary.LittleEndian.PutUint64(input[:], math.Float64bits(6))
			binary.LittleEndian.PutUint64(input[8:], 10)
			_, err = p.CallWithRecords("mixed", output[:], []RecordCallArgument{
				{Record: input[:]}, {Word: uintptr(math.Float64bits(2))}, {Word: 20},
			})
			if err != nil || binary.LittleEndian.Uint64(output[:]) != math.Float64bits(12) || binary.LittleEndian.Uint64(output[8:]) != 30 {
				t.Fatalf("mixed returned %x, %v", output, err)
			}
			if binary.LittleEndian.Uint64(input[:]) != math.Float64bits(6) || binary.LittleEndian.Uint64(input[8:]) != 10 {
				t.Fatalf("mixed modified its by-value argument: %x", input)
			}
			var largeIn, largeOut [24]byte
			binary.LittleEndian.PutUint64(largeIn[16:], 30)
			_, err = p.CallWithRecords("large", largeOut[:], []RecordCallArgument{{Record: largeIn[:]}, {Word: 12}})
			if err != nil || binary.LittleEndian.Uint64(largeOut[16:]) != 42 || binary.LittleEndian.Uint64(largeIn[16:]) != 30 {
				t.Fatalf("large returned %x, %v, input %x", largeOut, err, largeIn)
			}
		})
	}
}
