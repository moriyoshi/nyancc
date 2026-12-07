package nyancc

import (
	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/builder"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func (l *intLowerer) ensureLabel(label *nyanjit.Label) nyanjit.Label {
	if *label == (nyanjit.Label{}) {
		*label = l.b.NewLabel()
	}
	return *label
}

func (l *intLowerer) loopStatement(stmt *frontend.IntStatement) (bool, error) {
	b := l.b
	loop := loopLabels{transparent: stmt.ScopeOnly}
	scoped := false
	if stmt.Op == "do" {
		scoped = l.openAsyncSafe(stmt)
		body := b.NewLabel()
		b.Jump(body)
		b.Bind(body)
		loop, err := l.loopBody(stmt, loop)
		if err != nil {
			return false, err
		}
		if loop.next != (nyanjit.Label{}) {
			b.Bind(loop.next)
			if err := l.branchOnLoopExit(stmt, l.ensureLabel(&loop.done)); err != nil {
				return false, err
			}
			b.Jump(body)
		}
		return l.closeAsyncSafe(scoped, l.finishLoop(loop)), nil
	}

	if stmt.Op == "for" {
		falls, err := l.statements(stmt.Statements)
		if err != nil || !falls {
			return falls, err
		}
	}
	scoped = l.openAsyncSafe(stmt)
	test := b.NewLabel()
	b.Jump(test)
	b.Bind(test)
	if stmt.Expr != nil {
		if err := l.branchOnLoopExit(stmt, l.ensureLabel(&loop.done)); err != nil {
			return false, err
		}
	}
	if stmt.Update == nil {
		loop.next = test
	}
	loop, err := l.loopBody(stmt, loop)
	if err != nil {
		return false, err
	}
	if stmt.Update != nil && loop.next != (nyanjit.Label{}) {
		b.Bind(loop.next)
		if _, err := l.expression(stmt.Update); err != nil {
			return false, err
		}
		b.Jump(test)
	}
	return l.closeAsyncSafe(scoped, l.finishLoop(loop)), nil
}

// openAsyncSafe opens an async-safe scope around a loop of a go_abi body, so
// that the Go runtime can preempt the loop (nyanjit docs/ir.md 7.1; without
// it a loop with no call stalls every stop-the-world). A scope cannot be left
// by a jump to a label outside it, and the Builder does not return from inside
// one, so a loop whose body has a return, a goto or a label, and a function
// with a context (an exit ladder), keep the plain lowering: such a loop is not
// preemptible (docs/GOROUTINES.md). A switch inside the loop is fine: its
// labels are made when it is lowered, inside the scope.
func (l *intLowerer) openAsyncSafe(stmt *frontend.IntStatement) bool {
	if !l.goABI || l.hasCtx || l.inline != nil || !asyncSafeLoop(stmt) {
		return false
	}
	l.b.Enter(builder.AsyncSafe)
	return true
}

// closeAsyncSafe leaves the scope that openAsyncSafe opened.
func (l *intLowerer) closeAsyncSafe(scoped, falls bool) bool {
	if !scoped {
		return falls
	}
	if !falls {
		l.b.Bind(l.b.NewLabel())
	}
	l.b.Leave()
	return falls
}

// asyncSafeLoop reports whether the loop stays inside its scope: no return,
// no jump to a label that was reserved outside it, and no case label of a
// switch that is outside the loop (a switch inside the loop is fine).
func asyncSafeLoop(stmt *frontend.IntStatement) bool {
	ok := true
	var walk func(*frontend.IntStatement, int)
	walk = func(s *frontend.IntStatement, switches int) {
		if s == nil || !ok {
			return
		}
		switch s.Op {
		case "goto", "label", "cleanup", "defer", "return":
			ok = false
			return
		case "switch":
			switches++
		case "case", "default":
			if switches == 0 {
				ok = false
				return
			}
		}
		for _, body := range frontend.StatementExpressionBodies(s) {
			walk(body, switches)
		}
		for _, child := range s.Statements {
			walk(child, switches)
		}
		walk(s.ThenBranch, switches)
		walk(s.ElseBranch, switches)
	}
	for _, s := range stmt.Statements {
		walk(s, 0)
	}
	walk(stmt.ThenBranch, 0)
	return ok
}

func (l *intLowerer) loopBody(stmt *frontend.IntStatement, loop loopLabels) (loopLabels, error) {
	l.loops = append(l.loops, loop)
	falls, err := l.statement(stmt.ThenBranch)
	loop = l.loops[len(l.loops)-1]
	l.loops = l.loops[:len(l.loops)-1]
	if err == nil && falls {
		l.b.Jump(l.ensureLabel(&loop.next))
	}
	return loop, err
}

func (l *intLowerer) finishLoop(loop loopLabels) bool {
	if loop.done == (nyanjit.Label{}) {
		return false
	}
	l.b.Bind(loop.done)
	return true
}

func (l *intLowerer) branchOnLoopExit(stmt *frontend.IntStatement, done nyanjit.Label) error {
	condition, err := l.expression(stmt.Expr)
	if err != nil {
		return err
	}
	l.b.Branch(l.zeroPredicate(condition, stmt.Expr.Typ), done)
	return nil
}
