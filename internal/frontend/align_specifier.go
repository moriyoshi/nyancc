package frontend

import "fmt"

// alignmentSpecifier parses either form of alignas, including the deprecated
// spelling _Alignas. This implementation supports alignments up to 64 bytes.
func (p *intParser) alignmentSpecifier() (int, error) {
	p.at++
	if p.startsCTypeName() {
		boundMark := p.arrayBoundMark()
		referenceMark := len(p.internalReferences)
		typ, err := p.parenthesizedCTypeName()
		// alignas(type) uses alignof(type), whose operand is unevaluated.
		p.pendingArrayBounds = p.pendingArrayBounds[:boundMark]
		p.internalReferences = p.internalReferences[:referenceMark]
		if err != nil {
			return 0, err
		}
		if !typ.isCompleteObject() {
			return 0, p.Errorf("alignas requires a complete object type")
		}
		if typ.Align() > 64 {
			return 0, p.Errorf("alignment greater than 64 is unsupported")
		}
		return typ.Align(), nil
	}
	if err := p.expect("("); err != nil {
		return 0, err
	}
	expr, err := p.expression(2)
	if err != nil {
		return 0, err
	}
	if !expr.Typ.IsInteger() {
		return 0, p.Errorf("alignas requires an integer constant expression")
	}
	value, err := EvaluateIntConstant(expr)
	if err != nil {
		return 0, p.Errorf("alignas requires an integer constant expression: %v", err)
	}
	n := exactIntValue(value, expr.Typ)
	if n.Sign() < 0 || !n.IsInt64() || n.Int64() > 64 {
		return 0, p.Errorf("unsupported alignment")
	}
	alignment := int(n.Int64())
	if alignment != 0 && alignment&(alignment-1) != 0 {
		return 0, p.Errorf("alignment must be a power of two")
	}
	if err := p.expect(")"); err != nil {
		return 0, err
	}
	return alignment, nil
}

// checkObjectAlignment checks the combined nonzero specifiers against the
// natural alignment. Incomplete types are checked when completed by the caller.
func checkObjectAlignment(typ CType, alignment int) error {
	if alignment != 0 && typ.Align() > alignment {
		return fmt.Errorf("specified alignment %d is less than the type alignment %d", alignment, typ.Align())
	}
	return nil
}
