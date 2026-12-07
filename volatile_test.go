package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
)

func TestVolatileAutomaticAccesses(t *testing.T) {
	source := "int f(void) { volatile auto x = 40; x; x; x += 2; return x; }\n"
	lowered, err := lowerIntProgram(source, SourceOptions{}, "amd64")
	if err != nil {
		t.Fatal(err)
	}
	var loads, stores int
	for _, instruction := range lowered.program.Clone().Instructions {
		switch instruction.Op {
		case ir.OpLoad32:
			loads++
		case ir.OpStore32:
			stores++
		}
	}
	if loads != 4 || stores != 2 {
		t.Fatalf("got %d loads and %d stores, want 4 and 2", loads, stores)
	}
	requireJITHost(t)
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		code, err := CompileFunction(source, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatal(err)
		}
		got, err := code.Call()
		code.Close()
		if err != nil || got != 42 {
			t.Fatalf("got %d, error %v", got, err)
		}
	}
}

func TestVolatileRecordDiscardedRead(t *testing.T) {
	source := "struct pair { int a; int b; }; int f(void) { volatile struct pair p = { 1, 2 }; p; return 0; }\n"
	lowered, err := lowerIntProgram(source, SourceOptions{}, "amd64")
	if err != nil {
		t.Fatal(err)
	}
	loads := 0
	for _, instruction := range lowered.program.Clone().Instructions {
		if instruction.Op == ir.OpLoad32 {
			loads++
		}
	}
	if loads != 2 {
		t.Fatalf("got %d loads for discarded volatile record, want 2", loads)
	}
}
