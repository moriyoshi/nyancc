package frontend

import (
	"fmt"
	"strings"
)

func isCLvalue(e *IntExpression) bool {
	if e.Typ.IsFunction() || e.Typ.IsVoid() {
		return false
	}
	switch e.Op {
	case "local", "parameter", "object", "deref", "string", "compound_literal":
		return true
	case "member":
		return isCLvalue(e.Left)
	}
	return false
}

// DecayCValue applies array-to-pointer and function-to-pointer conversion with
// LP64 pointers (the code generator's model); the parser uses (*intParser).decay.
func DecayCValue(e *IntExpression) *IntExpression { return decayValue(e, PointerTo) }

func (p *intParser) decay(e *IntExpression) *IntExpression { return decayValue(e, p.target.PointerTo) }

func decayValue(e *IntExpression, pointerTo func(CType) CType) *IntExpression {
	if e.Typ.IsFunction() {
		return &IntExpression{Op: "funcaddr", Typ: pointerTo(e.Typ), Left: e}
	}
	if e.Typ.IsArray() {
		return &IntExpression{Op: "decay", Typ: pointerTo(*e.Typ.Elem), Left: e}
	}
	// Lvalue conversion discards only the object's own qualifiers, leaving
	// qualifiers on any pointed-to type intact. Copy rather than mutate the
	// expression, which can still be needed as an assignment target.
	if isCLvalue(e) && e.Typ.IsAtomic() {
		return &IntExpression{Op: "atomic_read", Typ: e.Typ.Unqualified(), Left: e}
	}
	if isCLvalue(e) && e.Typ.IsMemoryValue() && e.Typ.Qualifiers()&CVolatile != 0 {
		return &IntExpression{Op: "volatile_record", Typ: e.Typ.Unqualified(), Left: e}
	}
	if isCLvalue(e) && e.Typ.Qualifiers() != 0 {
		value := *e
		value.Typ = e.Typ.Unqualified()
		return &value
	}
	return e
}

// promoteCInteger applies integer promotions to an expression, preserving the
// declared machine type on the member node used to load a bit-field.
func promoteCInteger(e *IntExpression) *IntExpression {
	if !e.Typ.IsInteger() {
		return e
	}
	typ := TargetPromote(e.Typ)
	if e.Op == "member" && e.Member != nil && e.Member.BitField {
		base := e.Typ.Unqualified()
		// Enumeration bit-fields use the rank of their underlying integer
		// type, but their declared width still limits the values to promote.
		if base.Enum != nil {
			base = base.Enum.Base
		}
		if base == TargetUInt && e.Member.Bits < TargetIntType.Width {
			typ = TargetIntType
		}
	}
	if typ != e.Typ {
		return &IntExpression{Op: "cast", Typ: typ, Left: e}
	}
	return e
}

// Arithmetic operators already promote ordinary integer types when computing
// their result; only bit-fields need an explicit cast to carry their width.
func promoteCBitField(e *IntExpression) *IntExpression {
	if isCBitField(e) {
		return promoteCInteger(e)
	}
	return e
}

func isCBitField(e *IntExpression) bool {
	return e.Op == "member" && e.Member != nil && e.Member.BitField
}

// defaultArgumentCValue applies the default argument promotions after the
// ordinary array and function conversions.
func (p *intParser) defaultArgumentCValue(e *IntExpression) (*IntExpression, error) {
	e = p.decay(e)
	if e.Typ.IsRecord() {
		if e.Typ.Size() == 0 {
			return nil, fmt.Errorf("variadic argument has incomplete record type")
		}
		return e, nil
	}
	if !scalarCValue(e) {
		return nil, fmt.Errorf("variadic argument requires a supported scalar type")
	}
	typ := e.Typ.Unqualified()
	if typ.IsInteger() {
		e = promoteCInteger(e)
		typ = e.Typ
	} else if typ == TargetFloat {
		typ = p.target.Double()
	}
	if typ != e.Typ {
		e = &IntExpression{Op: "cast", Typ: typ, Left: e}
	}
	return e, nil
}

