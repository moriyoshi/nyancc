package frontend

import (
	"strings"
	"testing"
)

func TestThreadLocalLinkage(t *testing.T) {
	tls := &IntObjectDecl{Name: "x", Typ: TargetIntType, ThreadLocal: true}
	regular := &IntObjectDecl{Name: "x", Typ: TargetIntType}
	_, err := LinkIntTranslationUnits([]*IntTranslationUnit{{Objects: []*IntObjectDecl{tls}}, {Objects: []*IntObjectDecl{regular}}})
	if err == nil || !strings.Contains(err.Error(), "conflicting storage") {
		t.Fatalf("got %v", err)
	}
	caller := &IntFunctionDecl{Name: "f", Result: TargetIntType, Definition: &IntFunction{Body: &IntExpression{Op: "object", Object: tls}}}
	units := []*IntTranslationUnit{{Objects: []*IntObjectDecl{tls}, Declarations: []*IntFunctionDecl{caller}}}
	p, err := linkIntTranslationUnitsWithSymbols(units, NativeSymbols{Functions: map[string]uintptr{"x": 123}})
	if err != nil || p.ExternalThreadLocals["x"] != 123 || len(p.ExternalObjects) != 0 {
		t.Fatalf("program %+v error %v", p, err)
	}
	_, err = linkIntTranslationUnitsWithSymbols(units, NativeSymbols{Objects: map[string]uintptr{"x": 123}})
	if err == nil || !strings.Contains(err.Error(), "storage duration") {
		t.Fatalf("got %v", err)
	}
	_, err = foldObjectAddress(&IntExpression{Op: "object", Object: tls})
	if err == nil || !strings.Contains(err.Error(), "thread-local") {
		t.Fatalf("got %v", err)
	}
}
