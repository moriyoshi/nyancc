package frontend

import (
	"reflect"
	"testing"
)

func TestPlanVLACleanups(t *testing.T) {
	vla := CType{Kind: CArray, Elem: &CType{Kind: CInteger, Width: 32}, Bound: &CArrayBound{}}
	decl := func(i int) *IntStatement { return &IntStatement{Op: "decl", Local: i, Typ: vla} }
	label := &IntStatement{Op: "label", Label: "again"}
	backward := &IntStatement{Op: "goto", Label: "again"}
	forward := &IntStatement{Op: "goto", Label: "out"}
	ret := &IntStatement{Op: "return"}
	cont := &IntStatement{Op: "continue"}
	brk := &IntStatement{Op: "break"}
	switchBreak := &IntStatement{Op: "break"}
	switchBody := &IntStatement{Op: "block", Statements: []*IntStatement{{Op: "case"}, decl(4), switchBreak}}
	loopBody := &IntStatement{Op: "block", Statements: []*IntStatement{decl(3), {Op: "switch", ThenBranch: switchBody}, cont, brk}}
	loop := &IntStatement{Op: "for", Statements: []*IntStatement{decl(2)}, ThenBranch: loopBody}
	inner := &IntStatement{Op: "block", Statements: []*IntStatement{label, decl(1), backward, loop, forward, ret}}
	out := &IntStatement{Op: "label", Label: "out"}
	plan := PlanVLACleanups([]*IntStatement{decl(0), inner, out})
	check := func(name string, got, want []int) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	check("backward goto", plan.Before[backward], []int{1})
	check("forward goto", plan.Before[forward], []int{1})
	check("return", plan.Before[ret], []int{1, 0})
	check("switch break", plan.Before[switchBreak], []int{4})
	check("continue", plan.Before[cont], []int{3})
	check("loop break", plan.Before[brk], []int{3})
	check("switch block exit", plan.After[switchBody], []int{4})
	check("loop body exit", plan.After[loopBody], []int{3})
	check("loop exit", plan.After[loop], []int{2})
	check("inner exit", plan.After[inner], []int{1})
	check("function exit", plan.AtEnd, []int{0})
}

func TestPlanVLACleanupsNestedLabelAndPointer(t *testing.T) {
	vla := CType{Kind: CArray, Elem: &CType{Kind: CInteger, Width: 32}, Bound: &CArrayBound{}}
	pointer := PointerTo(vla)
	jump := &IntStatement{Op: "goto", Label: "inside"}
	ret := &IntStatement{Op: "return"}
	nested := &IntStatement{Op: "label", Label: "inside", ThenBranch: ret}
	plan := PlanVLACleanups([]*IntStatement{{Op: "decl", Local: 1, Typ: vla}, {Op: "decl", Local: 2, Typ: pointer}, jump, nested})
	if len(plan.Before[jump]) != 0 {
		t.Errorf("goto within scope: %v", plan.Before[jump])
	}
	if !reflect.DeepEqual(plan.Before[ret], []int{1}) {
		t.Errorf("return: %v", plan.Before[ret])
	}
}

// Clean-up and defer statements share the plan with VLA releases: entries are
// negative (-1-k indexes plan.cleanups) and run newest first.
func TestPlanScopeActions(t *testing.T) {
	vla := CType{Kind: CArray, Elem: &CType{Kind: CInteger, Width: 32}, Bound: &CArrayBound{}}
	c0 := &IntStatement{Op: "cleanup"} // parameter
	c1 := &IntStatement{Op: "cleanup"} // outer object
	v := &IntStatement{Op: "decl", Local: 5, Typ: vla}
	c2 := &IntStatement{Op: "cleanup"} // the VLA's own clean-up
	d := &IntStatement{Op: "defer", ThenBranch: &IntStatement{Op: "expr"}}
	inner := &IntStatement{Op: "cleanup"}
	brk := &IntStatement{Op: "break"}
	cont := &IntStatement{Op: "continue"}
	outerBrk := &IntStatement{Op: "break"}
	ret := &IntStatement{Op: "return"}
	scopeFor := &IntStatement{Op: "for", ScopeOnly: true, Statements: []*IntStatement{inner},
		ThenBranch: &IntStatement{Op: "block", Statements: []*IntStatement{cont, outerBrk}}}
	loopBody := &IntStatement{Op: "block", Statements: []*IntStatement{scopeFor}}
	loop := &IntStatement{Op: "for", ThenBranch: loopBody}
	plain := &IntStatement{Op: "while", ThenBranch: &IntStatement{Op: "block", Statements: []*IntStatement{brk}}}
	plan := PlanVLACleanups([]*IntStatement{c0, c1, v, c2, d, plain, loop, ret})
	id := func(s *IntStatement) int {
		for k, c := range plan.cleanups {
			if c == s {
				return -1 - k
			}
		}
		t.Fatalf("statement is not in the plan")
		return 0
	}
	check := func(name string, got, want []int) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	check("return", plan.Before[ret], []int{id(d), id(c2), 5, id(c1), id(c0)})
	check("function end", plan.AtEnd, []int{id(d), id(c2), 5, id(c1), id(c0)})
	// break in a while loop leaves nothing: the loop is inside the scope.
	check("while break", plan.Before[brk], nil)
	// break and continue pass through the scope-only for, whose init clean-up
	// they leave, to the enclosing for.
	check("continue", plan.Before[cont], []int{id(inner)})
	check("break", plan.Before[outerBrk], []int{id(inner)})
	check("scope for end", plan.After[scopeFor], []int{id(inner)})
	for _, k := range plan.cleanups {
		if k.Op != "cleanup" && k.Op != "defer" {
			t.Errorf("unexpected plan statement %q", k.Op)
		}
	}
}
