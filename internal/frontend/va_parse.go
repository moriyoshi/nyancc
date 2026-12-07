package frontend

// nativeVaListType describes the target ABI's public va_list object. Keep a
// single record identity per translation unit for declarations and arguments.
func (p *intParser) nativeVaListType() (CType, error) {
	if p.vaListType.Size() != 0 {
		return p.vaListType, nil
	}
	ptr := p.target.PointerTo(TargetVoid)
	if p.target.VaList == VaListPointer {
		p.vaListType = p.target.PointerTo(TargetPlainChar(p.target))
		return p.vaListType, nil
	}
	rec := &CRecord{Tag: "__nyancc_va_list_record"}
	var fields []CMember
	switch p.target.VaList {
	case VaListSysVAMD64:
		fields = []CMember{{Name: "gp_offset", Typ: TargetUInt}, {Name: "fp_offset", Typ: TargetUInt}, {Name: "overflow_arg_area", Typ: ptr}, {Name: "reg_save_area", Typ: ptr}}
	case VaListAAPCS64:
		fields = []CMember{{Name: "stack", Typ: ptr}, {Name: "gr_top", Typ: ptr}, {Name: "vr_top", Typ: ptr}, {Name: "gr_offs", Typ: TargetIntType}, {Name: "vr_offs", Typ: TargetIntType}}
	default:
		return CType{}, p.Errorf("va_list is unsupported on target %q", p.target.Arch)
	}
	if err := LayoutRecordForTarget(rec, fields, p.target); err != nil {
		return CType{}, p.Errorf("invalid va_list layout: %v", err)
	}
	typ := RecordType(rec)
	if p.target.VaList == VaListSysVAMD64 {
		typ, _ = ArrayOf(typ, 1)
	}
	p.vaListType = typ
	return typ, nil
}

// vaListAddress returns a pointer to the ABI record, including the adjusted
// pointer type of an amd64 va_list function parameter.
func (p *intParser) vaListAddress(e *IntExpression) (*IntExpression, error) {
	typ, err := p.nativeVaListType()
	if err != nil {
		return nil, err
	}
	if typ.IsArray() {
		if e.Typ.IsArray() && CompatibleCType(e.Typ, typ) && isCLvalue(e) && e.Typ.Qualifiers() == 0 {
			return p.decay(e), nil
		}
		if e.Typ.IsPointer() && CompatibleCType(*e.Typ.Elem, *typ.Elem) {
			return p.decay(e), nil
		}
	} else if CompatibleCType(e.Typ, typ) && isCLvalue(e) && e.Typ.isModifiable() {
		return &IntExpression{Op: "addr", Typ: p.target.PointerTo(typ), Left: e}, nil
	}
	return nil, p.Errorf("variadic operation requires a modifiable va_list")
}

func (p *intParser) vaBuiltin() (*IntExpression, error) {
	op := p.peek()[len("__nyancc_"):]
	p.at++
	if op == "va_start" && !p.inVariadicFunction {
		return nil, p.Errorf("va_start requires a variadic function")
	}
	if err := p.expect("("); err != nil {
		return nil, err
	}
	arg, err := p.expression(1)
	if err != nil {
		return nil, err
	}
	left, err := p.vaListAddress(arg)
	if err != nil {
		return nil, err
	}
	if p.gnu && op == "va_start" && p.peek() == "," {
		// GNU __builtin_va_start(ap, last): the last named parameter is not
		// needed by this implementation.
		p.at++
		if _, err := p.expression(1); err != nil {
			return nil, err
		}
	}
	e := &IntExpression{Op: op, Typ: TargetVoid, Left: left}
	switch op {
	case "va_arg":
		if err := p.expect(","); err != nil {
			return nil, err
		}
		base, err := p.objectType()
		if err != nil {
			return nil, err
		}
		name, _, typ, err := p.declarator(base, true)
		if err != nil {
			return nil, err
		}
		if name != "" {
			return nil, p.Errorf("va_arg requires a type name")
		}
		if typ.IsArray() || (typ.IsRecord() && typ.Size() == 0) {
			return nil, p.Errorf("va_arg requires a complete non-array type")
		}
		if !typ.IsRecord() && !typ.IsArithmetic() && !typ.IsPointer() && !typ.IsNullptr() {
			return nil, p.Errorf("va_arg requires a supported object type")
		}
		e.Typ = typ.Unqualified()
	case "va_copy":
		if err := p.expect(","); err != nil {
			return nil, err
		}
		arg, err := p.expression(1)
		if err != nil {
			return nil, err
		}
		e.Right, err = p.vaListAddress(arg)
		if err != nil {
			return nil, err
		}
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	if op == "va_arg" && e.Typ.IsRecord() {
		seen := false
		for _, record := range p.vaArgRecords {
			if record == e.Typ.Record {
				seen = true
				break
			}
		}
		if !seen {
			p.vaArgRecords = append(p.vaArgRecords, e.Typ.Record)
		}
	}
	return e, nil
}
