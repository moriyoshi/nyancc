package nyancc

import (
	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// collectSwitchLabels stops at nested switches, whose labels belong to them.
func collectSwitchLabels(stmt *frontend.IntStatement, labels *[]*frontend.IntStatement) {
	if stmt == nil || stmt.Op == "switch" {
		return
	}
	if stmt.Op == "case" || stmt.Op == "default" {
		*labels = append(*labels, stmt)
	}
	for _, child := range stmt.Statements {
		collectSwitchLabels(child, labels)
	}
	collectSwitchLabels(stmt.ThenBranch, labels)
	collectSwitchLabels(stmt.ElseBranch, labels)
}

func (l *intLowerer) switchStatement(stmt *frontend.IntStatement) (bool, error) {
	b := l.b
	value, err := l.expression(stmt.Expr)
	if err != nil {
		return false, err
	}
	typ := frontend.TargetPromote(stmt.Expr.Typ)
	value = convertValue(b, value, stmt.Expr.Typ, typ)
	var labels []*frontend.IntStatement
	collectSwitchLabels(stmt.ThenBranch, &labels)
	control := loopLabels{switchBlock: true}
	for _, marker := range labels {
		l.caseLabels[marker] = b.NewLabel()
	}
	var fallback nyanjit.Label
	for _, marker := range labels {
		if marker.Op == "default" {
			fallback = l.caseLabels[marker]
		}
	}
	if fallback == (nyanjit.Label{}) {
		fallback = l.ensureLabel(&control.done)
	}
	for _, marker := range labels {
		if marker.Op == "case" {
			want := scalarConstant(b, typ, marker.CaseValue)
			b.Branch(b.Compare(value, ir.BranchEqual, want), l.caseLabels[marker])
		}
	}
	// The lexical prefix is reachable only by a goto into it.
	dead := b.NewLabel()
	b.Jump(fallback)
	b.Bind(dead)
	l.loops = append(l.loops, control)
	falls, err := l.statement(stmt.ThenBranch)
	control = l.loops[len(l.loops)-1]
	l.loops = l.loops[:len(l.loops)-1]
	if err != nil {
		return false, err
	}
	if falls {
		b.Jump(l.ensureLabel(&control.done))
	}
	return l.finishLoop(control), nil
}
