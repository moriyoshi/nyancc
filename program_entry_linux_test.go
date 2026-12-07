//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"errors"
	"math"
	"runtime"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestProgramCEntryAddress(t *testing.T) {
	const source = `
struct data { long first, second, third; };
static int helper(int x) { return x + 1; }
int entry(int x) { return helper(x) * 2; }
struct data transform(struct data input) {
    input.first += input.second;
    input.third = input.first * input.third;
    return input;
}
`
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		address, err := p.CEntryAddress("entry")
		if err != nil {
			t.Fatal(err)
		}
		var entry func(int32) int32
		purego.RegisterFunc(&entry, address)
		if got := entry(20); got != 42 {
			t.Fatalf("C ABI entry returned %d", got)
		}

		const caller = `
struct data { long first, second, third; };
extern struct data imported_transform(struct data);
int check(void) {
    struct data result = imported_transform((struct data){2, 5, 6});
    return result.first == 7 && result.second == 5 ? result.third : 0;
}
`
		address, err = p.CEntryAddress("transform")
		if err != nil {
			t.Fatal(err)
		}
		consumer, err := CompileProgramWithSymbols([]TranslationUnit{{Source: caller}}, compile.TargetSpec{}, abi.C,
			NativeSymbols{Functions: map[string]uintptr{"imported_transform": address}})
		if err != nil {
			t.Fatal(err)
		}
		assertProgramResult(t, consumer, "check", 42)
		if err := consumer.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := p.CEntryAddress("helper"); err == nil {
			t.Fatal("internal function exposed")
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := p.CEntryAddress("entry"); !errors.Is(err, execution.ErrClosed) {
			t.Fatalf("closed program returned %v", err)
		}
	}
}

func TestProgramGoFunc(t *testing.T) {
	skipOnILP32Host(t)
	const source = `
int add(int x, int y) { return x + y; }
float identity(float x) { return x; }
bool positive(double x) { return x > 0; }
void store(int *object, int value) { *object = value; }
unsigned long sum(unsigned long a, unsigned long b, unsigned long c,
                  unsigned long d, unsigned long e, unsigned long f,
                  unsigned long g, unsigned long h, unsigned long i) {
    return a+b+c+d+e+f+g+h+i;
}

int variadic(int x, ...) { return x; }
`
	p, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, abi.Go)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var add func(int32, int32) int32
	type number float32
	var identity func(number) number
	var positive func(float64) bool
	var write func(uintptr, int32)
	var sum func(uint64, uint64, uint64, uint64, uint64, uint64, uint64, uint64, uint64) uint64
	for _, binding := range []struct {
		name string
		dst  any
	}{{"add", &add}, {"identity", &identity}, {"positive", &positive}, {"store", &write}, {"sum", &sum}} {
		if err := p.GoFunc(binding.name, binding.dst); err != nil {
			t.Fatal(err)
		}
	}
	if got := add(-10, 52); got != 42 {
		t.Fatalf("Go ABI entry returned %d", got)
	}
	const sign = 1 << 31
	if got := math.Float32bits(float32(identity(number(math.Float32frombits(sign))))); got != sign {
		t.Fatalf("float entry returned bits %#x", got)
	}
	if !positive(1.25) || positive(0) {
		t.Fatal("bool result does not match the C result")
	}
	var value int32
	var pin runtime.Pinner
	pin.Pin(&value)
	defer pin.Unpin()
	write(uintptr(unsafe.Pointer(&value)), 42)
	if value != 42 {
		t.Fatalf("value = %d, want 42", value)
	}
	if got := sum(1, 2, 3, 4, 5, 6, 7, 8, 6); got != 42 {
		t.Fatalf("wide scalar entry returned %d", got)
	}

	wrong := func(int32, uint32) int32 { return -1 }
	if err := p.GoFunc("add", &wrong); !errors.Is(err, execution.ErrSignature) || wrong(0, 0) != -1 {
		t.Fatalf("mismatched Go function changed or returned an unexpected error: %v", err)
	}
	var variadic func(int32) int32
	if err := p.GoFunc("variadic", &variadic); !errors.Is(err, execution.ErrSignature) {
		t.Fatalf("variadic signature returned %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if got := recover(); got != execution.ErrClosed {
			t.Errorf("closed Go function panicked with %v", got)
		}
	}()
	add(1, 2)
}

func TestProgramExternGoEntry(t *testing.T) {
	requireJITHost(t)
	const definition = `
static int plus_one(int n) { return n + 1; }
int Entry(int n) { return plus_one(n) * 2; }
int CCaller(int n) { return Entry(n) + 1; }
`
	const declaration = `extern "Go" int Entry(int);` + "\n"
	program, err := CompileProgram([]TranslationUnit{{Source: definition}, {Source: declaration}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer program.Close()
	var entry func(int32) int32
	if err := program.GoFunc("Entry", &entry); err != nil {
		t.Fatal(err)
	}
	if got := entry(20); got != 42 {
		t.Fatalf("Go entry returned %d", got)
	}
	if err := program.GoFunc("CCaller", &entry); err == nil {
		t.Fatal("unmarked C function has a Go entry")
	}
	if program.exports["Entry"] == "Entry" || program.exports["CCaller"] != "CCaller" {
		t.Fatalf("unexpected entry table %v", program.exports)
	}
	address, err := program.CEntryAddress("Entry")
	if err != nil {
		t.Fatal(err)
	}
	var cEntry func(int32) int32
	purego.RegisterFunc(&cEntry, address)
	if got := cEntry(20); got != 42 {
		t.Fatalf("C entry returned %d", got)
	}
	if got, err := program.Call("CCaller", 20); err != nil || got != 43 {
		t.Fatalf("call between C functions returned %d, %v", got, err)
	}
}
