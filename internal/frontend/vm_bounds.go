package frontend

// A runtime array bound has its own identity, even when the source text is
// identical. A typedef or typeof expression can refer to a previously
// evaluated bound through the same identity.
type CArrayBound struct {
	Expr    *IntExpression // absent for an explicit prototype [*]
	Discard bool           // evaluate a typeof operand without storing a bound
}

func (p *intParser) arrayBoundMark() int { return len(p.pendingArrayBounds) }

func (p *intParser) newArrayBound(expr *IntExpression) *CArrayBound {
	bound := &CArrayBound{Expr: expr}
	p.pendingArrayBounds = append(p.pendingArrayBounds, bound)
	return bound
}

// Taking the bounds of a declarator or type name keeps those evaluations
// local to that syntactic construct, including nested function prototypes.
func (p *intParser) takeArrayBounds(mark int) []*CArrayBound {
	if mark == len(p.pendingArrayBounds) {
		return nil
	}
	bounds := append([]*CArrayBound(nil), p.pendingArrayBounds[mark:]...)
	p.pendingArrayBounds = p.pendingArrayBounds[:mark]
	return bounds
}
