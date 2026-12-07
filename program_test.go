package nyancc

import (
	"errors"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestCompileProgramAcrossTranslationUnits(t *testing.T) {
	requireJITHost(t)
	sources := []TranslationUnit{
		{Source: "static int adjustment(int);\nint right(int);\n" +
			"int entry(int x) { return adjustment(x) + right(x) + 2; }\n" +
			"static int adjustment(int x) { return x + 10; }\n",
			Options: SourceOptions{Name: "left.c"}},
		{Source: "static int adjustment(int x) { return 2 * x; }\n" +
			"int right(int x) { return adjustment(x); }\n",
			Options: SourceOptions{Name: "right.c"}},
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
			assertProgramResult(t, program, "entry", 42, 10)
			assertProgramResult(t, program, "right", 20, 10)
			if _, err := program.Call("adjustment", 10); err == nil {
				t.Fatal("an internal function was exposed as an external entry")
			}
			if err := program.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := program.Call("entry", 10); !errors.Is(err, execution.ErrClosed) {
				t.Fatalf("Call after Close returned %v, want ErrClosed", err)
			}
		})
	}
}

func TestCompileProgramRecursionAndArgumentConversions(t *testing.T) {
	requireJITHost(t)
	sources := []TranslationUnit{
		{Source: "int odd(int);\nlong widen(signed char);\n" +
			"int even(int n) { return n == 0 ? 1 : odd(n - 1); }\n" +
			"int entry(int flag) { return widen(flag ? -2 : 9) + 44; }\n"},
		{Source: "int even(int);\nint odd(int n) { return n == 0 ? 0 : even(n - 1); }\n" +
			"long widen(signed char x) { return x; }\n"},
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
			assertProgramResult(t, program, "even", 1, 10)
			assertProgramResult(t, program, "odd", 0, 10)
			assertProgramResult(t, program, "entry", 42, 1)
			assertProgramResult(t, program, "entry", 53, 0)
		})
	}
}

func TestCompileProgramUnresolvedCall(t *testing.T) {
	requireJITHost(t)
	_, err := CompileProgram([]TranslationUnit{
		{Source: "int missing(int);\nint entry(int x) { return missing(x); }\n"},
	}, compile.TargetSpec{}, abi.C)
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("CompileProgram returned %v, want unresolved missing function", err)
	}
}

func assertProgramResult(t *testing.T, program *Program, name string, want int32, args ...uintptr) {
	t.Helper()
	got, err := program.Call(name, args...)
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	if int32(got) != want {
		t.Fatalf("call %s%v returned %d, want %d", name, args, int32(got), want)
	}
}
