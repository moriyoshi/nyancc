package nyancc

import (
	"encoding/binary"
	"math"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramBitFieldInitializationAndABI(t *testing.T) {
	requireJITHost(t)
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("bit-field layout requires Linux amd64 or arm64")
	}
	const source = `
struct Flags {
    unsigned enabled : 1;
    unsigned : 2;
    signed delta : 5;
    unsigned : 0;
    unsigned code : 4, mode : 4;
    unsigned char tail;
};
struct Mixed { double d; unsigned char tag; unsigned int flag : 3; };
struct Floats { float a; unsigned int : 0; float b; };
union Overlay { unsigned int low : 3; signed int delta : 4; };

static struct Flags saved = {.mode=7,.code=9,.delta=-3,.tail=0x44,.enabled=1,.mode=2};
static union Overlay active = {.low=7,.delta=-3};
static union Overlay reset = {.delta=-1,.low=2};
static_assert(sizeof(struct Flags) == 8 && sizeof(struct Mixed) == 16);

struct Flags adjust(struct Flags x) { x.delta++; x.mode++; return x; }
struct Mixed adjust_mixed(struct Mixed x) { x.flag++; x.d += 1; return x; }
struct Floats adjust_float(struct Floats x) { x.b += x.a; return x; }

int entry(void) {
    struct Flags x = {1, -3, 9, 7, 0x44, .mode=2};
    struct Flags y = adjust(x);
    union Overlay u = {.delta=-3,.low=2};
    union Overlay v = {.low=7,.delta=-3};
    unsigned char *bytes = (unsigned char *)&saved;
    return (bytes[0] & 0xf9) == 0xe9 && bytes[4] == 0x29 && bytes[5] == 0x44 &&
        saved.code == 9 && saved.mode == 2 && saved.delta == -3 && saved.tail == 0x44 &&
        active.delta == -3 && reset.low == 2 && u.low == 2 && v.delta == -3 &&
        x.delta == -3 && x.mode == 2 && y.delta == -2 && y.mode == 3 &&
        y.enabled && y.code == 9 && y.tail == 0x44;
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
			assertProgramResult(t, p, "entry", 1)

			var mixed, mixedResult [16]byte
			binary.LittleEndian.PutUint64(mixed[:], math.Float64bits(2.5))
			mixed[8], mixed[9] = 0xa2, 2
			_, err = p.CallWithRecords("adjust_mixed", mixedResult[:], []RecordCallArgument{{Record: mixed[:]}})
			if err != nil || binary.LittleEndian.Uint64(mixedResult[:]) != math.Float64bits(3.5) ||
				mixedResult[8] != 0xa2 || mixedResult[9]&7 != 3 {
				t.Fatalf("adjust_mixed = %x, %v", mixedResult, err)
			}

			var floats, floatsResult [8]byte
			binary.LittleEndian.PutUint32(floats[:], math.Float32bits(2.5))
			binary.LittleEndian.PutUint32(floats[4:], math.Float32bits(1))
			_, err = p.CallWithRecords("adjust_float", floatsResult[:], []RecordCallArgument{{Record: floats[:]}})
			if err != nil || binary.LittleEndian.Uint32(floatsResult[:]) != math.Float32bits(2.5) ||
				binary.LittleEndian.Uint32(floatsResult[4:]) != math.Float32bits(3.5) {
				t.Fatalf("adjust_float = %x, %v", floatsResult, err)
			}
		})
	}
}
