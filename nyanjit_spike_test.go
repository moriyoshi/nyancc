package nyancc

import (
	"runtime"
	"strconv"
	"testing"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
)

// Exercises uint64_t f(uint64_t *p) { return *p = *p ? *p + 1 : 7; }.
// The input is naturally aligned Go storage and both branch paths are checked.
func TestNyanjitIntegerMemoryAndBranch(t *testing.T) {
	if strconv.IntSize != 64 || runtime.GOOS != "linux" {
		t.Skip("this spike exercises native-width pointers and 64-bit loads on Linux")
	}
	b := nyanjit.NewBuilder()
	p := b.ParamNative()
	x := b.Load64(p)
	zero := b.NewLabel()
	b.Branch(b.IsZero(x), zero)
	y := b.Add(x, b.Const(1))
	b.Store64(p, y)
	b.Return(y)
	b.Bind(zero)
	z := b.Const(7)
	b.Store64(p, z)
	b.Return(z)
	program, err := b.Finish()
	if err != nil {
		t.Fatal(err)
	}
	code, err := nyanjit.Compile(program, compile.TargetSpec{}, compile.Func{ABI: abi.C})
	if err != nil {
		t.Fatal(err)
	}
	defer code.Close()
	for _, tc := range []struct{ in, want uint64 }{{41, 42}, {0, 7}} {
		value := tc.in
		got, err := code.Call(execution.Words(&value)...)
		if err != nil {
			t.Fatal(err)
		}
		if uint64(got) != tc.want || value != tc.want {
			t.Errorf("input %d: return %d, stored %d; want %d", tc.in, got, value, tc.want)
		}
	}
}

// Exercise a runtime function address and a generated-to-generated C call.
// The target must remain open until after the caller has finished.
func TestNyanjitGeneratedCall(t *testing.T) {
	if strconv.IntSize != 64 || runtime.GOOS != "linux" {
		t.Skip("this spike uses native-width 64-bit values on Linux")
	}
	calleeBuilder := nyanjit.NewBuilder()
	x := calleeBuilder.ParamNative()
	calleeBuilder.Return(calleeBuilder.Add(x, x))
	calleeProgram, err := calleeBuilder.Finish()
	if err != nil {
		t.Fatal(err)
	}
	config := compile.Func{
		ABI:     abi.C,
		Context: compile.ContextForeign,
		Stack:   compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 640},
	}
	callee, err := nyanjit.Compile(calleeProgram, compile.TargetSpec{}, config)
	if err != nil {
		t.Fatal(err)
	}
	defer callee.Close()
	entry, err := callee.EntryAddress()
	if err != nil {
		t.Fatal(err)
	}

	b := nyanjit.NewBuilder()
	target, arg := b.ParamNative(), b.ParamNative()
	result := b.CallC(target, arg)
	b.Return(result)
	program, err := b.Finish()
	if err != nil {
		t.Fatal(err)
	}
	caller, err := nyanjit.Compile(program, compile.TargetSpec{}, config)
	if err != nil {
		t.Fatal(err)
	}
	defer caller.Close()
	got, err := caller.Call(entry, 21)
	if err != nil {
		t.Fatal(err)
	}
	if got != 42 {
		t.Fatalf("generated call returned %d; want 42", got)
	}
}