func nullCValue(e *IntExpression) bool {
	if e.Op == "literal" && e.Typ.IsNullptr() {
		return true
	}
	if e.Op == "cast" && e.Typ.IsPointer() && e.Typ.Qualifiers() == 0 && e.Typ.Elem.IsVoid() && e.Typ.Elem.Qualifiers() == 0 {
		e = e.Left
	}
	if !e.Typ.IsInteger() {
		return false
	}
	n, err := EvaluateIntConstant(e)
	return err == nil && n == 0
}

// bsearchResult supplies the type used by the bsearch macro's typeof.
// Only const on the element affects the result's pointed-to type.
func (p *intParser) bsearchResult() (*IntExpression, error) {
	pos := p.Position()
	p.at++
	if err := p.expect("("); err != nil {
		return nil, err
	}
	base, err := p.expression(1)
	if err != nil {
		return nil, err
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	base = p.decay(base)
	result := TargetVoid
	if base.Typ.IsPointer() && !base.Typ.Elem.IsFunction() {
		result.Qual = base.Typ.Elem.Qualifiers() & CConst
	} else if !base.Typ.IsNullptr() && !nullCValue(base) {
		return nil, pos.Errorf("bsearch base requires an object pointer or a null pointer constant")
	}
	return p.postfixTail(&IntExpression{Op: "literal", Typ: p.target.PointerTo(result)})
}

// coerceValue is coerceCValue plus the GNU conversion between a function
// pointer and void * (assignment, initialisation, argument passing), which
// gcc accepts as an extension: with SourceOptions.GNU it is a cast with the
// warning WarnFunctionPointerToVoid; strict C23 keeps the constraint error.
// A null pointer constant and qualifiers are handled as for any pointer.
func (p *intParser) coerceValue(e *IntExpression, to CType) (*IntExpression, error) {
	if p.gnu && to.IsPointer() {
		d := p.decay(e)
		if d.Typ.IsPointer() && !nullCValue(d) && (to.Elem.IsFunction() && d.Typ.Elem.IsVoid() || to.Elem.IsVoid() && d.Typ.Elem.IsFunction()) {
			if p.advisor != nil {
				p.advisor.report(p.Position(), "warning: ISO C forbids conversion between a function pointer and 'void *'")
			}
			return &IntExpression{Op: "cast", Typ: to.Unqualified(), Left: d}, nil
		}
	}
	return p.coerceCValue(e, to)
}

func (p *intParser) coerceCValue(e *IntExpression, to CType) (*IntExpression, error) {
	e = p.decay(e)
	if to.IsRecord() && to.Size() > 0 && e.Typ.IsRecord() && CompatibleCType(to.Unqualified(), e.Typ.Unqualified()) {
		return e, nil
	}
	if to.IsArithmetic() && e.Typ.IsArithmetic() {
		if (to.IsComplex() || e.Typ.IsComplex()) && to.Unqualified() != e.Typ.Unqualified() || to.IsLongDouble() != e.Typ.IsLongDouble() {
			return &IntExpression{Op: "cast", Typ: to.Unqualified(), Left: e}, nil
		}
		return e, nil
	}
	if to.IsBool() && (e.Typ.IsPointer() || e.Typ.IsNullptr()) {
		return e, nil
	}
	if to.IsNullptr() && (e.Typ.IsNullptr() || nullCValue(e)) {
		return &IntExpression{Op: "cast", Typ: to.Unqualified(), Left: e}, nil
	}
	if to.IsPointer() {
		if e.Typ.IsNullptr() {
			return &IntExpression{Op: "cast", Typ: to.Unqualified(), Left: e}, nil
		}
		if e.Typ.IsPointer() && assignablePointers(to, e.Typ) {
			return e, nil
		}
		if nullCValue(e) {
			return &IntExpression{Op: "literal", Typ: to}, nil
		}
	}
	return nil, fmt.Errorf("incompatible value types %s and %s", e.Typ.Name, to.Name)
}

// Assignment may add qualifiers to the immediately pointed-to type, but
// cannot discard them or add them at deeper pointer levels.
func assignablePointers(to, from CType) bool {
	if !to.IsPointer() || !from.IsPointer() {
		return false
	}
	// Atomicity is part of the object type. A conversion through void *
	// preserves const, volatile, and restrict qualifiers.
	missing := from.Elem.Qualifiers() &^ to.Elem.Qualifiers()
	return missing&^CAtomic == 0 && (compatiblePointerTargets(to, from) || voidObjectPointers(to, from))
}

func compatiblePointerTargets(a, b CType) bool {
	return a.IsPointer() && b.IsPointer() && a.Elem.IsAtomic() == b.Elem.IsAtomic() && CompatibleCType(a.Elem.Unqualified(), b.Elem.Unqualified())
}

func conditionalPointerType(a, b CType) (CType, bool) {
	if !compatiblePointerTargets(a, b) && !voidObjectPointers(a, b) {
		return CType{}, false
	}
	base := a.Elem.Unqualified()
	if b.Elem.IsVoid() {
		base = b.Elem.Unqualified()
	} else if !base.IsVoid() {
		base = compositeCType(base, b.Elem.Unqualified())
	}
	qualifiers := a.Elem.Qualifiers() | b.Elem.Qualifiers()
	if base.IsVoid() {
		qualifiers &^= CAtomic
	}
	base, err := qualifyCType(base, qualifiers)
	if err != nil {
		return CType{}, false
	}
	result := PointerTo(base)
	result.Width, result.MaxAlign = a.Width, a.MaxAlign
	return result, true
}

// A pointer to void converts implicitly to and from any object pointer.
func voidObjectPointers(a, b CType) bool {
	return a.IsPointer() && b.IsPointer() &&
		((a.Elem.IsVoid() && !b.Elem.IsFunction()) || (b.Elem.IsVoid() && !a.Elem.IsFunction()))
}

func scalarCValue(e *IntExpression) bool {
	return e.Typ.IsScalar()
}

func (p *intParser) incrementCValue(kind, op string, operand *IntExpression) (*IntExpression, error) {
	if !operand.Typ.IsInteger() && !operand.Typ.IsFloating() && !operand.Typ.IsPointer() {
		return nil, p.Errorf("%s requires a real or pointer operand", op)
	}
	one := &IntExpression{Op: "literal", Typ: TargetIntType, Literal: 1}
	return p.updateCValue(kind, op[:1], operand, one)
}

// updateCValue preserves the lvalue once; lowering reads and stores through it.
func (p *intParser) updateCValue(kind, op string, left, right *IntExpression) (*IntExpression, error) {
	if !isCLvalue(left) || !left.Typ.isModifiable() || !scalarCValue(left) {
		return nil, p.Errorf("update requires a modifiable scalar lvalue")
	}
	// A pointer RHS is never valid for a compound assignment, including
	// integer += pointer and pointer -= pointer.
	if p.decay(right).Typ.IsPointer() {
		return nil, p.Errorf("update requires an integer right operand")
	}
	calc, err := p.binaryCValue(op, left, right)
	if err != nil {
		return nil, err
	}
	if _, err = p.coerceCValue(calc, left.Typ); err != nil {
		return nil, p.Errorf("update: %v", err)
	}
	return &IntExpression{Op: kind, Operation: calc.Op, CalcType: calc.Typ, Typ: left.Typ.Unqualified(), Left: left, Right: calc.Right}, nil
}

func compoundOperator(op string) string {
	switch op {
	case "+=", "-=", "*=", "/=", "%=", "&=", "^=", "|=", "<<=", ">>=":
		return op[:len(op)-1]
	}
	return ""
}

func (p *intParser) unary() (*IntExpression, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	op := p.peek()
	if p.gnu && isGNUBuiltinPrefix(op) {
		e, ok, err := p.gnuBuiltin()
		if ok || err != nil {
			return e, err
		}
		op = p.peek()
	}
	if strings.HasPrefix(op, "__nyancc_atomic_") {
		e, err := p.atomicBuiltin()
		if err != nil {
			return nil, err
		}
		return p.postfixTail(e)
	}
	switch op {
	case "__nyancc_assert_condition":
		return p.assertCondition()
	case "__nyancc_bsearch_result":
		return p.bsearchResult()
	case "__nyancc_inf", "__nyancc_inff", "__nyancc_infl",
		"__nyancc_nan", "__nyancc_nanf", "__nyancc_nanl",
		"__nyancc_snan", "__nyancc_snanf", "__nyancc_snanl":
		return p.specialFloatConstant(op)
	case "__nyancc_flt_rounds":
		p.at++
		if err := p.expect("("); err != nil {
			return nil, err
		}
		if err := p.expect(")"); err != nil {
			return nil, err
		}
		return p.postfixTail(&IntExpression{Op: FltRoundsOperation, Typ: TargetIntType})
	case "__nyancc_cimag", "__nyancc_conj", "__nyancc_cproj":
		p.at++
		if err := p.expect("("); err != nil {
			return nil, err
		}
		arg, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		if err := p.expect(")"); err != nil {
			return nil, err
		}
		arg = p.decay(arg)
		if !arg.Typ.IsComplex() {
			return nil, p.Errorf("%s requires a complex operand", op)
		}
		typ := arg.Typ.Unqualified()
		if op == "__nyancc_cimag" {
			typ = typ.ComplexComponent()
		}
		return p.postfixTail(&IntExpression{Op: "complex_" + strings.TrimPrefix(op, "__nyancc_"), Typ: typ, Left: arg})
	case "__nyancc_cmplx", "__nyancc_cmplxf", "__nyancc_cmplxl":
		p.at++
		if err := p.expect("("); err != nil {
			return nil, err
		}
		real, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		if err = p.expect(","); err != nil {
			return nil, err
		}
		imag, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		if err = p.expect(")"); err != nil {
			return nil, err
		}
		component := p.target.Double()
		if op == "__nyancc_cmplxf" {
			component = TargetFloat
		}
		if op == "__nyancc_cmplxl" {
			component = LongDoubleType(p.target)
		}
		real, err = p.coerceCValue(real, component)
		if err != nil {
			return nil, p.Errorf("complex real component: %v", err)
		}
		imag, err = p.coerceCValue(imag, component)
		if err != nil {
			return nil, p.Errorf("complex imaginary component: %v", err)
		}
		return p.postfixTail(&IntExpression{Op: "complex", Typ: ComplexType(component), Left: real, Right: imag})
	case "__nyancc_ckd_add":
		return p.checkedIntegerBuiltin("+")
	case "__nyancc_ckd_sub":
		return p.checkedIntegerBuiltin("-")
	case "__nyancc_ckd_mul":
		return p.checkedIntegerBuiltin("*")
	}
	if op == "__nyancc_va_start" || op == "__nyancc_va_arg" || op == "__nyancc_va_copy" || op == "__nyancc_va_end" {
		e, err := p.vaBuiltin()
		if err != nil || op != "__nyancc_va_arg" {
			return e, err
		}
		// va_arg is a primary expression: va_arg(ap, struct S).member, a
		// subscript or a call through a function pointer may follow it.
		return p.postfixTail(e)
	}
	if op == "__nyancc_offsetof" {
		return p.offsetofExpr()
	}
	if op == "sizeof" || op == "alignof" || op == "_Alignof" {
		return p.sizeOrAlign()
	}
	if p.startsCTypeName() || p.startsCompoundStorage() {
		boundMark := p.arrayBoundMark()
		storage, typ, err := p.compoundTypeName()
		if err != nil {
			return nil, err
		}
		bounds := p.takeArrayBounds(boundMark)
		if p.peek() == "{" {
			e, err := p.compoundLiteral(typ, storage)
			if err != nil {
				return nil, err
			}
			e.Bounds = bounds
			return p.postfixTail(e)
		}
		if storage.kind != "" || storage.constexpr || storage.threadLocal || storage.hasAlignment {
			return nil, p.Errorf("storage or alignment specifier requires a compound literal")
		}
		if !typ.IsArithmetic() && !typ.IsPointer() && !typ.IsNullptr() && !typ.IsVoid() {
			return nil, p.Errorf("cast requires a scalar destination type")
		}
		operand, err := p.unary()
		if err != nil {
			return nil, err
		}
		operand = p.decay(operand)
		if operand.Typ.IsNullptr() && !typ.IsNullptr() && !typ.IsPointer() && !typ.IsBool() && !typ.IsVoid() {
			return nil, p.Errorf("invalid cast from nullptr_t")
		}
		if typ.IsNullptr() && !operand.Typ.IsNullptr() && !nullCValue(operand) {
			return nil, p.Errorf("cast to nullptr_t requires a null pointer constant")
		}
		if !typ.IsVoid() && !scalarCValue(operand) {
			return nil, p.Errorf("cast requires a scalar operand")
		}
		if (typ.IsPointer() && (operand.Typ.IsFloating() || operand.Typ.IsComplex())) || ((typ.IsFloating() || typ.IsComplex()) && operand.Typ.IsPointer()) {
			return nil, p.Errorf("cast between pointer and floating type is invalid")
		}
		return &IntExpression{Op: "cast", Typ: typ.Unqualified(), Left: operand, Bounds: bounds}, nil
	}
	switch op {
	case "++", "--":
		p.at++
		e, err := p.unary()
		if err != nil {
			return nil, err
		}
		return p.incrementCValue("compound", op, e)
	case "&", "*", "+", "-", "~", "!":
		pos := p.Position()
		p.at++
		e, err := p.unary()
		if err != nil {
			return nil, err
		}
		if op == "&" {
			if e.Typ.IsFunction() {
				return &IntExpression{Op: "funcaddr", Typ: p.target.PointerTo(e.Typ), Left: e}, nil
			}
			if e.Op == "deref" {
				pointer := e.Left
				// &* yields the pointer value without accessing its target.
				// A cast to the same type keeps an lvalue operand from
				// making the result an lvalue too (6.5.4.2).
				if isCLvalue(pointer) {
					return &IntExpression{Op: "cast", Typ: pointer.Typ, Left: pointer}, nil
				}
				return pointer, nil
			}
			if isCBitField(e) {
				return nil, p.Errorf("cannot take address of a bit-field")
			}
			if err := p.checkRegisterAddress(e, pos); err != nil {
				return nil, err
			}
			if !isCLvalue(e) {
				return nil, p.Errorf("address requires an lvalue")
			}
			return &IntExpression{Op: "addr", Typ: p.target.PointerTo(e.Typ), Left: e}, nil
		}
		e = p.decay(e)
		if op == "*" {
			if !e.Typ.IsPointer() {
				return nil, p.Errorf("dereference requires a pointer")
			}
			return &IntExpression{Op: "deref", Typ: *e.Typ.Elem, Left: e}, nil
		}
		if op == "!" {
			if !scalarCValue(e) {
				return nil, p.Errorf("logical negation requires a scalar")
			}
			return &IntExpression{Op: op, Typ: TargetIntType, Left: e}, nil
		}
		if !e.Typ.IsArithmetic() || (op == "~" && !e.Typ.IsInteger()) {
			return nil, p.Errorf("invalid operand to unary %s", op)
		}
		if e.Typ.IsInteger() {
			e = promoteCBitField(e)
		}
		typ := e.Typ
		if typ.IsInteger() {
			typ = TargetPromote(typ)
		}
		return &IntExpression{Op: op, Typ: typ, Left: e}, nil
	}
	start := p.at
	e, err := p.primary()
	if err != nil {
		return nil, err
	}
	bare := p.at == start+1 && p.tokens[start].Kind == ppIdentifier && e.Op == "function"
	return p.postfixTailWithBare(e, bare)
}

// Members inherit the storage class of their containing object. Dereferencing
// a register pointer, however, designates the pointed-to object instead.
func (p *intParser) checkRegisterAddress(e *IntExpression, pos SourcePosition) error {
	var register bool
	switch e.Op {
	case "local":
		register = p.locals[e.Local].register
	case "compound_literal", "parameter":
		register = e.register
	case "member":
		return p.checkRegisterAddress(e.Left, pos)
	}
	// The storage class in a parameter list takes effect only for a
	// definition. Keep the use even if it is folded away by sizeof.
	if e.registerAddress != nil && *e.registerAddress == (SourcePosition{}) {
		*e.registerAddress = pos
	}
	if register {
		return pos.Errorf("cannot take address of a register object")
	}
	return nil
}

func (p *intParser) postfixTail(e *IntExpression) (*IntExpression, error) {
	return p.postfixTailWithBare(e, false)
}

func (p *intParser) postfixTailWithBare(e *IntExpression, bare bool) (*IntExpression, error) {
	var err error
	for p.peek() == "(" || p.peek() == "[" || p.peek() == "." || p.peek() == "->" || p.peek() == "++" || p.peek() == "--" {
		op := p.peek()
		wasBare := bare
		bare = false
		p.at++
		if op == "(" {
			site := p.callSiteAt(wasBare)
			designator := e
			e = p.decay(e)
			if !e.Typ.IsPointer() || !e.Typ.Elem.IsFunction() {
				return nil, p.Errorf("call requires a function or function pointer")
			}
			fn := e.Typ.Elem.Function
			if fn.Result.IsRecord() && fn.Result.Size() == 0 {
				return nil, p.Errorf("call has incomplete return type")
			}
			for _, param := range fn.Params {
				if param.Typ.IsRecord() && param.Typ.Size() == 0 {
					return nil, p.Errorf("call has incomplete parameter type")
				}
			}
			var args []*IntExpression
			if p.peek() != ")" {
				for {
					arg, err := p.expression(1)
					if err != nil {
						return nil, err
					}
					if len(args) < len(fn.Params) {
						arg, err = p.coerceValue(arg, fn.Params[len(args)].Typ.Unqualified())
					} else if fn.Variadic {
						arg, err = p.defaultArgumentCValue(arg)
					} else {
						return nil, p.Errorf("too many arguments")
					}
					if err != nil {
						return nil, p.Errorf("argument %d: %v", len(args)+1, err)
					}
					args = append(args, arg)
					if p.peek() != "," {
						break
					}
					p.at++
				}
			}
			if err := p.expect(")"); err != nil {
				return nil, err
			}
			if len(args) < len(fn.Params) {
				return nil, p.Errorf("function expects %d arguments, got %d", len(fn.Params), len(args))
			}
			call := &IntExpression{Op: "call", Typ: fn.Result.Unqualified(), Arguments: args, DirectCall: wasBare && designator.Op == "function"}
			call.Site = site
			if call.DirectCall && len(p.contextRefs) != 0 {
				if p.contextCalled == nil {
					p.contextCalled = make(map[*IntExpression]bool)
				}
				p.contextCalled[designator] = true
			}
			if designator.Op == "function" {
				call.Callee = designator.Callee
			} else {
				call.Left = e
			}
			e = call
			continue
		}
		if op == "++" || op == "--" {
			e, err = p.incrementCValue("postupdate", op, e)
			if err != nil {
				return nil, err
			}
			continue
		}
		if op != "[" {
			if op == "->" {
				e = p.decay(e)
				if !e.Typ.IsPointer() {
					return nil, p.Errorf("-> requires a pointer to a record")
				}
				e = &IntExpression{Op: "deref", Typ: *e.Typ.Elem, Left: e}
			}
			if !e.Typ.IsRecord() {
				return nil, p.Errorf("%s requires a record operand", op)
			}
			name, err := p.identifier()
			if err != nil {
				return nil, err
			}
			member, ok := e.Typ.member(name)
			if !ok {
				return nil, p.Errorf("record has no member %q", name)
			}
			p.useMember(e.Typ, name, p.tokens[p.at-1].Pos)
			memberType, err := qualifyCType(member.Typ, e.Typ.Qualifiers()&^CAtomic)
			if err != nil {
				return nil, p.Errorf("member qualification: %v", err)
			}
			e = &IntExpression{Op: "member", Typ: memberType, Left: e, Member: member}
			continue
		}
		i, err := p.fullExpression()
		if err != nil {
			return nil, err
		}
		if err = p.expect("]"); err != nil {
			return nil, err
		}
		sum, err := p.binaryCValue("+", e, i)
		if err != nil {
			return nil, err
		}
		if !sum.Typ.IsPointer() {
			return nil, p.Errorf("subscript requires a pointer and an integer")
		}
		e = &IntExpression{Op: "deref", Typ: *sum.Typ.Elem, Left: sum}
	}
	return e, nil
}

func (p *intParser) expression(min int) (result *IntExpression, err error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer p.leave()
	defer func() {
		if result != nil {
			result.fenvRound = p.fenvRound
		}
	}()
	left, err := p.unary()
	if err != nil {
		return nil, err
	}
	for {
		op := p.peek()
		if binaryOp := compoundOperator(op); binaryOp != "" && min <= 1 {
			p.at++
			right, err := p.expression(1)
			if err != nil {
				return nil, err
			}
			left, err = p.updateCValue("compound", binaryOp, left, right)
			if err != nil {
				return nil, err
			}
			continue
		}
		if op == "=" && min <= 1 {
			if !isCLvalue(left) || !left.Typ.isModifiable() {
				return nil, p.Errorf("assignment requires a modifiable lvalue")
			}
			p.at++
			right, err := p.expression(1)
			if err != nil {
				return nil, err
			}
			right, err = p.coerceValue(right, left.Typ)
			if err != nil {
				return nil, p.Errorf("assignment: %v", err)
			}
			left = &IntExpression{Op: "=", Typ: left.Typ.Unqualified(), Left: left, Right: right}
			continue
		}
		if op == "?" && min <= 2 {
			left = p.decay(left)
			if !scalarCValue(left) {
				return nil, p.Errorf("conditional requires a scalar condition")
			}
			p.at++
			yes, err := p.fullExpression()
			if err != nil {
				return nil, err
			}
			if err = p.expect(":"); err != nil {
				return nil, err
			}
			no, err := p.expression(2)
			if err != nil {
				return nil, err
			}
			yes, no = p.decay(yes), p.decay(no)
			var typ CType
			switch {
			case yes.Typ.IsVoid() && no.Typ.IsVoid():
				typ = yes.Typ
			case yes.Typ.IsArithmetic() && no.Typ.IsArithmetic():
				yes, no = promoteCBitField(yes), promoteCBitField(no)
				typ = CommonArithmeticType(yes.Typ, no.Typ)
				if typ.IsLongDouble() || typ.IsComplex() {
					yes, _ = p.coerceCValue(yes, typ)
					no, _ = p.coerceCValue(no, typ)
				}
			case yes.Typ.IsRecord() && no.Typ.IsRecord() && CompatibleCType(yes.Typ.Unqualified(), no.Typ.Unqualified()):
				typ = compositeCType(yes.Typ.Unqualified(), no.Typ.Unqualified())
			case yes.Typ.IsNullptr() && no.Typ.IsNullptr():
				typ = p.target.Nullptr()
			case yes.Typ.IsPointer() && (nullCValue(no) || no.Typ.IsNullptr()):
				typ = yes.Typ
				no, _ = p.coerceCValue(no, typ)
			case no.Typ.IsPointer() && (nullCValue(yes) || yes.Typ.IsNullptr()):
				typ = no.Typ
				yes, _ = p.coerceCValue(yes, typ)
			default:
				var ok bool
				typ, ok = conditionalPointerType(yes.Typ, no.Typ)
				if !ok {
					return nil, p.Errorf("incompatible conditional operands")
				}
			}
			left = &IntExpression{Op: "?:", Typ: typ, Left: left, Right: yes, Otherwise: no}
			continue
		}
		prec := intPrecedence(op)
		if prec == 0 || prec+1 < min {
			break
		}
		prec++
		p.at++
		right, err := p.expression(prec + 1)
		if err != nil {
			return nil, err
		}
		left, err = p.binaryCValue(op, left, right)
		if err != nil {
			return nil, err
		}
	}
	return left, nil
}

func (p *intParser) binaryCValue(op string, left, right *IntExpression) (*IntExpression, error) {
	left, right = p.decay(left), p.decay(right)
	if op == "&&" || op == "||" {
		if !scalarCValue(left) || !scalarCValue(right) {
			return nil, p.Errorf("logical operator requires scalar operands")
		}
		return &IntExpression{Op: op, Typ: TargetIntType, Left: left, Right: right}, nil
	}
	if op == "+" || op == "-" {
		if op == "+" && left.Typ.IsInteger() && right.Typ.IsPointer() {
			left, right = right, left
		}
		if left.Typ.IsPointer() && right.Typ.IsInteger() {
			if !left.Typ.Elem.isCompleteObject() {
				return nil, p.Errorf("pointer arithmetic requires a complete object type")
			}
			pointerOp := "ptradd"
			if op == "-" {
				pointerOp = "ptrsub"
			}
			return &IntExpression{Op: pointerOp, Typ: left.Typ, Left: left, Right: promoteCBitField(right)}, nil
		}
		if op == "-" && left.Typ.IsPointer() && right.Typ.IsPointer() && compatiblePointerTargets(left.Typ, right.Typ) {
			if !left.Typ.Elem.isCompleteObject() || !right.Typ.Elem.isCompleteObject() {
				return nil, p.Errorf("pointer arithmetic requires a complete object type")
			}
			return &IntExpression{Op: "ptrdiff", Typ: p.target.PtrdiffType(), Left: left, Right: right}, nil
		}
	}
	comparison := op == "==" || op == "!=" || op == "<" || op == "<=" || op == ">" || op == ">="
	if (op == "==" || op == "!=") && (left.Typ.IsNullptr() || right.Typ.IsNullptr()) && !left.Typ.IsPointer() && !right.Typ.IsPointer() {
		if (left.Typ.IsNullptr() && (right.Typ.IsNullptr() || nullCValue(right))) || (right.Typ.IsNullptr() && nullCValue(left)) {
			if !left.Typ.IsNullptr() {
				left, _ = p.coerceCValue(left, p.target.Nullptr())
			}
			if !right.Typ.IsNullptr() {
				right, _ = p.coerceCValue(right, p.target.Nullptr())
			}
			return &IntExpression{Op: op, Typ: TargetIntType, Left: left, Right: right}, nil
		}
	}
	if comparison && (left.Typ.IsPointer() || right.Typ.IsPointer()) {
		if op == "==" || op == "!=" {
			if left.Typ.IsPointer() && (nullCValue(right) || right.Typ.IsNullptr()) {
				right, _ = p.coerceCValue(right, left.Typ)
			}
			if right.Typ.IsPointer() && (nullCValue(left) || left.Typ.IsNullptr()) {
				left, _ = p.coerceCValue(left, right.Typ)
			}
		}
		if !left.Typ.IsPointer() || !right.Typ.IsPointer() || (!compatiblePointerTargets(left.Typ, right.Typ) && !((op == "==" || op == "!=") && voidObjectPointers(left.Typ, right.Typ))) || ((op != "==" && op != "!=") && left.Typ.Elem.IsFunction()) {
			return nil, p.Errorf("incompatible pointer comparison")
		}
		return &IntExpression{Op: op, Typ: TargetIntType, Left: left, Right: right}, nil
	}
	if !left.Typ.IsArithmetic() || !right.Typ.IsArithmetic() {
		return nil, p.Errorf("operator %s requires arithmetic operands", op)
	}
	if (op == "%" || op == "&" || op == "|" || op == "^" || op == "<<" || op == ">>") && (!left.Typ.IsInteger() || !right.Typ.IsInteger()) {
		return nil, p.Errorf("operator %s requires integer operands", op)
	}
	if (op == "<" || op == "<=" || op == ">" || op == ">=") && (left.Typ.IsComplex() || right.Typ.IsComplex()) {
		return nil, p.Errorf("operator %s requires real operands", op)
	}
	left, right = promoteCBitField(left), promoteCBitField(right)
	typ := CommonArithmeticType(left.Typ, right.Typ)
	if op == "<<" || op == ">>" {
		typ = TargetPromote(left.Typ)
	}
	if comparison {
		typ = TargetIntType
	}
	return &IntExpression{Op: op, Typ: typ, Left: left, Right: right}, nil
}
