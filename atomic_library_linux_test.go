package nyancc

import "testing"

func TestBindAtomicBuiltins(t *testing.T) {
	skipOnILP32Host(t)
	functions := make(map[string]uintptr)
	closeRuntime, err := bindAtomicBuiltins(map[string]struct{}{"__atomic_load": {}}, functions, nil)
	if err != nil {
		t.Fatal(err)
	}
	if closeRuntime == nil || functions[atomicRuntimeSymbol("__atomic_load")] == 0 {
		t.Fatal("libatomic symbol was not bound")
	}
	if err := closeRuntime(); err != nil {
		t.Fatal(err)
	}

	functions = make(map[string]uintptr)
	closeRuntime, err = bindAtomicBuiltins(map[string]struct{}{"custom_helper": {}}, functions, map[string]uintptr{"custom_helper": 42})
	if err != nil || closeRuntime != nil || functions[atomicRuntimeSymbol("custom_helper")] != 42 {
		t.Fatalf("supplied helper: close=%v, bound=%d, err=%v", closeRuntime != nil, functions[atomicRuntimeSymbol("custom_helper")], err)
	}
	if _, err := bindAtomicBuiltins(map[string]struct{}{"__nyancc_nonexistent_atomic_helper": {}}, functions, nil); err == nil {
		t.Fatal("missing helper resolved unexpectedly")
	}
}
