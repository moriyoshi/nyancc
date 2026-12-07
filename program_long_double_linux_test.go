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

func TestProgramLongDouble(t *testing.T) {
	const source = `
		static long double stored = 0x1.0000000000000002p0L;
		static long double adjust(long double x, long double delta) { return x + delta; }
		long double step(long double x) {
			volatile long double copy = adjust(x, 0x1p-63L);
			return copy;
		}
		long double select_value(int use_stored, long double x) {
			long double value;
			value = use_stored ? stored : -x;
			return value;
		}
		long double arithmetic(long double x, long double y) { return (x-y)*x/y; }
		long double post(long double x) { long double old = x++; return x-old; }
		long double widen(double x) { return x; }
		double narrow(long double x) { return x; }
		long double signed_widen(long x) { return x; }
		long signed_narrow(long double x) { return (long)x; }
		long double unsigned_widen(unsigned long x) { return x; }
		unsigned long unsigned_narrow(long double x) { return (unsigned long)x; }
		int compare(long double a, long double b) {
			return (a == b) + 2*(a != b) + 4*(a < b) + 8*(a <= b) + 16*(a > b) + 32*(a >= b);
		}
		int truth(long double x) { return (bool)x; }
`
	arch := runtime.GOARCH
	value := func(spelling string) []byte {
		t.Helper()
		words, err := frontend.ParseLongDoubleLiteral(frontend.PpToken{Kind: frontend.PpNumber, Text: spelling}, frontend.TargetFor(arch))
		if err != nil {
			t.Fatal(err)
		}
		storage := make([]byte, 16)
		binary.LittleEndian.PutUint64(storage, words[0])
		binary.LittleEndian.PutUint64(storage[8:], words[1])
		return storage
	}
	negate := func(x []byte) []byte {
		negated := append([]byte(nil), x...)
		binary.LittleEndian.PutUint64(negated[8:], binary.LittleEndian.Uint64(negated[8:])^longDoubleSign(arch))
		return negated
	}
	for _, entry := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(entry.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, entry.flavor)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := program.Close(); err != nil {
					t.Error(err)
				}
			})
			wide := func(name string, want []byte, args ...RecordCallArgument) {
				t.Helper()
				var got [16]byte
				_, err := program.CallWithRecords(name, got[:], args)
				if err != nil || string(got[:]) != string(want) {
					t.Fatalf("%s = %x, %v, want %x", name, got, err, want)
				}
			}
			word := func(name string, want uintptr, args ...RecordCallArgument) {
				t.Helper()
				got, err := program.CallWithRecords(name, nil, args)
				if err != nil || got != want {
					t.Fatalf("%s = %#x, %v, want %#x", name, got, err, want)
				}
			}
			one, precise, zero := value("1.0L"), value("0x1.0000000000000002p0L"), value("0.0L")
			wide("step", precise, RecordCallArgument{Record: one})
			wide("select_value", precise, RecordCallArgument{Word: 1}, RecordCallArgument{Record: one})
			wide("select_value", negate(zero), RecordCallArgument{Word: 0}, RecordCallArgument{Record: zero})
			wide("arithmetic", value("17.5L"), RecordCallArgument{Record: value("7.L")}, RecordCallArgument{Record: value("2.L")})
			wide("post", one, RecordCallArgument{Record: value("7.5L")})
			wide("widen", value("2.25L"), RecordCallArgument{Word: uintptr(math.Float64bits(2.25))})
			word("narrow", uintptr(math.Float64bits(1)), RecordCallArgument{Record: precise})
			wide("signed_widen", negate(value("0x1.fffffffffffffffcp62L")), RecordCallArgument{Word: uintptr(1<<63) + 1})
			word("signed_narrow", ^uintptr(2), RecordCallArgument{Record: negate(value("3.75L"))})
			maximum := value("0x1.fffffffffffffffep63L")
			wide("unsigned_widen", maximum, RecordCallArgument{Word: ^uintptr(0)})
			word("unsigned_narrow", ^uintptr(0), RecordCallArgument{Record: maximum})
			word("compare", 50, RecordCallArgument{Record: precise}, RecordCallArgument{Record: one})
			word("compare", 14, RecordCallArgument{Record: negate(precise)}, RecordCallArgument{Record: negate(one)})
			word("compare", 41, RecordCallArgument{Record: zero}, RecordCallArgument{Record: negate(zero)})
			nan := make([]byte, 16)
			if arch == "amd64" {
				binary.LittleEndian.PutUint64(nan, 0xc000000000000000)
				binary.LittleEndian.PutUint64(nan[8:], 0x7fff)
			} else {
				binary.LittleEndian.PutUint64(nan[8:], 0x7fff800000000000)
			}
			word("compare", 2, RecordCallArgument{Record: nan}, RecordCallArgument{Record: one})
			word("truth", 0, RecordCallArgument{Record: negate(zero)})
			word("truth", 1, RecordCallArgument{Record: value("0x1p-16400L")})
		})
	}
}
