package nyancc

import (
	"github.com/moriyoshi/nyanjit"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// statementExpression lowers a GNU statement expression (frontend
// stmt_expr.go): the statements of the body, then the value expression, whose
// result is copied into a variable (or a stack area for a record) before the
// scope actions of the block run, so a clean-up or a VLA release cannot
// change it.
func (l *intLowerer) statementExpression(expr *frontend.IntExpression) (nyanjit.Value, error) {
	b := l.b
	body := expr.Body
	previousAccess, previousRound := l.fenvAccess, l.fenvRound
	l.fenvAccess, l.fenvRound = body.FenvAccess, body.FenvRound
	defer func() { l.fenvAccess, l.fenvRound = previousAccess, previousRound }()
	if err := l.evaluateBounds(body.Bounds); err != nil {
		return nyanjit.Value{}, err
	}
	saved := l.curNode
	defer func() { l.curNode = saved }()
	falls, err := l.statements(body.Statements)
	if err != nil {
		return nyanjit.Value{}, err
	}
	if !falls {
		// The value is unreachable; the code after the expression still
		// needs a block to be emitted into.
		b.Bind(b.NewLabel())
	}
	var record nyanjit.Value
	if expr.Typ.IsMemoryValue() {
		record = l.newStackArea(expr.Typ.Size(), expr.Typ.Align())
	}
	if expr.Left != nil {
		value, err := l.expression(expr.Left)
		if err != nil {
			return nyanjit.Value{}, err
		}
		switch {
		case expr.Typ.IsVoid():
		case expr.Typ.IsMemoryValue():
			l.copyRecord(record, value, expr.Typ)
		default:
			b.Set(l.choices[expr], value)
		}
	}
	if falls {
		if err := l.runScopeActions(l.vlaCleanup.After[body]); err != nil {
			return nyanjit.Value{}, err
		}
	}
	switch {
	case expr.Typ.IsVoid():
		return l.wordConst(0), nil
	case expr.Typ.IsMemoryValue():
		return record, nil
	}
	return b.Get(l.choices[expr]), nil
}
