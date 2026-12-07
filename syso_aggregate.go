package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"go/token"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// sysoAggregateTypes builds Go carriers for native record values. Direct
// bindings also check the PureGo argument and result register layouts.
type sysoAggregateTypes struct {
	arch     string
	names    map[*frontend.CRecord]string
	goAligns map[*frontend.CRecord]int
	reserved map[string]bool
	nextName int
	records  []*frontend.CRecord
	decls    []string
	// checks holds the compile-time layout assertions of every declaration;
	// unsafeName is the spelling of the unsafe package in the generated file.
	checks     []string
	unsafeName string
}

func newSysoAggregateTypes(arch string) *sysoAggregateTypes {
	return &sysoAggregateTypes{arch: arch, names: make(map[*frontend.CRecord]string), goAligns: make(map[*frontend.CRecord]int), unsafeName: "unsafe"}
}

// goType returns an empty string for unsupported types. Only flat, naturally
// laid out structs of ordinary scalar fields are accepted; in particular,
// unions, bit fields, arrays, nested records and explicit packing are excluded.
func (r *sysoAggregateTypes) goType(t frontend.CType) string {
	return r.aggregateType(t, true, nil)
}

// goMemoryType returns a Go type with the same byte layout as t, even
// when the record is not supported by PureGo's register call trampoline.
// Unions and records with bit-fields or anonymous members use byte arrays.
// Nested records and fixed-size arrays can contain those carriers.
// Nyancc's atomic members use the underlying value representation with the
// atomic type's C alignment enforced by the enclosing layout.
func (r *sysoAggregateTypes) goMemoryType(t frontend.CType) string {
	return r.aggregateType(t, false, make(map[*frontend.CRecord]bool))
}

func (r *sysoAggregateTypes) aggregateType(t frontend.CType, register bool, visiting map[*frontend.CRecord]bool) string {
	if !register && t.IsArray() {
		if t.Elem == nil || t.Bound != nil || t.Count <= 0 {
			return ""
		}
		elem := r.aggregateType(*t.Elem, false, visiting)
		if elem == "" || t.Elem.Size() <= 0 || t.Count > math.MaxInt/t.Elem.Size() {
			return ""
		}
		return fmt.Sprintf("[%d]%s", t.Count, elem)
	}
	if !t.IsRecord() {
		if !register {
			return goMemoryScalarType(t.Unqualified())
		}
		return sysoScalarType(t)
	}
	rec := t.Record
	if rec == nil || !rec.Complete || len(rec.Fields) == 0 || rec.Bytes <= 0 {
		return ""
	}
	if goOpaqueRecord(rec) {
		if register || t.ContainsFlexibleArray() {
			return ""
		}
		return r.rememberRecord(rec, 1, fmt.Sprintf("[%d]byte", rec.Bytes), nil)
	}
	if !register {
		if visiting[rec] {
			return ""
		}
		visiting[rec] = true
		defer delete(visiting, rec)
	}
	// PureGo's amd64 argument marshaler concatenates fields without inserting
	// alignment gaps. Integer-only records can represent those gaps as blank
	// byte fields without changing either eightbyte's INTEGER class.
	integerOnly := true
	for _, field := range rec.Fields {
		if field.Typ.IsFloating() || field.Typ.IsComplex() || field.Typ.IsAggregate() {
			integerOnly = false
		}
	}
	var fields strings.Builder
	offset, alignment, goAlign, floatCount, floatWidth := 0, 1, 1, 0, 0
	fieldNames := goAggregateFieldNames(rec)
	var layoutFields []goLayoutField
	for index, field := range rec.Fields {
		ft := field.Typ
		if field.BitField || field.Anonymous || field.Flexible || register && (ft.IsAtomic() || ft.IsAggregate()) {
			return ""
		}
		ftype := sysoScalarType(ft)
		if !register {
			ftype = r.aggregateType(ft, false, visiting)
		}
		if ftype == "" || ft.Size() <= 0 || ft.Align() <= 0 || register && ft.Align() > 8 {
			return ""
		}
		fieldAlign := max(ft.Align(), field.Alignment)
		if register && fieldAlign != ft.Align() {
			return ""
		}
		fieldGoAlign := r.memoryAlignment(ft)
		if fieldGoAlign <= 0 || fieldGoAlign > fieldAlign {
			return ""
		}
		aligned := goAssemblyAlign(offset, fieldAlign)
		if r.arch == "amd64" && aligned != offset {
			if !integerOnly && register {
				return ""
			}
			if integerOnly {
				for ; offset < aligned; offset++ {
					fields.WriteString("_ uint8\n")
				}
			}
		}
		if !register && goAssemblyAlign(offset, fieldGoAlign) != aligned {
			fmt.Fprintf(&fields, "_ [%d]byte\n", aligned-offset)
		}
		offset = aligned
		if offset != field.Offset {
			return ""
		}
		offset += ft.Size()
		alignment = max(alignment, fieldAlign)
		goAlign = max(goAlign, fieldGoAlign)
		if ft.IsFloating() {
			floatCount++
			if floatWidth == 0 {
				floatWidth = ft.Width
			} else if floatWidth != ft.Width {
				floatWidth = -1
			}
		}
		fmt.Fprintf(&fields, "%s %s\n", fieldNames[index], ftype)
		layoutFields = append(layoutFields, goLayoutField{cName: field.Name, goName: fieldNames[index], offset: field.Offset})
	}
	if alignment != rec.Alignment || goAssemblyAlign(offset, alignment) != rec.Bytes {
		return ""
	}
	if !register && goAssemblyAlign(offset, goAlign) != rec.Bytes {
		fmt.Fprintf(&fields, "_ [%d]byte\n", rec.Bytes-offset)
	}
	if register && r.arch == "arm64" && floatCount > 0 && (floatCount != len(rec.Fields) || floatWidth < 0 || floatCount > 4) {
		return ""
	}
	if register && (rec.Bytes > 32 || rec.Bytes > 16 && (r.arch != "arm64" || floatCount == 0 || floatCount != len(rec.Fields) || floatCount > 4 || floatWidth < 0)) {
		return ""
	}
	return r.rememberRecord(rec, goAlign, "struct {\n"+fields.String()+"}", layoutFields)
}

