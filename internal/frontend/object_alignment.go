package frontend

import "fmt"

// Alignment belongs to an object declaration. It neither changes the
// object's type nor affects the ABI of a parameter passed by value.
type objectAlignment struct {
	Alignment    int
	explicitZero bool
}

func (s cStorage) objectAlignment() objectAlignment {
	return objectAlignment{Alignment: s.alignment, explicitZero: s.hasAlignment && s.alignment == 0}
}

func (s cStorage) checkAlignment(typ CType) error {
	if !s.hasAlignment {
		return nil
	}
	if s.kind == "typedef" || s.kind == "register" || typ.IsFunction() || typ.IsVoid() {
		return fmt.Errorf("alignment specifier requires an object or member declaration without typedef or register")
	}
	return checkObjectAlignment(typ, s.alignment)
}

func (a objectAlignment) Specified() bool {
	return a.Alignment != 0 || a.explicitZero
}

func (a *objectAlignment) merge(b objectAlignment) error {
	if a.Alignment != 0 && b.Alignment != 0 && a.Alignment != b.Alignment {
		return fmt.Errorf("conflicting object alignments %d and %d", a.Alignment, b.Alignment)
	}
	a.Alignment = max(a.Alignment, b.Alignment)
	a.explicitZero = a.explicitZero || b.explicitZero
	return nil
}

func (a objectAlignment) validate(typ CType, defined, alignedDefinition bool) error {
	if err := checkObjectAlignment(typ, a.Alignment); err != nil {
		return err
	}
	if a.explicitZero && a.Alignment != 0 && typ.Align() != 0 && a.Alignment != typ.Align() {
		return fmt.Errorf("alignas(0) conflicts with alignment %d", a.Alignment)
	}
	if defined && a.Specified() && !alignedDefinition {
		return fmt.Errorf("object definition must specify the declared alignment")
	}
	return nil
}
