package frontend

// CInitElement is an explicitly initialized scalar subobject.
type CInitElement struct {
	Offset int
	Typ    CType
	Expr   *IntExpression
	Field  *CMember
	Clear  bool // zero this subobject at this point in initializer order
}

func (p *intParser) arrayInitializer(typ CType) ([]CInitElement, error) {
	result := make([]CInitElement, 0)
	state := initState{unions: make(map[unionInitKey]int)}
	if err := p.initObject(typ, 0, nil, &result, &state); err != nil {
		return nil, err
	}
	return result, nil
}

// completeArrayInitializer infers the bound from an initializer when needed.
func (p *intParser) completeArrayInitializer(typ CType) (CType, []CInitElement, error) {
	state := initState{unions: make(map[unionInitKey]int)}
	return p.completeInitializer(typ, &state)
}

func (p *intParser) staticObjectInitializer(obj *IntObjectDecl) error {
	state := initState{unions: make(map[unionInitKey]int), static: true}
	if obj.Typ.IsArray() || p.peek() == "{" {
		var err error
		obj.Typ, obj.ArrayInit, err = p.completeInitializer(obj.Typ, &state)
		return err
	}
	expr, err := p.expression(1)
	if err != nil {
		return err
	}
	return p.staticExpressionInitializer(obj, expr)
}

func (p *intParser) staticExpressionInitializer(obj *IntObjectDecl, expr *IntExpression) error {
	if obj.Typ.IsRecord() {
		state := initState{unions: make(map[unionInitKey]int), static: true}
		obj.ArrayInit = make([]CInitElement, 0)
		return p.copyConstantInitializer(obj.Typ, 0, expr, &obj.ArrayInit, &state)
	}
	var err error
	obj.Initializer, err = p.initializerValue(obj.Typ, nil, expr, &initState{static: true})
	return err
}

func (p *intParser) completeInitializer(typ CType, state *initState) (CType, []CInitElement, error) {
	result := make([]CInitElement, 0)
	if err := p.initObject(typ, 0, nil, &result, state); err != nil {
		return CType{}, nil, err
	}
	if typ.isIncompleteArray() {
		if state.arrayBound == 0 {
			return CType{}, nil, p.Errorf("incomplete array cannot have an empty initializer")
		}
		var err error
		typ, err = ArrayOf(*typ.Elem, state.arrayBound)
		if err != nil {
			return CType{}, nil, p.Errorf("%v", err)
		}
	}
	return typ, result, nil
}

// clearInit removes overridden subobjects, including values omitted by a
// later aggregate initializer, which are implicitly initialized to zero.
//
// Most initializers append elements in increasing offset order, so rescanning
// every earlier element for each new one would be quadratic. The state keeps
// the largest end offset of the elements it has already scanned; when that is
// not past the new subobject nothing can be overridden.
func (s *initState) clearInit(result *[]CInitElement, offset, size int) {
	elems := *result
	if len(elems) == 0 {
		return
	}
	if s.scanOwner != &elems[0] || s.scanned > len(elems) {
		s.scanOwner, s.scanned, s.scanMaxEnd = &elems[0], 0, 0
	}
	for i := s.scanned; i < len(elems); i++ {
		if end := elems[i].Offset + elems[i].storageSize(); end > s.scanMaxEnd {
			s.scanMaxEnd = end
		}
	}
	s.scanned = len(elems)
	if s.scanMaxEnd <= offset {
		return
	}
	out := elems[:0]
	for _, e := range elems {
		end := e.Offset + e.storageSize()
		if end <= offset || e.Offset >= offset+size || ((e.Typ.IsRecord() || e.Clear) && (e.Offset < offset || end > offset+size)) {
			out = append(out, e)
		}
	}
	*result = out
	s.scanOwner, s.copyOwner = nil, nil
}

func (e CInitElement) storageSize() int {
	if e.Field != nil {
		return (e.Field.Shift + e.Field.Bits + 7) / 8
	}
	return e.Typ.Size()
}

// A designator for one field can override it without clearing neighboring
// fields in the same byte. Union-member changes are handled separately.
func (s *initState) clearBitFieldInit(result *[]CInitElement, offset int, field *CMember) {
	s.scanOwner, s.copyOwner = nil, nil
	out := (*result)[:0]
	for _, e := range *result {
		if e.Offset != offset || e.Field != field {
			out = append(out, e)
		}
	}
	*result = out
}

type unionInitKey struct {
	record *CRecord
	offset int
}

type initState struct {
	unions     map[unionInitKey]int
	arrayBound int
	constexpr  bool
	static     bool

	// Cache for clearInit: the first scanned elements all end at or before
	// scanMaxEnd. scanOwner identifies the backing array they live in.
	copyOwner   *CInitElement
	copyScanned int
	copyIdx     []int
	scanOwner   *CInitElement
	scanned     int
	scanMaxEnd  int
}

