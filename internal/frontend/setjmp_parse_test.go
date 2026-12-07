package frontend

import (
	"testing"
)

func TestValidateSetjmpContexts(t *testing.T) {
	call := func() *IntExpression {
		return &IntExpression{Op: "call", DirectCall: true, Callee: &IntFunctionDecl{Name: "__nyancc_setjmp"}, Typ: TargetIntType}
	}
	lit := func(v uint64) *IntExpression { return &IntExpression{Op: "literal", Typ: TargetIntType, Literal: v} }
	binary := func(op string, a, b *IntExpression) *IntExpression {
		return &IntExpression{Op: op, Typ: TargetIntType, Left: a, Right: b}
	}
	local := func(t CType) *IntExpression { return &IntExpression{Op: "local", Typ: t} }
	assign := func(l, r *IntExpression) *IntExpression {
		return &IntExpression{Op: "=", Typ: l.Typ, Left: l, Right: r}
	}
	cases := []struct {
		name  string
		stmt  *IntStatement
		valid bool
	}{
		{"if", &IntStatement{Op: "if", Expr: call()}, true},
		{"not while", &IntStatement{Op: "while", Expr: &IntExpression{Op: "!", Typ: TargetIntType, Left: call()}}, true},
		{"switch comparison", &IntStatement{Op: "switch", Expr: binary("!=", call(), binary("+", lit(1), lit(2)))}, true},
		{"reversed comparison", &IntStatement{Op: "do", Expr: binary("<", lit(1), call())}, true},
		{"statement", &IntStatement{Op: "expr", Expr: call()}, true},
		{"void cast", &IntStatement{Op: "expr", Expr: &IntExpression{Op: "cast", Typ: TargetVoid, Left: call()}}, true},
		{"return", &IntStatement{Op: "return", Expr: call()}, false},
		{"untyped initializer", &IntStatement{Op: "decl", Expr: call()}, false},
		{"int initializer", &IntStatement{Op: "decl", Typ: TargetIntType, Expr: call()}, true},
		{"long initializer", &IntStatement{Op: "decl", Typ: TargetLong, Expr: call()}, true},
		{"bool initializer", &IntStatement{Op: "decl", Typ: TargetBool, Expr: call()}, true},
		{"float initializer", &IntStatement{Op: "decl", Typ: TargetDouble, Expr: call()}, false},
		{"bit-precise initializer", &IntStatement{Op: "decl", Typ: bitIntType(5, false), Expr: call()}, false},
		{"pointer initializer", &IntStatement{Op: "decl", Typ: PointerTo(TargetIntType), Expr: call()}, false},
		{"for declaration", &IntStatement{Op: "for", Statements: []*IntStatement{{Op: "decl", Typ: TargetIntType, Expr: call()}}}, false},
		{"initializer sum", &IntStatement{Op: "decl", Typ: TargetIntType, Expr: binary("+", lit(1), call())}, false},
		{"initializer cast", &IntStatement{Op: "decl", Typ: TargetIntType, Expr: &IntExpression{Op: "cast", Typ: TargetLong, Left: call()}}, false},
		{"assignment", &IntStatement{Op: "expr", Expr: assign(local(TargetIntType), call())}, true},
		{"assignment to global", &IntStatement{Op: "expr", Expr: assign(&IntExpression{Op: "object", Typ: TargetLong}, call())}, true},
		{"assignment to element", &IntStatement{Op: "expr", Expr: assign(&IntExpression{Op: "[]", Typ: TargetIntType}, call())}, false},
		{"assignment to dereference", &IntStatement{Op: "expr", Expr: assign(&IntExpression{Op: "*", Typ: TargetIntType}, call())}, false},
		{"assignment sum", &IntStatement{Op: "expr", Expr: assign(local(TargetIntType), binary("+", lit(1), call()))}, false},
		{"assignment to float", &IntStatement{Op: "expr", Expr: assign(local(TargetDouble), call())}, false},
		{"compound assignment", &IntStatement{Op: "expr", Expr: &IntExpression{Op: "+=", Typ: TargetIntType, Left: local(TargetIntType), Right: call()}}, false},
		{"assignment in condition", &IntStatement{Op: "if", Expr: assign(local(TargetIntType), call())}, false},
		{"assignment in for init", &IntStatement{Op: "for", Statements: []*IntStatement{{Op: "expr", Expr: assign(local(TargetIntType), call())}}}, false},
		{"chained assignment", &IntStatement{Op: "expr", Expr: assign(local(TargetIntType), assign(local(TargetIntType), call()))}, false},
		{"nonconstant comparison", &IntStatement{Op: "if", Expr: binary("==", call(), &IntExpression{Op: "local", Typ: TargetIntType})}, false},
		{"nested condition", &IntStatement{Op: "if", Expr: binary("&&", call(), lit(1))}, false},
		{"cast condition", &IntStatement{Op: "if", Expr: &IntExpression{Op: "cast", Typ: TargetLong, Left: call()}}, false},
		{"comparison statement", &IntStatement{Op: "expr", Expr: binary("==", call(), lit(0))}, false},
		{"for init", &IntStatement{Op: "for", Statements: []*IntStatement{{Op: "expr", Expr: call()}}}, false},
		{"for update", &IntStatement{Op: "for", Update: call()}, false},
		{"label", &IntStatement{Op: "label", ThenBranch: &IntStatement{Op: "expr", Expr: call()}}, true},
		{"nested argument", &IntStatement{Op: "if", Expr: &IntExpression{Op: "call", DirectCall: true, Callee: &IntFunctionDecl{Name: "__nyancc_setjmp"}, Arguments: []*IntExpression{call()}}}, false},
		{"array initializer", &IntStatement{Op: "decl", ArrayInit: []CInitElement{{Expr: call()}}}, false},
		{"array bound", &IntStatement{Op: "vm_bounds", Bounds: []*CArrayBound{{Expr: call()}}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			seen, err := validateSetjmpContexts(tc.stmt, nil)
			if !seen || (err == nil) != tc.valid {
				t.Fatalf("seen=%v err=%v, valid=%v", seen, err, tc.valid)
			}
		})
	}
}

func TestSetjmpComparisonConstantFold(t *testing.T) {
	call := &IntExpression{Op: "call", DirectCall: true, Callee: &IntFunctionDecl{Name: "__nyancc_setjmp"}, Typ: TargetIntType}
	cond := &IntExpression{Op: "==", Typ: TargetIntType, Left: call, Right: &IntExpression{Op: "+", Typ: TargetIntType, Left: &IntExpression{Op: "literal", Typ: TargetIntType, Literal: 1}, Right: &IntExpression{Op: "literal", Typ: TargetIntType, Literal: 2}}}
	seen, err := validateSetjmpContexts(&IntStatement{Op: "if", Expr: cond}, nil)
	if !seen || err != nil || cond.Right.Op != "literal" || cond.Right.Literal != 3 {
		t.Fatalf("seen=%v err=%v rhs=%+v", seen, err, cond.Right)
	}
}
