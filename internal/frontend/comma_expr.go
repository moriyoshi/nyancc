package frontend

// fullExpression adds comma sequencing around assignment expressions.
// Argument lists and initializer lists parse assignment expressions directly
// so their separator commas remain visible to the surrounding grammar.
func (p *intParser) fullExpression() (*IntExpression, error) {
	discardPos := p.Position()
	left, err := p.expression(1)
	if err != nil {
		return nil, err
	}
	for p.peek() == "," {
		p.discardCheck(left, discardPos)
		p.at++
		right, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		left, right = p.decay(left), p.decay(right)
		left = &IntExpression{Op: ",", Typ: right.Typ, Left: left, Right: right}
	}
	return left, nil
}
