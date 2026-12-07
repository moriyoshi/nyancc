package nyancc

import (
	"encoding/binary"
	"math"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramAnonymousRecords(t *testing.T) {
	requireJITHost(t)
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("record ABI adapters require Linux amd64 or arm64")
	}
	const source = `
#include <stddef.h>
struct State {
    int before;
    union {
        struct { int x, y; };
        long overlap;
    };
    union { double fp; long raw; };
    int tail;
};
struct Small {
    union { struct { double value; }; double alternate; };
    int delta;
};
static_assert(offsetof(struct State, x) == 8 && offsetof(struct State, y) == 12);
static_assert(offsetof(struct State, fp) == 16 && sizeof(struct State) == 32);

static struct State state = {.before=1, .x=3, 4, .fp=6, .tail=10};
static int *piece = &state.y;
static struct State switched = {.x=1, .y=2, .overlap=0, .x=10, .raw=0, .fp=2};

struct Small step(struct Small s) { s.value += s.delta; return s; }

int entry(void) {
    struct State local = {2, 5, 7, 8.0, 20};
    struct Small s = {.value=39.0, .delta=3};
    return state.before == 1 && state.x == 3 && *piece == 4 && state.fp == 6 && state.tail == 10 &&
        switched.x == 10 && switched.y == 0 && switched.fp == 2 &&
        local.before + local.x + local.y + (int)local.fp + local.tail == 42 &&
        step(s).value == 42 && s.value == 39;
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			source := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
			p, err := CompileProgram([]TranslationUnit{source}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 1)
			var input, output [16]byte
			binary.LittleEndian.PutUint64(input[:], math.Float64bits(39))
			binary.LittleEndian.PutUint32(input[8:], 3)
			_, err = p.CallWithRecords("step", output[:], []RecordCallArgument{{Record: input[:]}})
			if err != nil || binary.LittleEndian.Uint64(output[:]) != math.Float64bits(42) || binary.LittleEndian.Uint32(output[8:]) != 3 {
				t.Fatalf("step returned %x, %v", output, err)
			}
		})
	}
}
