package nyancc

import (
	"github.com/moriyoshi/nyanjit"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func (l *intLowerer) canTailReturnChoice(stmt *frontend.IntStatement) bool {
	return stmt.Op == "return" && l.inlineExit == nil && !l.result.IsMemoryValue() && scalarChoice(stmt.Expr)
}

func scalarChoice(expr *frontend.IntExpression) bool {
	if expr == nil || !expr.Typ.IsScalar() || expr.Typ.IsMemoryValue() {
		return false
	}
	switch expr.Op {
	case "?:", "&&", "||":
		return true
	}
	return false
}

func (l *intLowerer) reserveTailChoice(expr *frontend.IntExpression) {
	if !scalarChoice(expr) {
		l.reserveExpressionChoices(expr)
		return
	}
	l.reserveExpressionBounds(expr)
	l.reserveExpressionChoices(expr.Left)
	l.reserveTailChoice(expr.Right)
	l.reserveTailChoice(expr.Otherwise)
}

// In a return, each selected arm can return independently. Preserve control
// flow through nested choices without reserving workspace for their results.
func (l *intLowerer) tailChoiceValue(expr *frontend.IntExpression, finish func(nyanjit.Value) error) error {
	if !scalarChoice(expr) {
		value, err := l.expression(expr)
		if err != nil {
			return err
		}
		return finish(value)
	}
	if err := l.evaluateBounds(expr.Bounds); err != nil {
		return err
	}
	return l.branchChoice(expr, func(arm *frontend.IntExpression, constant uint64) error {
		if arm == nil {
			return finish(l.b.ConstBits(uint8(expr.Typ.MachineBits()), constant))
		}
		if expr.Op == "?:" && arm.Typ == expr.Typ {
			// No conversion: do not stack a closure per level of a chain.
			return l.tailChoiceValue(arm, finish)
		}
		return l.tailChoiceValue(arm, func(value nyanjit.Value) error {
			value, err := l.convertChoiceArm(expr, arm, value)
			if err != nil {
				return err
			}
			return finish(value)
		})
	})
}

// Eager selection is safe for integer literals, ordinary register parameters,
// and their integer conversions. Keep all other operands behind a branch.
func (l *intLowerer) canSelectChoice(expr *frontend.IntExpression) bool {
	if !expr.Typ.IsInteger() || !l.canReadChoiceOperand(expr.Right) {
		return false
	}
	return expr.Op != "?:" || l.canReadChoiceOperand(expr.Otherwise)
}

func (l *intLowerer) canReadChoiceOperand(expr *frontend.IntExpression) bool {
	if expr == nil || !expr.Typ.IsInteger() || expr.Typ.Qualifiers()&(frontend.CVolatile|frontend.CAtomic) != 0 ||
		len(expr.Bounds) != 0 {
		return false
	}
	switch expr.Op {
	case "literal":
		return true
	case "parameter":
		return !l.params[expr.Parameter].memory
	case "cast":
		return l.canReadChoiceOperand(expr.Left)
	case "+", "-":
		if expr.Right == nil && expr.Left.Op == "literal" && l.canReadChoiceOperand(expr.Left) {
			_, err := frontend.EvaluateIntConstant(expr)
			return err == nil
		}
	}
	return false
}

func (l *intLowerer) choiceExpression(expr *frontend.IntExpression) (nyanjit.Value, error) {
	b := l.b
	if l.canSelectChoice(expr) {
		condition, err := l.expression(expr.Left)
		if err != nil {
			return nyanjit.Value{}, err
		}
		test := b.PredicateValue(l.zeroPredicate(condition, expr.Left.Typ).Not(), 8)
		yes, err := l.choiceValue(expr, true)
		if err != nil {
			return nyanjit.Value{}, err
		}
		no, err := l.choiceValue(expr, false)
		if err != nil {
			return nyanjit.Value{}, err
		}
		return b.Select(test, yes, no), nil
	}

	slot := l.choices[expr]
	var record nyanjit.Value
	if expr.Typ.IsMemoryValue() {
		record = l.newStackArea(expr.Typ.Size(), expr.Typ.Align())
	}
	done := b.NewLabel()
	err := l.branchChoice(expr, func(arm *frontend.IntExpression, constant uint64) error {
		value, err := l.lowerChoiceArm(expr, arm, constant)
		if err != nil {
			return err
		}
		if expr.Typ.IsMemoryValue() {
			l.copyRecord(record, value, expr.Typ)
		} else if !expr.Typ.IsVoid() {
			b.Set(slot, value)
		}
		b.Jump(done)
		return nil
	})
	if err != nil {
		return nyanjit.Value{}, err
	}
	b.Bind(done)
	if expr.Typ.IsVoid() {
		return l.wordConst(0), nil
	}
	if expr.Typ.IsMemoryValue() {
		return record, nil
	}
	return b.Get(slot), nil
}

func (l *intLowerer) branchChoice(expr *frontend.IntExpression, emit func(arm *frontend.IntExpression, constant uint64) error) error {
	condition, err := l.expression(expr.Left)
	if err != nil {
		return err
	}
	b := l.b
	other := b.NewLabel()
	b.Branch(l.zeroPredicate(condition, expr.Left.Typ), other)
	if err := emit(choiceArm(expr, true)); err != nil {
		return err
	}
	b.Bind(other)
	return emit(choiceArm(expr, false))
}

func choiceArm(expr *frontend.IntExpression, condition bool) (*frontend.IntExpression, uint64) {
	if condition && expr.Op == "||" {
		return nil, 1
	}
	if !condition {
		switch expr.Op {
		case "&&":
			return nil, 0
		case "?:":
			return expr.Otherwise, 0
		}
	}
	return expr.Right, 0
}

func (l *intLowerer) choiceValue(expr *frontend.IntExpression, condition bool) (nyanjit.Value, error) {
	arm, constant := choiceArm(expr, condition)
	return l.lowerChoiceArm(expr, arm, constant)
}

func (l *intLowerer) lowerChoiceArm(expr, arm *frontend.IntExpression, constant uint64) (nyanjit.Value, error) {
	if arm == nil {
		return l.b.ConstBits(uint8(expr.Typ.MachineBits()), constant), nil
	}
	value, err := l.expression(arm)
	if err != nil || expr.Typ.IsMemoryValue() || expr.Typ.IsVoid() {
		return value, err
	}
	return l.convertChoiceArm(expr, arm, value)
}

func (l *intLowerer) convertChoiceArm(expr, arm *frontend.IntExpression, value nyanjit.Value) (nyanjit.Value, error) {
	if expr.Op == "?:" {
		if arm.Typ == expr.Typ {
			// Already the result type; a right-nested chain of N arms
			// would otherwise convert each leaf N times.
			return value, nil
		}
		return l.convertValue(value, arm.Typ, expr.Typ)
	}
	return l.b.PredicateValue(l.zeroPredicate(value, arm.Typ).Not(), uint8(expr.Typ.MachineBits())), nil
}