func (s *initState) resetUnionSelections(typ CType, offset int) {
	for key := range s.unions {
		if key.offset >= offset && key.offset < offset+typ.Size() && containsUnionAt(typ, key.record, key.offset-offset) {
			delete(s.unions, key)
		}
	}
}

func containsUnionAt(typ CType, union *CRecord, offset int) bool {
	if typ.IsArray() {
		return containsUnionAt(*typ.Elem, union, offset%typ.Elem.Size())
	}
	if typ.IsRecord() {
		if typ.Record == union && offset == 0 {
			return true
		}
		for _, field := range typ.Record.Fields {
			if offset >= field.Offset && offset-field.Offset < field.Typ.Size() && containsUnionAt(field.Typ, union, offset-field.Offset) {
				return true
			}
		}
	}
	return false
}

// selectUnion preserves leaves when the same member is designated repeatedly,
// but discards all of them when another union member becomes active.
func (s *initState) selectUnion(typ CType, offset, member int, result *[]CInitElement) {
	if !typ.IsRecord() || !typ.Record.Union {
		return
	}
	key := unionInitKey{typ.Record, offset}
	if old, ok := s.unions[key]; ok && old != member {
		s.clearInit(result, offset, typ.Size())
		s.clearCopiedInit(result, initTarget{typ: typ, offset: offset})
		s.resetUnionSelections(typ.Record.Fields[old].Typ, offset)
	}
	s.unions[key] = member
}

type initTarget struct {
	typ    CType
	offset int
	field  *CMember
}

// clearCopiedInit zeroes the target after an earlier enclosing record copy.
// The copy is retained to initialize the other subobjects it covers.
func (s *initState) clearCopiedInit(result *[]CInitElement, target initTarget) {
	elems := *result
	if len(elems) == 0 {
		return
	}
	// Only record-valued expressions matter, and they are rare, so index them
	// incrementally instead of rescanning every element for each subobject.
	if s.copyOwner != &elems[0] || s.copyScanned > len(elems) {
		s.copyOwner, s.copyScanned, s.copyIdx = &elems[0], 0, s.copyIdx[:0]
	}
	for i := s.copyScanned; i < len(elems); i++ {
		if elems[i].Typ.IsRecord() && elems[i].Expr != nil {
			s.copyIdx = append(s.copyIdx, i)
		}
	}
	s.copyScanned = len(elems)
	end := target.offset + target.typ.Size()
	for _, i := range s.copyIdx {
		prior := &elems[i]
		if prior.Offset < end && target.offset < prior.Offset+prior.storageSize() {
			*result = append(*result, CInitElement{Offset: target.offset, Typ: target.typ, Field: target.field, Clear: true})
			return
		}
	}
}

type initFrame struct {
	typ    CType
	offset int
	next   int
}

func (f *initFrame) selectChild(index int, result *[]CInitElement, state *initState) initTarget {
	f.next = index + 1
	if f.typ.IsArray() {
		if f.typ.isIncompleteArray() && f.next > state.arrayBound {
			state.arrayBound = f.next
		}
		return initTarget{typ: *f.typ.Elem, offset: f.offset + index*f.typ.Elem.Size()}
	}
	state.selectUnion(f.typ, f.offset, index, result)
	if f.typ.Record.Union {
		f.next = len(f.typ.Record.Fields)
	}
	member := &f.typ.Record.Fields[index]
	target := initTarget{typ: member.Typ, offset: f.offset + member.Offset}
	if member.BitField {
		target.field = member
	}
	return target
}

func nextInitTarget(frames []initFrame, result *[]CInitElement, state *initState, braced bool) (initTarget, []initFrame, bool) {
nextFrame:
	for len(frames) > 0 {
		f := &frames[len(frames)-1]
		if f.typ.IsArray() {
			if f.typ.Count == 0 || f.next < f.typ.Count {
				return f.selectChild(f.next, result, state), frames, true
			}
		} else if f.typ.IsRecord() {
			for f.next < len(f.typ.Record.Fields) {
				member := &f.typ.Record.Fields[f.next]
				if member.Flexible || member.Name == "" && !member.Anonymous {
					f.next++
					continue
				}
				selected := f.selectChild(f.next, result, state)
				if !member.Anonymous || braced {
					return selected, frames, true
				}
				// The promoted names participate in initialization, while
				// their anonymous container keeps its physical layout.
				frames = append(frames, initFrame{typ: selected.typ, offset: selected.offset})
				continue nextFrame
			}
		}
		frames = frames[:len(frames)-1]
	}
	return initTarget{}, frames, false
}

