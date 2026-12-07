package nyancc

import (
	"github.com/moriyoshi/nyanjit"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func (l *intLowerer) checkedIntegerExpression(expr *frontend.IntExpression) (nyanjit.Value, error) {
	address, err := l.expression(expr.Left)
	if err != nil {
		return nyanjit.Value{}, err
	}
	left, err := l.expression(expr.Right)
	if err != nil {
		return nyanjit.Value{}, err
	}
	right, err := l.expression(expr.Otherwise)
	if err != nil {
		return nyanjit.Value{}, err
	}
	typ := *expr.Left.Typ.Elem
	value, overflow := checkedIntegerValue(l.b, expr.Operation, left, right, expr.Right.Typ, expr.Otherwise.Typ, typ)
	if expr.Literal == 0 {
		// Literal 1 is __builtin_*_overflow_p: no object is stored.
		l.storeObjectValue(address, value, typ)
	}
	return overflow, nil
}
