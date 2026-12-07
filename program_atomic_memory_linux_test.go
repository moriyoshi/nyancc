//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"bytes"
	"encoding/binary"
	"sync"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestAtomicMemoryLanguage(t *testing.T) {
	skipOnILP32Host(t)
	const source = `
#include <stdatomic.h>
typedef struct { int x, y, z, w; } Quad;
typedef struct { unsigned char bytes[3]; } Triple;
typedef struct { unsigned long words[5]; } Large;
static _Atomic(Quad) object = { 1, 2, 3, 4 };
static _Atomic(Triple) objects[4];
static _Atomic(long double) counter;
static _Atomic(Large) large = { .words = {1, 2, 3, 4, 5} };

static int check_parameter(int prefix, _Atomic(Quad) arg, int suffix) {
    Quad copy = arg;
    return prefix + 2*copy.x + 3*copy.y + 5*copy.z + 7*copy.w + suffix;
}

int aggregate(void) {
    Quad initial = object;
    Quad value = {11, 13, 17, 19};
    Quad result = (object = value);
    return initial.x + initial.y + initial.z + initial.w + result.w
           + check_parameter(23, object, 29);
}

int lock_free_consistency(void) {
    int i = 0;
    int first = atomic_is_lock_free(&objects[i++]);
    int second = atomic_is_lock_free(&objects[i++]);
    int query = atomic_is_lock_free((_Atomic(Triple) *)0);
    return i == 2 && first == second && second == query && !query;
}

static Large exchange(Large value) { return atomic_exchange(&large, value); }
Large exchange_large(Large value) { return exchange(value); }
Large read_large(void) { return large; }

unsigned long advance(unsigned int times) {
    unsigned long sum = 0;
    while (times-- != 0) sum += (unsigned long)counter++;
    return sum;
}
unsigned long read_counter(void) { return (unsigned long)counter; }
`
	for _, entry := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(entry.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, entry.abi)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := p.Close(); err != nil {
					t.Error(err)
				}
			})
			for name, want := range map[string]uintptr{"aggregate": 360, "lock_free_consistency": 1} {
				if got, err := p.Call(name); err != nil || got != want {
					t.Fatalf("%s = %d, %v, want %d", name, got, err, want)
				}
			}
			var replacement, initial, result [40]byte
			for i := range 5 {
				binary.LittleEndian.PutUint64(initial[8*i:], uint64(i+1))
				binary.LittleEndian.PutUint64(replacement[8*i:], uint64(99-i))
			}
			_, err = p.CallWithRecords("exchange_large", result[:], []RecordCallArgument{{Record: replacement[:]}})
			if err != nil || !bytes.Equal(result[:], initial[:]) {
				t.Fatalf("exchange_large = %x, %v, want %x", result, err, initial)
			}
			_, err = p.CallWithRecords("read_large", result[:], nil)
			if err != nil || !bytes.Equal(result[:], replacement[:]) {
				t.Fatalf("read_large = %x, %v, want %x", result, err, replacement)
			}
			const workers, iterations = 4, 200
			var group sync.WaitGroup
			sums := make([]uintptr, workers)
			for i := range sums {
				group.Go(func() {
					value, err := p.Call("advance", iterations)
					if err != nil {
						t.Error(err)
					}
					sums[i] = value
				})
			}
			group.Wait()
			const total = workers * iterations
			if got, err := p.Call("read_counter"); err != nil || got != total {
				t.Fatalf("counter = %d, %v, want %d", got, err, total)
			}
			var sum uintptr
			for _, partial := range sums {
				sum += partial
			}
			if want := uintptr(total * (total - 1) / 2); sum != want {
				t.Fatalf("sum of postfix results = %d, want %d", sum, want)
			}
		})
	}
}
