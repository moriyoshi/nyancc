package frontend

import (
	"fmt"
	"strconv"
)

// Materialize string literals and referenced __func__ objects before linking
// so their addresses can be used in generated code and static initializers.
func MaterializeStringObjects(unit *IntTranslationUnit) {
	var count int
	functionNames := make(map[*IntObjectDecl]bool)
	// Identical literals share one object (C 6.4.5p7 leaves this unspecified;
	// the storage is read-only, so sharing cannot be observed by a valid program).
	merged := make(map[string]*IntObjectDecl)
	WalkUnitExpressions(unit, func(expr *IntExpression) {
		if expr.Op == "object" && expr.Object.functionNameObject && !functionNames[expr.Object] {
			functionNames[expr.Object] = true
			unit.Objects = append(unit.Objects, expr.Object)
		}
		if expr.Op == "string" {
			typ := *expr.Typ.Elem
			key := fmt.Sprintf("%s/%v/%d/%v", typ.Name, typ.Unsigned, typ.Size(), expr.StringUnits)
			if obj := merged[key]; obj != nil {
				expr.Op = "object"
				expr.Object = obj
				expr.StringUnits = nil
				return
			}
			init := make([]CInitElement, len(expr.StringUnits))
			for i, value := range expr.StringUnits {
				init[i] = CInitElement{
					Offset: i * typ.Size(),
					Typ:    typ,
					Expr:   &IntExpression{Op: "literal", Typ: typ, Literal: value},
				}
			}
			obj := &IntObjectDecl{
				Name:          "$string." + strconv.Itoa(count),
				Typ:           expr.Typ,
				Internal:      true,
				ArrayInit:     init,
				stringLiteral: true,
			}
			count++
			merged[key] = obj
			unit.Objects = append(unit.Objects, obj)
			expr.Op = "object"
			expr.Object = obj
			expr.StringUnits = nil
		}
	})
}

// ReadOnly reports whether the object's storage can be placed in read-only
// data: string literals, __func__, and const-qualified objects with static
// storage (not thread-local). An object with a volatile or atomic subobject
// stays writable, since hardware or other code may change it.
func (o *IntObjectDecl) ReadOnly() bool {
	if o.ThreadLocal {
		return false
	}
	if o.stringLiteral || o.functionNameObject {
		return true
	}
	return o.Typ.Qualifiers()&CConst != 0 && !o.Typ.containsVolatileOrAtomic()
}

func (t CType) containsVolatileOrAtomic() bool {
	if t.Qualifiers()&(CVolatile|CAtomic) != 0 || t.Qual&(CVolatile|CAtomic) != 0 {
		return true
	}
	if t.IsArray() {
		return t.Elem.containsVolatileOrAtomic()
	}
	if t.IsRecord() {
		for _, field := range t.Record.Fields {
			if field.Typ.containsVolatileOrAtomic() {
				return true
			}
		}
	}
	return false
}
