//go:build linux

package nyancc

import (
	"encoding/binary"
	"math"
	"runtime"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramFlexibleArrayMember(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("record ABI adapters require Linux amd64 or arm64")
	}
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Skipf("GNU libc unavailable: %v", err)
	}
	defer purego.Dlclose(libc)
	functions := make(map[string]uintptr)
	for _, name := range []string{"malloc", "free"} {
		addr, err := purego.Dlsym(libc, name)
		if err != nil {
			t.Fatal(err)
		}
		functions[name] = addr
	}
	const source = `
#include <stddef.h>
void *malloc(size_t size);
void free(void *p);
struct Message { double header; unsigned char data[]; };
struct Padded { double header; unsigned char marker; unsigned char data[]; };
struct Packets { long count; char marker; short words[][2]; };
static struct Padded pad;
static unsigned char *padded_byte = pad.data + 1;
static_assert(offsetof(struct Message, data) == 8);
static_assert(offsetof(struct Message, data[0]) == 8);
static_assert(sizeof(struct Message) == 8);
static_assert(offsetof(struct Padded, data) == 9 && sizeof(struct Padded) == 16);
static_assert(offsetof(struct Padded, data[6]) == 15);
static_assert(offsetof(struct Packets, words[0][1]) == 12);
double prefix(struct Message m) { return m.header; }
int entry(void) {
    struct Message *m = malloc(sizeof(struct Message) + 4);
    if (m == NULL) return 0;
    m->header = 17;
    unsigned char *p = m->data;
    p[0] = 7;
    p[3] = 18;
    int result = prefix(*m) + m->data[0] + p[3];
    free(m);
    *padded_byte = 42;
    return pad.data[1] == 42 ? result : 0;
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
			p, err := CompileProgramWithSymbols([]TranslationUnit{unit}, compile.TargetSpec{}, tc.abi, NativeSymbols{Functions: functions})
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 42)
			var record [8]byte
			binary.LittleEndian.PutUint64(record[:], math.Float64bits(42))
			got, err := p.CallWithRecords("prefix", nil, []RecordCallArgument{{Record: record[:]}})
			if err != nil || math.Float64frombits(uint64(got)) != 42 {
				t.Fatalf("prefix = %g, %v; want 42", math.Float64frombits(uint64(got)), err)
			}
		})
	}
}

func TestStaticAddressOfFlexibleArrayRows(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	const source = `
#include <stddef.h>
struct Empty { long tag; int rows[][2][2]; };
static struct Empty empty = {42};
static int (*row)[2][2] = empty.rows;
static int *first = &empty.rows[0][0][0];
static int *first_inner_end = empty.rows[0][0] + 2;
static int *last = empty.rows[0][1] + 1;

struct Padded { double header; char marker; unsigned char rows[][2]; };
static struct Padded padded;
static unsigned char (*padded_end)[2] = padded.rows + 3;

int entry(void) {
    return row == &empty.rows[0] && first == empty.rows[0][0] &&
        first_inner_end == empty.rows[0][1] && last == &empty.rows[0][1][1] &&
        (char *)last == (char *)&empty + offsetof(struct Empty, rows[0][1][1]) &&
        padded_end == padded.rows + 3 ? empty.tag : 0;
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
			assertProgramResult(t, p, "entry", 42)
		})
	}
}

func TestStaticAddressPastEmptyFlexibleArray(t *testing.T) {
	const source = `
struct Empty { long tag; int rows[][2][2]; };
static struct Empty empty;
static int (*past)[2][2] = empty.rows + 1;
`
	if _, err := translateIntUnit(TranslationUnit{Source: source}); err == nil {
		t.Fatal("accepted a static address past the empty flexible array")
	}
}
