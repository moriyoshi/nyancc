package frontend

import "strings"

// alloca (docs/IMPLEMENTATION_DEFINED.md, "alloca"). The built-in is parsed
// into an expression of op "alloca": Left is the size converted to
// unsigned long, Literal the alignment in bytes (16 or more, a power of two).
// The blocks are heap-backed and live until the function returns: the first
// use gives the function a hidden local, the head of the list of its blocks,
// and a synthesized declaration at the very start of the body. The
// declaration is a scope action like a VLA's, the outermost one, so every
// exit edge (return, falling off the end, a raise through the function's
// record, the exit ladders of a go_abi body) frees the list after all other
// scope actions have run.

const (
	// AllocaDefaultAlign is the alignment of a block of plain alloca.
	AllocaDefaultAlign = 16
	// AllocaMaxAlign bounds __builtin_alloca_with_align.
	AllocaMaxAlign = 1 << 16
)

// allocaBuiltinKind reports how many arguments the built-in spelled name
// takes (0: not an alloca built-in, or not available in this mode).
func (p *intParser) allocaBuiltinKind(name string) (args int, ok bool) {
	base := ""
	switch {
	case strings.HasPrefix(name, "__nyancc_alloca"):
		base = strings.TrimPrefix(name, "__nyancc_")
	case strings.HasPrefix(name, "__builtin_alloca") && p.gnu:
		base = strings.TrimPrefix(name, "__builtin_")
	default:
		return 0, false
	}
	switch base {
	case "alloca":
		return 1, true
	case "alloca_with_align":
		return 2, true
	case "alloca_with_align_and_max":
		return 3, true
	}
	return 0, false
}

// allocaCall parses the arguments of an alloca built-in; the name has been
// consumed.
func (p *intParser) allocaCall(name string, args int, pos SourcePosition) (*IntExpression, error) {
	if p.currentFunctionName == "" {
		return nil, pos.Errorf("%s is only available inside a function body", name)
	}
	if p.peek() != "(" {
		return nil, pos.Errorf("%s is a built-in; its address cannot be taken", name)
	}
	p.at++
	var operands [3]*IntExpression
	for i := 0; i < args; i++ {
		if i > 0 {
			if err := p.expect(","); err != nil {
				return nil, err
			}
		}
		operand, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		operand = p.decay(operand)
		if !operand.Typ.IsInteger() {
			return nil, pos.Errorf("%s argument %d requires an integer", name, i+1)
		}
		operands[i] = operand
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	align := uint64(AllocaDefaultAlign)
	for i := 1; i < args; i++ {
		value, err := EvaluateIntConstant(operands[i])
		if err != nil {
			return nil, pos.Errorf("%s argument %d requires an integer constant expression: %v", name, i+1, err)
		}
		n := exactIntValue(value, operands[i].Typ)
		if i == 2 {
			continue // the maximum size is advisory and ignored
		}
		if n.Sign() <= 0 || !n.IsInt64() || n.Int64()%8 != 0 || n.Int64()/8 > AllocaMaxAlign || n.Int64()/8&(n.Int64()/8-1) != 0 {
			return nil, pos.Errorf("%s alignment must be a power of two number of bits, from 8 to %d", name, AllocaMaxAlign*8)
		}
		align = max(align, uint64(n.Int64()/8))
	}
	size := &IntExpression{Op: "cast", Typ: p.target.SizeType(), Left: operands[0]}
	return &IntExpression{Op: "alloca", Typ: p.target.PointerTo(TargetVoid), Left: size, Literal: align, Local: p.allocaList()}, nil
}

// allocaList returns the index of the function's hidden list-head local,
// making it on first use.
func (p *intParser) allocaList() int {
	if p.allocaListLocal == 0 {
		p.locals = append(p.locals, IntLocal{Typ: p.target.PointerTo(TargetVoid), AllocaList: true})
		p.allocaListLocal = len(p.locals)
	}
	return p.allocaListLocal - 1
}

// allocaDeclaration is the statement that opens the function-wide scope of
// the block list, or nil when the function has no alloca.
func (p *intParser) allocaDeclaration(pos SourcePosition) *IntStatement {
	if p.allocaListLocal == 0 {
		return nil
	}
	return &IntStatement{Op: "decl", Pos: pos, Typ: p.target.PointerTo(TargetVoid), Local: p.allocaListLocal - 1, AllocaList: true}
}
