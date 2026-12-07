package frontend

import (
	"strings"
	"testing"
)

func TestLinkIntTranslationUnits(t *testing.T) {
	decl := func(name string, internal, definition bool) *IntFunctionDecl {
		d := &IntFunctionDecl{Name: name, Result: TargetIntType, Internal: internal}
		if definition {
			d.Definition = &IntFunction{Name: name}
		}
		return d
	}
	external := decl("f", false, false)
	externalDef := decl("f", false, true)
	local1 := decl("helper", true, true)
	local2 := decl("helper", true, true)
	unused := decl("unused", false, false)
	externalDef.Definition.Statements = []*IntStatement{{Op: "return", Expr: &IntExpression{Op: "call", Callee: local2}}}
	p, err := LinkIntTranslationUnits([]*IntTranslationUnit{
		{Declarations: []*IntFunctionDecl{external, local1, unused}},
		{Declarations: []*IntFunctionDecl{externalDef, local2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.Targets[external] != p.Targets[externalDef] || p.Exports["f"] != p.Targets[external] {
		t.Fatal("external declarations did not resolve")
	}
	if p.Targets[local1] == p.Targets[local2] || p.Targets[local1] == "helper" {
		t.Fatal("internal symbols collided")
	}
	if _, ok := p.Exports["helper"]; ok {
		t.Fatal("internal definition exported")
	}
	if len(p.Functions) != 3 {
		t.Fatalf("got %d definitions", len(p.Functions))
	}
}

func TestLinkIntObjects(t *testing.T) {
	obj := func(name string, internal, tentative bool) *IntObjectDecl {
		return &IntObjectDecl{Name: name, Typ: TargetIntType, Internal: internal, tentative: tentative}
	}
	t.Run("resolution and statics", func(t *testing.T) {
		ref, def := obj("shared", false, false), obj("shared", false, true)
		local1, local2 := obj("local", true, true), obj("local", true, true)
		fn := &IntFunctionDecl{Name: "f", Result: TargetIntType, Definition: &IntFunction{Body: &IntExpression{Op: "object", Object: ref}}}
		p, err := LinkIntTranslationUnits([]*IntTranslationUnit{{Declarations: []*IntFunctionDecl{fn}, Objects: []*IntObjectDecl{ref, local1}}, {Objects: []*IntObjectDecl{def, local2}}})
		if err != nil {
			t.Fatal(err)
		}
		if p.ObjectTargets[ref] != p.ObjectTargets[def] || p.ObjectTargets[local1] == p.ObjectTargets[local2] || len(p.Objects) != 3 {
			t.Fatalf("incorrect object linkage: %+v", p)
		}
	})
	t.Run("tentatives within unit", func(t *testing.T) {
		a, b, init := obj("x", false, true), obj("x", false, true), obj("x", false, false)
		init.Initializer = &IntExpression{Op: "literal"}
		p, err := LinkIntTranslationUnits([]*IntTranslationUnit{{Objects: []*IntObjectDecl{a, b, init}}})
		if err != nil || len(p.Objects) != 1 || p.Objects[0].Declaration != init {
			t.Fatalf("got %+v, %v", p, err)
		}
	})
	t.Run("duplicate across units", func(t *testing.T) {
		_, err := LinkIntTranslationUnits([]*IntTranslationUnit{{Objects: []*IntObjectDecl{obj("x", false, true)}}, {Objects: []*IntObjectDecl{obj("x", false, true)}}})
		if err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("incompatible types", func(t *testing.T) {
		a, b := obj("x", false, false), obj("x", false, false)
		b.Typ = TargetUInt
		_, err := LinkIntTranslationUnits([]*IntTranslationUnit{{Objects: []*IntObjectDecl{a}}, {Objects: []*IntObjectDecl{b}}})
		if err == nil || !strings.Contains(err.Error(), "conflicting") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("function clash", func(t *testing.T) {
		fn := &IntFunctionDecl{Name: "x", Result: TargetIntType}
		_, err := LinkIntTranslationUnits([]*IntTranslationUnit{{Objects: []*IntObjectDecl{obj("x", false, false)}}, {Declarations: []*IntFunctionDecl{fn}}})
		if err == nil || !strings.Contains(err.Error(), "both object and function") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("undefined reference", func(t *testing.T) {
		missing := obj("missing", false, false)
		fn := &IntFunctionDecl{Name: "f", Result: TargetIntType, Definition: &IntFunction{Body: &IntExpression{Op: "object", Object: missing}}}
		_, err := LinkIntTranslationUnits([]*IntTranslationUnit{{Declarations: []*IntFunctionDecl{fn}, Objects: []*IntObjectDecl{missing}}})
		if err == nil || !strings.Contains(err.Error(), "undefined object") {
			t.Fatalf("got %v", err)
		}
	})
}

func TestLinkIntTranslationUnitsErrors(t *testing.T) {
	makeDecl := func(name string, definition bool) *IntFunctionDecl {
		d := &IntFunctionDecl{Name: name, Result: TargetIntType}
		if definition {
			d.Definition = &IntFunction{Name: name}
		}
		return d
	}
	t.Run("duplicate", func(t *testing.T) {
		_, err := LinkIntTranslationUnits([]*IntTranslationUnit{{Declarations: []*IntFunctionDecl{makeDecl("f", true)}}, {Declarations: []*IntFunctionDecl{makeDecl("f", true)}}})
		if err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("conflict", func(t *testing.T) {
		a, b := makeDecl("f", false), makeDecl("f", false)
		b.Params = []TargetInt{TargetIntType}
		_, err := LinkIntTranslationUnits([]*IntTranslationUnit{{Declarations: []*IntFunctionDecl{a}}, {Declarations: []*IntFunctionDecl{b}}})
		if err == nil || !strings.Contains(err.Error(), "conflicting") {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("nested undefined call", func(t *testing.T) {
		missing, caller := makeDecl("missing", false), makeDecl("caller", true)
		caller.Definition.Statements = []*IntStatement{{ThenBranch: &IntStatement{ElseBranch: &IntStatement{Expr: &IntExpression{Otherwise: &IntExpression{Arguments: []*IntExpression{{Op: "call", Callee: missing}}}}}}}}
		_, err := LinkIntTranslationUnits([]*IntTranslationUnit{{Declarations: []*IntFunctionDecl{missing, caller}}})
		if err == nil || !strings.Contains(err.Error(), "undefined") {
			t.Fatalf("got %v", err)
		}
	})
}

func TestLinkNativeSymbols(t *testing.T) {
	function := &IntFunctionDecl{Name: "native_fn", Result: TargetIntType}
	object := &IntObjectDecl{Name: "native_obj", Typ: TargetIntType}
	caller := &IntFunctionDecl{Name: "caller", Result: TargetIntType, Definition: &IntFunction{Statements: []*IntStatement{
		{Expr: &IntExpression{Op: "call", Callee: function}},
		{Expr: &IntExpression{Op: "object", Object: object}},
	}}}
	unit := &IntTranslationUnit{Declarations: []*IntFunctionDecl{function, caller}, Objects: []*IntObjectDecl{object}}
	bindings := NativeSymbols{Functions: map[string]uintptr{"native_fn": 1, "unused": 3}, Objects: map[string]uintptr{"native_obj": 2}}
	p, err := linkIntTranslationUnitsWithSymbols([]*IntTranslationUnit{unit}, bindings)
	if err != nil {
		t.Fatal(err)
	}
	if p.ExternalFunctions["native_fn"] != 1 || p.ExternalObjects["native_obj"] != 2 || len(p.ExternalFunctions) != 1 || len(p.ExternalObjects) != 1 {
		t.Fatalf("unexpected bindings: %+v", p)
	}
	if _, ok := p.Exports["native_fn"]; ok {
		t.Fatal("native function exported")
	}
	if _, err := LinkIntTranslationUnits([]*IntTranslationUnit{unit}); err == nil || !strings.Contains(err.Error(), "undefined") {
		t.Fatalf("missing binding accepted: %v", err)
	}
}

func TestLinkNativeSymbolsErrors(t *testing.T) {
	function := &IntFunctionDecl{Name: "f", Result: TargetIntType}
	object := &IntObjectDecl{Name: "x", Typ: TargetIntType}
	for _, tc := range []struct {
		name     string
		unit     *IntTranslationUnit
		bindings NativeSymbols
		contains string
	}{
		{"zero function", &IntTranslationUnit{}, NativeSymbols{Functions: map[string]uintptr{"f": 0}}, "zero address"},
		{"zero object", &IntTranslationUnit{}, NativeSymbols{Objects: map[string]uintptr{"x": 0}}, "zero address"},
		{"both categories", &IntTranslationUnit{}, NativeSymbols{Functions: map[string]uintptr{"f": 1}, Objects: map[string]uintptr{"f": 2}}, "both object and function"},
		{"object binding for function", &IntTranslationUnit{Declarations: []*IntFunctionDecl{function}}, NativeSymbols{Objects: map[string]uintptr{"f": 1}}, "both object and function"},
		{"function binding for object", &IntTranslationUnit{Objects: []*IntObjectDecl{object}}, NativeSymbols{Functions: map[string]uintptr{"x": 1}}, "both object and function"},
		{"source function", &IntTranslationUnit{Declarations: []*IntFunctionDecl{{Name: "f", Result: TargetIntType, Definition: &IntFunction{}}}}, NativeSymbols{Functions: map[string]uintptr{"f": 1}}, "duplicate definition"},
		{"tentative object", &IntTranslationUnit{Objects: []*IntObjectDecl{{Name: "x", Typ: TargetIntType, tentative: true}}}, NativeSymbols{Objects: map[string]uintptr{"x": 1}}, "duplicate definition"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := linkIntTranslationUnitsWithSymbols([]*IntTranslationUnit{tc.unit}, tc.bindings)
			if err == nil || !strings.Contains(err.Error(), tc.contains) {
				t.Fatalf("got %v", err)
			}
		})
	}
}

func TestNativeSymbolsDoNotResolveInternalLinkage(t *testing.T) {
	local := &IntFunctionDecl{Name: "f", Result: TargetIntType, Internal: true}
	caller := &IntFunctionDecl{Name: "caller", Result: TargetIntType, Definition: &IntFunction{Body: &IntExpression{Op: "function", Callee: local}}}
	_, err := linkIntTranslationUnitsWithSymbols([]*IntTranslationUnit{{Declarations: []*IntFunctionDecl{local, caller}}}, NativeSymbols{Functions: map[string]uintptr{"f": 1}})
	if err == nil || !strings.Contains(err.Error(), "undefined function") {
		t.Fatalf("got %v", err)
	}
}