// Use the C object representation where members overlap, occupy only
// part of a storage unit or have no direct Go field name.
func goOpaqueRecord(rec *frontend.CRecord) bool {
	if rec.Union {
		return true
	}
	for _, field := range rec.Fields {
		if field.BitField || field.Anonymous {
			return true
		}
	}
	return false
}

// rememberRecord names a validated declaration and queues its layout
// assertions: size, alignment and, for a struct, every field offset. fields is
// nil for a byte-array carrier, which has no fields to check.
func (r *sysoAggregateTypes) rememberRecord(rec *frontend.CRecord, goAlign int, declaration string, fields []goLayoutField) string {
	if name := r.names[rec]; name != "" {
		return name
	}
	// Tagged compatible definitions in different translation units denote the
	// same C type. Require identical validated layout before sharing a Go type.
	if rec.Tag != "" {
		for previous, name := range r.names {
			if previous.Tag == "" || previous.Bytes != rec.Bytes || previous.Alignment != rec.Alignment || r.goAligns[previous] != goAlign ||
				!frontend.CompatibleExternalCType(frontend.RecordType(previous), frontend.RecordType(rec)) {
				continue
			}
			matching := true
			for i := range rec.Fields {
				if previous.Fields[i].Offset != rec.Fields[i].Offset {
					matching = false
					break
				}
			}
			if matching {
				r.names[rec] = name
				r.goAligns[rec] = goAlign
				return name
			}
		}
	}
	name := fmt.Sprintf("NyanccStruct%d", r.nextName)
	for r.reserved[name] {
		r.nextName++
		name = fmt.Sprintf("NyanccStruct%d", r.nextName)
	}
	r.nextName++
	r.names[rec] = name
	r.goAligns[rec] = goAlign
	r.records = append(r.records, rec)
	r.decls = append(r.decls, fmt.Sprintf("type %s %s\n", name, declaration))
	var check strings.Builder
	goLayoutSpec{goType: name, size: rec.Bytes, cAlign: rec.Alignment, goAlign: goAlign, fields: fields}.writeGo(&check, r.unsafeName)
	r.checks = append(r.checks, check.String())
	return name
}

// declarations returns the type declarations followed by their layout
// assertions. The assertions use the unsafe package.
func (r *sysoAggregateTypes) declarations() string {
	return strings.Join(r.decls, "\n") + "\n" + strings.Join(r.checks, "\n")
}

func (r *sysoAggregateTypes) memoryAlignment(t frontend.CType) int {
	for t.IsArray() {
		t = *t.Elem
	}
	switch {
	case t.IsRecord():
		return r.goAligns[t.Record]
	case t.IsLongDouble(), t.IsComplex() && t.ComplexComponent().IsLongDouble():
		// The opaque Go carrier is a byte array.
		return 1
	default:
		return t.Unqualified().Align()
	}
}

func (r *sysoAggregateTypes) frameNeedsOffsets(frame *frontend.CRecord) bool {
	for _, field := range frame.Fields {
		if r.memoryAlignment(field.Typ) != field.Typ.Align() {
			return true
		}
	}
	return false
}

func goMemoryScalarType(t frontend.CType) string {
	if t.IsLongDouble() {
		return "[16]byte"
	}
	if t.IsComplex() {
		switch t.Width {
		case 64:
			return "complex64"
		case 128:
			return "complex128"
		case 256:
			return "[32]byte"
		}
		return ""
	}
	if t.BitPrecise && t.Width > 0 && t.Width <= frontend.BitIntMaxWidth {
		prefix := "int"
		if t.Unsigned {
			prefix = "uint"
		}
		return fmt.Sprintf("%s%d", prefix, t.MachineBits())
	}
	return sysoScalarType(t)
}

func goAggregateFieldName(name string) string {
	first, n := utf8.DecodeRuneInString(name)
	return string(unicode.ToUpper(first)) + name[n:]
}

// goAggregateFieldNames assigns distinct exported names while retaining the
// natural spelling wherever possible. Reserve natural names before resolving
// collisions so a renamed field cannot take another field's original name.
func goAggregateFieldNames(rec *frontend.CRecord) []string {
	names := make([]string, len(rec.Fields))
	reserved := make(map[string]bool, len(names))
	natural := make([]bool, len(names))
	for i, field := range rec.Fields {
		name := goAggregateFieldName(field.Name)
		natural[i] = token.IsIdentifier(name) && token.IsExported(name)
		if natural[i] {
			reserved[name] = true
		} else {
			name = fmt.Sprintf("Field%x", field.Name)
		}
		names[i] = name
	}
	used := make(map[string]bool, len(names))
	for i, name := range names {
		if used[name] || !natural[i] && reserved[name] {
			name += "_"
			for used[name] || reserved[name] {
				name += "_"
			}
		}
		names[i] = name
		used[name] = true
	}
	return names
}