func (p *intParser) initObject(typ CType, offset int, field *CMember, result *[]CInitElement, state *initState) error {
	if err := p.enter(); err != nil {
		return err
	}
	defer p.leave()
	if typ.IsAggregate() {
		if typ.IsArray() && p.beginsStringLiteral() {
			expr, err := p.expression(1)
			if err != nil {
				return err
			}
			if !p.canInitializeArrayFromString(typ, expr) {
				return p.Errorf("array initializer requires braces or a compatible string literal")
			}
			return p.initString(typ, offset, expr, result, state)
		}
		if err := p.expect("{"); err != nil {
			return err
		}
		if p.peek() == "}" {
			p.at++
			return nil
		}
		// Each frame remembers the next child of an enclosing aggregate. Keeping
		// the path allows initialization to resume inside nested subobjects.
		frames := []initFrame{{typ: typ, offset: offset}}
		for first := true; ; first = false {
			var selected initTarget
			designated := p.peek() == "[" || p.peek() == "."
			if designated {
				frames = frames[:1]
				for p.peek() == "[" || p.peek() == "." {
					frame := &frames[len(frames)-1]
					var index int
					if p.peek() == "[" {
						if !frame.typ.IsArray() {
							return p.Errorf("array designator applied to non-array")
						}
						p.at++
						e, err := p.expression(1)
						if err != nil {
							return err
						}
						if !e.Typ.IsInteger() {
							return p.Errorf("array designator must be an integer constant")
						}
						value, err := EvaluateIntConstant(e)
						if err != nil {
							return p.Errorf("array designator must be an integer constant")
						}
						n := exactIntValue(value, e.Typ)
						if n.Sign() < 0 || !n.IsInt64() || (frame.typ.Count != 0 && n.Int64() >= int64(frame.typ.Count)) || n.Int64() >= int64(^uint(0)>>1)/int64(frame.typ.Elem.Size()) {
							return p.Errorf("array designator out of bounds")
						}
						index = int(n.Int64())
						if err := p.expect("]"); err != nil {
							return err
						}
					} else {
						if !frame.typ.IsRecord() {
							return p.Errorf("member designator applied to non-record")
						}
						p.at++
						if p.at >= len(p.tokens) || p.tokens[p.at].Kind != ppIdentifier || isCKeyword(p.peek()) {
							return p.Errorf("expected member name")
						}
						name := p.peek()
						p.at++
						path := frame.typ.memberPath(name)
						if len(path) == 0 {
							return p.Errorf("unknown member %s", name)
						}
						for _, parent := range path[:len(path)-1] {
							target := frame.selectChild(parent, result, state)
							frames = append(frames, initFrame{typ: target.typ, offset: target.offset})
							frame = &frames[len(frames)-1]
						}
						index = path[len(path)-1]
						if frame.typ.Record.Fields[index].Flexible {
							return p.Errorf("flexible array member cannot be initialized")
						}
					}
					selected = frame.selectChild(index, result, state)
					if p.peek() == "[" || p.peek() == "." {
						frames = append(frames, initFrame{typ: selected.typ, offset: selected.offset})
					}
				}
				if err := p.expect("="); err != nil {
					return err
				}
			}

			// Parse the complete assignment expression before deciding whether a
			// string literal initializes an array or is part of a scalar value.
			var expr *IntExpression
			stringLiteral := p.beginsStringLiteral()
			if p.peek() != "{" {
				var err error
				expr, err = p.expression(1)
				if err != nil {
					return err
				}
			}
			if first && !designated && stringLiteral && p.canInitializeArrayFromString(typ, expr) {
				if err := p.initString(typ, offset, expr, result, state); err != nil {
					return err
				}
				if p.peek() == "," {
					p.at++
				}
				return p.expect("}")
			}
			if !designated {
				var ok bool
				selected, frames, ok = nextInitTarget(frames, result, state, expr == nil)
				if !ok {
					return p.Errorf("excess aggregate initializer elements")
				}
			}

			// An unbraced scalar expression consumes the next scalar subobject;
			// a compatible record or string expression can consume the whole subobject.
			copyString := stringLiteral && p.canInitializeArrayFromString(selected.typ, expr)
			for expr != nil && selected.typ.IsAggregate() && !copyString && !(selected.typ.IsRecord() && CompatibleCType(selected.typ.Unqualified(), expr.Typ.Unqualified())) {
				frames = append(frames, initFrame{typ: selected.typ, offset: selected.offset})
				var ok bool
				selected, frames, ok = nextInitTarget(frames, result, state, false)
				if !ok {
					return p.Errorf("initializer for aggregate with no elements")
				}
				copyString = stringLiteral && p.canInitializeArrayFromString(selected.typ, expr)
			}
			if selected.field != nil {
				state.clearBitFieldInit(result, selected.offset, selected.field)
			} else {
				state.clearInit(result, selected.offset, selected.typ.Size())
				if selected.typ.IsAggregate() {
					state.resetUnionSelections(selected.typ, selected.offset)
				}
			}
			// A braced initializer or string initializer replaces the whole
			// selected subobject, including omitted members. If an earlier
			// record-valued expression still covers it, zero it after that copy.
			if expr == nil || copyString {
				state.clearCopiedInit(result, selected)
			}
			if copyString {
				if err := p.initString(selected.typ, selected.offset, expr, result, state); err != nil {
					return err
				}
			} else if expr != nil && (state.constexpr || state.static) && selected.typ.IsRecord() {
				if err := p.copyConstantInitializer(selected.typ, selected.offset, expr, result, state); err != nil {
					return err
				}
			} else if expr != nil {
				var err error
				expr, err = p.initializerValue(selected.typ, selected.field, expr, state)
				if err != nil {
					return err
				}
				*result = append(*result, CInitElement{Offset: selected.offset, Typ: selected.typ, Expr: expr, Field: selected.field})
			} else if err := p.initObject(selected.typ, selected.offset, selected.field, result, state); err != nil {
				return err
			}
			if p.peek() != "," {
				break
			}
			p.at++
			if p.peek() == "}" {
				break
			}
		}
		return p.expect("}")
	}
	if p.peek() == "{" {
		p.at++
		if p.peek() == "}" {
			p.at++
			return nil
		}
		if p.peek() == "{" {
			return p.Errorf("scalar initializer cannot contain nested braces")
		}
		if err := p.initObject(typ, offset, field, result, state); err != nil {
			return err
		}
		if p.peek() == "," {
			p.at++
		}
		return p.expect("}")
	}
	e, err := p.expression(1)
	if err != nil {
		return err
	}
	e, err = p.initializerValue(typ, field, e, state)
	if err != nil {
		return err
	}
	*result = append(*result, CInitElement{Offset: offset, Typ: typ, Expr: e, Field: field})
	return nil
}

