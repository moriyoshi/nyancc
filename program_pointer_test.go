package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramAddressableAutomaticObjects(t *testing.T) {
	requireJITHost(t)
	source := "int increment(int *p) { *p = *p + 1; return *p; }\n" +
		"int entry(int n) { int grid[2][3]; int (*row)[3] = grid + 1; " +
		"int *p = &(*row)[1]; *p = n - 1; return increment(p); }\n" +
		"int address_parameter(int n) { int *p = &n; int **q = &p; **q = 42; return n; }\n"
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "entry", 42, 42)
			assertProgramResult(t, program, "address_parameter", 42, 1)
		})
	}
}

func TestCompileProgramStaticArrayAddressLinkage(t *testing.T) {
	requireJITHost(t)
	sources := []TranslationUnit{
		{Source: "extern int values[4]; int *next = &*(values + 1); int *end = &*(&values[4]);\n" +
			"int update(int n) { *(&*next) = n; return end - next; }\n" +
			"int distance(void) { int *p = values; int *first = &*p++; " +
			"return p == values + 1 && &*(int*)0 == 0 ? first - end : 0; }\n"},
		{Source: "int values[4];\nint read(void) { return values[1]; }\n"},
	}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgram(sources, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "read", 0)
			assertProgramResult(t, program, "update", 3, 42)
			assertProgramResult(t, program, "distance", -4)
			assertProgramResult(t, program, "read", 42)
		})
	}
}

func TestCompileProgramHostPointerArgument(t *testing.T) {
	requireJITHost(t)
	source := "int entry(int values[3], int n) { int *p = values + n; " +
		"*p = values[0] + values[1]; return *p; }\n"
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			values := [3]int32{19, 23, 0}
			assertProgramResult(t, program, "entry", 42, execution.Words(&values, int32(2))...)
			if values[2] != 42 {
				t.Fatalf("generated store wrote %d, want 42", values[2])
			}
		})
	}
}

func TestCompileProgramInvalidStaticAddress(t *testing.T) {
	requireJITHost(t)
	source := "int values[4]; int *too_far = values + 5;\n"
	_, err := CompileProgram([]TranslationUnit{{Source: source}}, compile.TargetSpec{}, abi.C)
	if err == nil || !strings.Contains(err.Error(), "outside its static object") {
		t.Fatalf("CompileProgram error = %v, want an out of bounds initializer error", err)
	}
}
