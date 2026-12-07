package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestCompileAlignedObjects(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <stddef.h>
#include <stdint.h>

extern alignas(64) int external;
_Alignas(0) alignas(64) int global = 7;
alignas(max_align_t) char fundamental = 9;
alignas(64) constexpr auto fixed = 11;
static_assert(alignof(max_align_t) == 16);
static_assert(alignof(typeof(global)) == alignof(int));

struct Record { short head; alignas(16) int value; int tail; };
static_assert(sizeof(struct Record) == 32 && alignof(struct Record) == 16);
static_assert(offsetof(struct Record, value) == 16 && offsetof(struct Record, tail) == 20);
static struct Record original = {.value=39, .tail=2};

static struct Record increment(struct Record r) { r.value += r.tail + 1; return r; }
static int parameter(alignas(64) int value) { return value == 5 && (uintptr_t)&value % 64 == 0; }

int entry(void) {
    alignas(64) int local = 42;
    alignas(32) auto inferred = 6;
    alignas(32) static auto persistent = 8;
    alignas(64) static int block = 10;
    alignas(8) alignas(16) int common = 13;
    const int *constant = &(static constexpr alignas(64) int){3};
    int *temporary = &(int alignas(32)){4};
    struct Record copy = original;
    copy = increment(copy);
    return (uintptr_t)&global % 64 == 0 && (uintptr_t)&external % 64 == 0 &&
        (uintptr_t)&fundamental % 16 == 0 && (uintptr_t)&fixed % 64 == 0 &&
        (uintptr_t)&local % 64 == 0 && (uintptr_t)&inferred % 32 == 0 &&
        (uintptr_t)&persistent % 32 == 0 && (uintptr_t)&block % 64 == 0 &&
        (uintptr_t)&common % 16 == 0 && (uintptr_t)constant % 64 == 0 &&
        (uintptr_t)temporary % 32 == 0 && (uintptr_t)&copy.value % 16 == 0 &&
        local == 42 && copy.value == 42 && original.value == 39 && external == 17 &&
        *constant == 3 && *temporary == 4 && fixed == 11 && parameter(5);
}
`
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{
				{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}},
				{Source: "alignas(64) int external = 17;\n"},
			}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 1)
		})
	}
}

func TestAlignasDoesNotEvaluateTypeOperand(t *testing.T) {
	requireJITHost(t)
	const source = `
static int parameter(int n, alignas(int[++n]) int x) {
    return n == 2 && x == 42;
}

extern "Go" int Entry(void) {
    int skipped = 4;
    int n = 2;
    int row[3] = {0, 0, 42};
    alignas(int[++skipped]) int ordinary = 41;
    typeof(int (*)[++n]) alignas(long long[++skipped]) p = &row;
    alignas(typeof(p++)) int x = 1;
    struct Box { alignas(long long[++skipped]) char value; } box = {'x'};
    int *literal = &(alignas(int[++skipped]) int){42};
    return skipped == 4 && n == 3 && sizeof *p == sizeof row &&
        p == &row && (*p)[2] == 42 && ordinary + x == 42 &&
        box.value == 'x' && alignof(struct Box) == alignof(long long) &&
        *literal == 42 && parameter(2, 42) ? 42 : 0;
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
			assertProgramResult(t, p, "Entry", 42)
		})
	}
}

func TestObjectAlignmentConstraints(t *testing.T) {
	for _, tc := range []struct{ source, diagnostic string }{
		{`alignas(2) int x;`, "less than the type alignment"},
		{`alignas(3) int x;`, "power of two"},
		{`alignas(128) int x;`, "unsupported alignment"},
		{`alignas(0) typedef int X;`, "requires an object"},
		{`alignas(0) int f(void);`, "requires an object"},
		{`int f(register alignas(0) int x) { return x; }`, "requires an object"},
		{`int f(void) { alignas(1) auto x = 3; return x; }`, "less than the type alignment"},
		{`int f(void) { return (alignas(8) int)0; }`, "requires a compound literal"},
		{`extern alignas(16) int x; int x = 1;`, "must specify the declared alignment"},
		{`alignas(32) int x = 1; extern alignas(16) int x;`, "conflicting object alignments"},
	} {
		_, err := translateIntUnit(TranslationUnit{Source: tc.source + "\n"})
		if err == nil || !strings.Contains(err.Error(), tc.diagnostic) {
			t.Errorf("%s returned %v, want %q", tc.source, err, tc.diagnostic)
		}
	}
}

func TestLinkedObjectAlignmentConstraints(t *testing.T) {
	for _, definition := range []string{"int x = 1;\n", "alignas(16) int x = 1;\n"} {
		units := make([]*frontend.IntTranslationUnit, 0, 2)
		for _, source := range []string{"extern alignas(64) int x;\n", definition} {
			unit, err := translateIntUnit(TranslationUnit{Source: source})
			if err != nil {
				t.Fatal(err)
			}
			units = append(units, unit)
		}
		if _, err := frontend.LinkIntTranslationUnits(units); err == nil {
			t.Errorf("linked an incompatible alignment for %s", definition)
		}
	}
}
