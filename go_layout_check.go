package nyancc

import (
	"fmt"
	"go/token"
	"sort"
	"strings"

	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// goLayoutSpec is the C layout of one record together with the Go type that
// must reproduce it. The same value drives two outputs: Go compile-time
// assertions (for a type nyancc generated or for a hand-written type) and a C
// _Static_assert skeleton that pins the same numbers on the C side.
type goLayoutSpec struct {
	goType string // Go type expression, written as T{} in the assertions
	cName  string // C spelling, such as "struct stat"; empty for no C output
	size   int
	// cAlign is the C alignment. goAlign is what the Go type is required to
	// have; alignAtMost relaxes the check to Alignof(T) <= cAlign for
	// byte-array carriers, which Go cannot align.
	cAlign, goAlign int
	alignAtMost     bool
	fields          []goLayoutField
}

type goLayoutField struct {
	cName, goName string
	offset        int
}

// writeGo emits, for the whole layout, a pair of negative-array-length
// declarations per number (size, alignment and each field offset). When the Go
// type differs from the C layout the compiler stops with, for example,
//
//	invalid array length 8 - int(unsafe.Offsetof(T{}.B)) (constant -4 of type int)
//
// which names the struct and the field.
func (s goLayoutSpec) writeGo(out *strings.Builder, unsafeName string) {
	equal := func(want int, what, expr string) {
		fmt.Fprintf(out, "var _ [%d - int(%s)]byte // %s: Go value larger than C\n", want, expr, what)
		fmt.Fprintf(out, "var _ [int(%s) - %d]byte // %s: Go value smaller than C\n", expr, want, what)
	}
	T := s.goType + "{}"
	equal(s.size, "size of "+s.goType, fmt.Sprintf("%s.Sizeof(%s)", unsafeName, T))
	alignment := fmt.Sprintf("%s.Alignof(%s)", unsafeName, T)
	if s.alignAtMost {
		fmt.Fprintf(out, "var _ [%d - int(%s)]byte // alignment of %s: Go value above C (carrier)\n", s.cAlign, alignment, s.goType)
	} else {
		equal(s.goAlign, "alignment of "+s.goType, alignment)
	}
	for _, f := range s.fields {
		equal(f.offset, fmt.Sprintf("offset of %s.%s (C member %s)", s.goType, f.goName, f.cName),
			fmt.Sprintf("%s.Offsetof(%s.%s)", unsafeName, T, f.goName))
	}
}

// writeC emits the _Static_assert skeleton for the same numbers.
func (s goLayoutSpec) writeC(out *strings.Builder) {
	fmt.Fprintf(out, "_Static_assert(sizeof(%s) == %d, \"%s: size\");\n", s.cName, s.size, s.cName)
	fmt.Fprintf(out, "_Static_assert(_Alignof(%s) == %d, \"%s: alignment\");\n", s.cName, s.cAlign, s.cName)
	for _, f := range s.fields {
		fmt.Fprintf(out, "_Static_assert(offsetof(%s, %s) == %d, \"%s.%s: offset\");\n", s.cName, f.cName, f.offset, s.cName, f.cName)
	}
}

// GoLayoutCheck names a C record and the hand-written Go type that has to
// match it.
type GoLayoutCheck struct {
	// CType is "struct tag", "union tag" or a file-scope typedef name.
	CType string
	// GoType is an identifier of the Go package the output is written to.
	GoType string
	// Fields maps C member names to Go field names. Members of a struct
	// without bit-fields or anonymous members that are not listed are checked
	// under their exported spelling (nyancc's own mapping: the first letter
	// upper-cased). For a union or a record with bit-fields or anonymous
	// members, only the listed members are checked, the Go type may be a
	// [N]byte carrier, and its alignment may be lower than the C one. The
	// same holds for a packed record (#pragma pack or misaligned members).
	Fields map[string]string
}

// EmitGoLayoutCheck parses sources and returns a Go file that fails to
// compile unless each hand-written Go type has the size, alignment and field
// offsets of its C record on the selected target, together with a C header
// fragment of _Static_assert declarations that pin the same numbers on the C
// side. A trailing flexible array member is not part of the C size and must
// not appear in the Go type; trailing zero-size Go fields are caught by the
// size assertion because Go pads after them.
func EmitGoLayoutCheck(sources []TranslationUnit, spec compile.TargetSpec, packageName string, checks []GoLayoutCheck) (goSource, cSkeleton string, err error) {
	if !token.IsIdentifier(packageName) || packageName == "_" {
		return "", "", fmt.Errorf("invalid Go package name")
	}
	if len(checks) == 0 {
		return "", "", fmt.Errorf("Go layout check requires at least one type")
	}
	target, err := newGoOutputTarget(spec)
	if err != nil {
		return "", "", err
	}
	arch := target.Architecture()
	if arch != "amd64" && arch != "arm64" {
		return "", "", fmt.Errorf("Go layout check supports amd64 and arm64 only")
	}
	units := make([]*frontend.IntTranslationUnit, 0, len(sources))
	for i, source := range sources {
		unit, err := translateIntUnitForTarget(source, arch)
		if err != nil {
			if source.Options.Name == "" && len(sources) > 1 {
				return "", "", fmt.Errorf("translation unit %d: %w", i+1, err)
			}
			return "", "", err
		}
		units = append(units, unit)
	}
	var goOut, cOut strings.Builder
	fmt.Fprintf(&goOut, "// Code generated by Nyancc. DO NOT EDIT.\n//go:build linux && %s\n\npackage %s\n\nimport \"unsafe\"\n\n", arch, packageName)
	fmt.Fprintf(&cOut, "/* Generated by Nyancc for %s. Include after <stddef.h> and the declarations. */\n", arch)
	seen := make(map[string]bool, len(checks))
	for _, check := range checks {
		if !token.IsIdentifier(check.GoType) || check.GoType == "_" {
			return "", "", fmt.Errorf("invalid Go type name %q", check.GoType)
		}
		if seen[check.GoType] {
			return "", "", fmt.Errorf("duplicate Go type %q", check.GoType)
		}
		seen[check.GoType] = true
		rec, cName, err := lookupLayoutRecord(units, check.CType)
		if err != nil {
			return "", "", err
		}
		layout, err := handWrittenLayout(rec, cName, check)
		if err != nil {
			return "", "", err
		}
		fmt.Fprintf(&goOut, "// %s must match %s.\n", check.GoType, cName)
		layout.writeGo(&goOut, "unsafe")
		goOut.WriteString("\n")
		layout.writeC(&cOut)
	}
	return goOut.String(), cOut.String(), nil
}

func lookupLayoutRecord(units []*frontend.IntTranslationUnit, name string) (*frontend.CRecord, string, error) {
	name = strings.Join(strings.Fields(name), " ")
	tag, isTag := strings.CutPrefix(name, "struct ")
	kind := "struct"
	if !isTag {
		if tag, isTag = strings.CutPrefix(name, "union "); isTag {
			kind = "union"
		}
	}
	for _, unit := range units {
		if isTag {
			if rec := unit.FileTags[tag]; rec != nil && rec.Enum == nil && rec.Complete && rec.Union == (kind == "union") {
				return rec, kind + " " + tag, nil
			}
			continue
		}
		if typ, ok := unit.FileTypedefs[name]; ok && typ.IsRecord() && typ.Record != nil && typ.Record.Complete {
			return typ.Record, name, nil
		}
	}
	return nil, "", fmt.Errorf("Go layout check: no complete record %q in the translation units", name)
}

func handWrittenLayout(rec *frontend.CRecord, cName string, check GoLayoutCheck) (goLayoutSpec, error) {
	layout := goLayoutSpec{goType: check.GoType, cName: cName, size: rec.Bytes, cAlign: rec.Alignment, goAlign: rec.Alignment}
	opaque := goOpaqueRecord(rec) || goPackedRecord(rec)
	// Go cannot align above 8, nor align a byte-array carrier.
	layout.alignAtMost = opaque || rec.Alignment > 8
	byName := make(map[string]*frontend.CMember, len(rec.Fields))
	for i := range rec.Fields {
		if f := &rec.Fields[i]; f.Name != "" && !f.BitField {
			byName[f.Name] = f
		}
	}
	explicit := make([]string, 0, len(check.Fields))
	for name, goName := range check.Fields {
		if byName[name] == nil {
			return layout, fmt.Errorf("Go layout check: %s has no member %q", cName, name)
		}
		if !token.IsIdentifier(goName) {
			return layout, fmt.Errorf("Go layout check: invalid Go field name %q", goName)
		}
		explicit = append(explicit, name)
	}
	sort.Strings(explicit)
	add := func(name string) {
		goName := check.Fields[name]
		if goName == "" {
			goName = goAggregateFieldName(name)
		}
		layout.fields = append(layout.fields, goLayoutField{cName: name, goName: goName, offset: byName[name].Offset})
	}
	if opaque {
		for _, name := range explicit {
			add(name)
		}
		return layout, nil
	}
	for _, f := range rec.Fields {
		// The flexible member contributes no bytes to sizeof; the Go type
		// cannot hold it.
		if f.Flexible || f.Name == "" {
			continue
		}
		add(f.Name)
	}
	return layout, nil
}

// goPackedRecord reports a record in which Go's natural alignment would place
// a field elsewhere: #pragma pack or an alignment lowered below a member's own.
func goPackedRecord(rec *frontend.CRecord) bool {
	if rec.Pack > 0 {
		return true
	}
	for _, field := range rec.Fields {
		if natural := goFieldNaturalAlign(field.Typ); natural > 0 && field.Offset%natural != 0 {
			return true
		}
	}
	return false
}

// goRecordDiagnostic explains why the Go side cannot carry t faithfully, or
// returns "" when no specific reason applies. register selects the PureGo
// register layout, which cannot use carriers.
func goRecordDiagnostic(t frontend.CType, register bool) string {
	for t.IsArray() && t.Elem != nil {
		t = *t.Elem
	}
	if t.IsAtomic() {
		return ""
	}
	if !t.IsRecord() {
		if t.Align() > 8 && !t.IsLongDouble() && !(t.IsComplex() && t.ComplexComponent().IsLongDouble()) {
			return fmt.Sprintf("%s has alignment %d, but Go types are aligned to at most 8 bytes", t.Name, t.Align())
		}
		return ""
	}
	rec := t.Record
	if rec == nil || !rec.Complete {
		return fmt.Sprintf("%s is incomplete", t.Name)
	}
	if t.ContainsFlexibleArray() {
		return fmt.Sprintf("%s has a flexible array member, which has no Go representation and no size", t.Name)
	}
	if register {
		if rec.Union {
			return fmt.Sprintf("%s is a union, which the PureGo register layout cannot carry", t.Name)
		}
		if rec.Alignment > 8 {
			return fmt.Sprintf("%s has alignment %d, but a Go register argument is aligned to at most 8 bytes", t.Name, rec.Alignment)
		}
	}
	if goOpaqueRecord(rec) {
		if register {
			return fmt.Sprintf("%s has bit-fields, an anonymous member or is a union; the PureGo register layout cannot carry it", t.Name)
		}
		return ""
	}
	for _, field := range rec.Fields {
		if field.Typ.IsRecord() || field.Typ.IsArray() {
			if reason := goRecordDiagnostic(field.Typ, register); reason != "" {
				return fmt.Sprintf("member %q of %s: %s", field.Name, t.Name, reason)
			}
		}
		natural := max(field.Typ.Align(), 1)
		if rec.Pack > 0 {
			natural = min(natural, rec.Pack)
		}
		if goNatural := goFieldNaturalAlign(field.Typ); goNatural > 0 && field.Offset%goNatural != 0 {
			return fmt.Sprintf("member %q of %s is at offset %d, which is not a multiple of the Go alignment %d of its type (packed record: Go aligns every field naturally)", field.Name, t.Name, field.Offset, goNatural)
		}
		if field.Typ.Align() > 8 && !field.Typ.IsLongDouble() {
			return fmt.Sprintf("member %q of %s has alignment %d, but Go types are aligned to at most 8 bytes", field.Name, t.Name, field.Typ.Align())
		}
		if natural > 8 {
			return fmt.Sprintf("member %q of %s has alignment %d, but Go types are aligned to at most 8 bytes", field.Name, t.Name, natural)
		}
	}
	if rec.Alignment > 8 {
		return fmt.Sprintf("%s has alignment %d, but Go types are aligned to at most 8 bytes", t.Name, rec.Alignment)
	}
	return ""
}

// goFieldNaturalAlign is the alignment Go gives a field of type t, or 0 when
// the type is a carrier or a record whose layout is checked separately.
func goFieldNaturalAlign(t frontend.CType) int {
	for t.IsArray() && t.Elem != nil {
		t = *t.Elem
	}
	if t.IsRecord() || t.IsLongDouble() || t.IsComplex() && t.ComplexComponent().IsLongDouble() {
		return 0
	}
	return min(t.Unqualified().Align(), 8)
}