func (p *intParser) initializerValue(typ CType, field *CMember, expr *IntExpression, state *initState) (*IntExpression, error) {
	if state.constexpr {
		return p.constexprScalarInitializer(typ, field, expr)
	}
	value, err := p.coerceValue(expr, typ)
	if err != nil {
		err = p.Errorf("initializer: %v", err)
	}
	if value != nil {
		value.fenvRound = p.fenvRound
	}
	if err == nil && state.static {
		// Check every written initializer before a later designator can
		// override and remove it from the initialization image.
		if typ.IsComplex() {
			_, err = foldComplexConstant(value, typ)
		} else if typ.IsLongDouble() {
			_, err = FoldLongDoubleConstant(value, typ)
		} else {
			_, err = foldStaticInitializer(typ, value)
		}
		if err != nil {
			return nil, p.Errorf("static initializer: %v", err)
		}
	}
	return value, err
}

func (p *intParser) beginsStringLiteral() bool {
	return p.at < len(p.tokens) && p.tokens[p.at].Kind == ppString
}

func (p *intParser) canInitializeArrayFromString(typ CType, expr *IntExpression) bool {
	if !typ.IsArray() || expr.Op != "string" {
		return false
	}
	elem, target := *expr.Typ.Elem, typ.Elem.Unqualified()
	// All three character types may be initialized from ordinary or UTF-8 strings.
	byteChars := elem.Width == 8 && (target == TargetPlainChar(p.target) || target == targetSChar || target == targetUChar)
	return byteChars || CompatibleCType(elem, target)
}

func (p *intParser) initString(typ CType, offset int, literal *IntExpression, result *[]CInitElement, state *initState) error {
	units := literal.StringUnits
	target := typ.Elem.Unqualified()
	if typ.isIncompleteArray() {
		state.arrayBound = len(units)
		typ.Count = len(units)
	}
	if len(units) > typ.Count+1 {
		return p.Errorf("string literal too long for array")
	}
	if len(units) > typ.Count {
		units = units[:typ.Count]
	}
	for i, v := range units {
		expr := &IntExpression{Op: "literal", Typ: target, Literal: v}
		if state.constexpr {
			expr.Typ = *literal.Typ.Elem
			var err error
			expr, err = p.constexprScalarInitializer(target, nil, expr)
			if err != nil {
				return err
			}
		}
		*result = append(*result, CInitElement{Offset: offset + i*target.Size(), Typ: target, Expr: expr})
	}
	return nil
}
