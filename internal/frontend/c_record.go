package frontend

import (
	"fmt"
	"math"
)

type CRecord struct {
	// Pos is where the tag was first written (zero for an anonymous record).
	Pos         SourcePosition
	Enum        *CEnum
	Tag         string
	Union       bool
	Complete    bool
	defining    bool
	gnuTrailing bool // GNU: a flexible-array structure may be the last member
	Fields      []CMember
	Bytes       int
	Alignment   int
	Pack        int // #pragma pack limit on member alignment when defined; 0 for none.
}

type CMember struct {
	Name         string
	Typ          CType
	Alignment    int
	HasAlignment bool
	Offset       int
	BitField     bool
	Anonymous    bool
	Flexible     bool
	Bits         int
	Shift        int
}

func RecordType(rec *CRecord) CType {
	name := "struct"
	if rec.Union {
		name = "union"
	}
	if rec.Tag != "" {
		name += " " + rec.Tag
	}
	return CType{Name: name, Kind: CRecordObject, Record: rec}
}

// A flexible array member also restricts unions that contain its structure,
// recursively. Pointers do not carry this restriction.
func (t CType) ContainsFlexibleArray() bool {
	if !t.IsRecord() || t.Record == nil || !t.Record.Complete {
		return false
	}
	for i, member := range t.Record.Fields {
		// GNU extension: a structure whose last member contains a flexible
		// array member (a flexible-array structure used as a trailing member).
		last := t.Record.gnuTrailing && !t.Record.Union && i == len(t.Record.Fields)-1
		if member.Flexible || (t.Record.Union || last) && member.Typ.ContainsFlexibleArray() {
			return true
		}
	}
	return false
}

// LayoutRecord uses natural alignment on the LP64 target. Structures lay
// out members in order; unions start each member at offset zero.
func LayoutRecord(rec *CRecord, members []CMember) error {
	return LayoutRecordForTarget(rec, members, HostTarget())
}

// Bit-fields follow the native little-endian AAPCS64 and SysV AMD64 layout.
// CBA is the first unallocated bit; a field cannot cross its declared type's
// naturally aligned storage unit unless #pragma pack is in effect. Unnamed fields affect alignment on AAPCS64,
// but not on SysV AMD64.
func LayoutRecordForTarget(rec *CRecord, members []CMember, target Target) error {
	if rec.Complete || len(members) == 0 {
		return fmt.Errorf("record must have one definition with at least one member")
	}
	fields := make([]CMember, len(members))
	seen := make(map[string]bool, len(members))
	size, alignment, bitpos := 0, 1, 0
	for i, member := range members {
		if member.Name == "" && !member.BitField && !member.Anonymous || member.Name != "" && seen[member.Name] {
			return fmt.Errorf("invalid or repeated record member %q", member.Name)
		}
		var names []string
		if member.Anonymous {
			if member.Name != "" || member.BitField || !member.Typ.IsRecord() || member.Typ.Record == nil || !member.Typ.Record.Complete {
				return fmt.Errorf("invalid anonymous record member")
			}
			var collect func(CType)
			collect = func(t CType) {
				for _, field := range t.Record.Fields {
					if field.Anonymous {
						collect(field.Typ)
					} else if field.Name != "" {
						names = append(names, field.Name)
					}
				}
			}
			collect(member.Typ)
		} else if member.Name != "" {
			names = append(names, member.Name)
		}
		for _, name := range names {
			if seen[name] {
				return fmt.Errorf("invalid or repeated record member %q", name)
			}
			seen[name] = true
		}
		if member.Typ.isVariablyModified() {
			return fmt.Errorf("member %q has variably modified type", member.Name)
		}
		width, align := member.Typ.Size(), member.Typ.Align()
		if err := checkObjectAlignment(member.Typ, member.Alignment); err != nil {
			return err
		}
		align = max(align, member.Alignment)
		if rec.Pack > 0 {
			// As gcc, the limit also caps an explicit _Alignas.
			align = min(align, rec.Pack)
		}
		if member.Typ.isIncompleteArray() && !member.BitField {
			if rec.Union || i != len(members)-1 || member.Name == "" || len(seen) < 2 {
				return fmt.Errorf("invalid flexible array member %q", member.Name)
			}
			member.Flexible = true
		} else if !rec.Union && (i != len(members)-1 || !rec.gnuTrailing) && member.Typ.ContainsFlexibleArray() {
			return fmt.Errorf("member %q contains a flexible array member", member.Name)
		}
		if (width <= 0 && !member.Flexible) || align <= 0 {
			return fmt.Errorf("member %q has incomplete type %s", member.Name, member.Typ.Name)
		}
		if member.BitField {
			if !target.BitFields {
				return fmt.Errorf("bit-fields are unsupported on target %q", target.Arch)
			}
			if !member.Typ.IsInteger() || member.Bits < 0 || member.Bits > member.Typ.Width || member.Typ.IsBool() && member.Bits > 1 || member.Bits == 0 && member.Name != "" {
				return fmt.Errorf("invalid bit-field %q", member.Name)
			}
			if member.Bits == 0 {
				// As gcc, a zero-width bit-field is not limited by #pragma pack.
				align = member.Typ.Align()
			}
			if target.UnnamedBitFieldAligns || member.Name != "" {
				alignment = max(alignment, align)
			}
			if rec.Union {
				if member.Bits > 0 {
					size = max(size, (member.Bits+7)/8)
				}
			} else {
				if bitpos > math.MaxInt-64 {
					return fmt.Errorf("record size exceeds target limits")
				}
				unit := width * 8
				if member.Bits == 0 {
					bitpos = (bitpos + align*8 - 1) / (align * 8) * (align * 8)
				} else {
					// As gcc, #pragma pack suppresses the rule that a field
					// cannot cross its type's storage unit.
					if rec.Pack == 0 && bitpos%unit+member.Bits > unit {
						bitpos = (bitpos + align*8 - 1) / (align * 8) * (align * 8)
					}
					if bitpos > math.MaxInt-member.Bits-7 {
						return fmt.Errorf("record size exceeds target limits")
					}
					member.Offset, member.Shift = bitpos/8, bitpos%8
					bitpos += member.Bits
				}
				size = bitpos/8 + (bitpos%8+7)/8
			}
		} else {
			alignment = max(alignment, align)
			if rec.Union {
				size = max(size, width)
			} else {
				offset, ok := AlignRecordSize(size, align)
				if !ok || width > math.MaxInt-offset || offset+width > math.MaxInt/8 {
					return fmt.Errorf("record size exceeds target limits")
				}
				member.Offset = offset
				size = offset + width
				bitpos = size * 8
			}
		}
		fields[i] = member
	}
	size, ok := AlignRecordSize(size, alignment)
	if !ok {
		return fmt.Errorf("record size exceeds target limits")
	}
	rec.Fields, rec.Bytes, rec.Alignment, rec.Complete = fields, size, alignment, true
	return nil
}

func AlignRecordSize(size, align int) (int, bool) {
	padding := (align - size%align) % align
	if padding > math.MaxInt-size {
		return 0, false
	}
	return size + padding, true
}

func (t CType) memberPath(name string) []int {
	if name == "" || !t.IsRecord() || t.Record == nil || !t.Record.Complete {
		return nil
	}
	for i, member := range t.Record.Fields {
		if member.Name == name {
			return []int{i}
		}
		if member.Anonymous {
			if path := member.Typ.memberPath(name); path != nil {
				return append([]int{i}, path...)
			}
		}
	}
	return nil
}

func (t CType) member(name string) (*CMember, bool) {
	path := t.memberPath(name)
	if path == nil {
		return nil, false
	}
	var offset int
	var inherited CQualifier
	var member CMember
	for i, index := range path {
		member = t.Record.Fields[index]
		offset += member.Offset
		if i != len(path)-1 {
			inherited |= member.Typ.Qualifiers()
			t = member.Typ
		}
	}
	member.Offset = offset
	member.Typ, _ = qualifyCType(member.Typ, inherited)
	return &member, true
}

func compatibleRecord(a, b *CRecord, external bool, seen map[[2]*CRecord]bool) bool {
	return compatibleRecordTypes(a, b, external, false, seen)
}

func (c *cTypeComposition) mergeRecords(a, b *CRecord) *CRecord {
	if a == b || !b.Complete {
		return a
	}
	if !a.Complete {
		return b
	}
	key := [2]*CRecord{a, b}
	if record := c.records[key]; record != nil {
		return record
	}
	if c.records == nil {
		c.records = make(map[[2]*CRecord]*CRecord)
	}
	composite := *a
	composite.Fields = append([]CMember(nil), a.Fields...)
	c.records[key] = &composite
	var matches []int
	if a.Union {
		matches = matchUnionMembers(a.Fields, b.Fields, nil)
	}
	for i, x := range a.Fields {
		j := i
		if a.Union {
			j = matches[i]
		}
		composite.Fields[i].Typ = c.merge(x.Typ, b.Fields[j].Typ)
	}
	return &composite
}

// A repeated tag definition can repeat anonymous members in place. The
// other members must retain their declared type identities.
func sameRecordMembers(a, b []CMember) bool {
	if len(a) != len(b) {
		return false
	}
	for i, x := range a {
		y := b[i]
		if !sameMemberDeclaration(x, y) {
			return false
		}
		if x.Anonymous {
			if x.Typ.Qualifiers() != y.Typ.Qualifiers() || x.Typ.Record.Union != y.Typ.Record.Union ||
				!sameRecordMembers(x.Typ.Record.Fields, y.Typ.Record.Fields) {
				return false
			}
		} else if !sameCType(x.Typ, y.Typ) {
			return false
		}
	}
	return true
}

func compatibleRecordTypes(a, b *CRecord, external, anonymousMember bool, seen map[[2]*CRecord]bool) bool {
	if a == b {
		return true
	}
	if a.Union != b.Union || a.Tag != b.Tag {
		return false
	}
	if a.Tag == "" && !external && !anonymousMember {
		return false
	}
	if !a.Complete || !b.Complete {
		return external && a.Tag != ""
	}
	if len(a.Fields) != len(b.Fields) {
		return false
	}
	key := [2]*CRecord{a, b}
	if seen[key] {
		return true
	}
	if seen == nil {
		seen = make(map[[2]*CRecord]bool)
	}
	seen[key] = true
	defer delete(seen, key)
	if a.Union && external {
		return matchUnionMembers(a.Fields, b.Fields, seen) != nil
	}
	for i, x := range a.Fields {
		if !compatibleRecordMember(x, b.Fields[i], external, seen) {
			return false
		}
	}
	return true
}

// matchUnionMembers returns the index of the corresponding right member
// for each left member. Unions in separate translation units may differ in
// order, and an unnamed bit-field can be compatible with several members.
func matchUnionMembers(left, right []CMember, seen map[[2]*CRecord]bool) []int {
	matches := make([]int, len(left))
	inOrder := true
	for i, member := range left {
		if !compatibleRecordMember(member, right[i], true, seen) {
			inOrder = false
			break
		}
		matches[i] = i
	}
	if inOrder {
		return matches
	}

	candidates := make([][]int, len(left))
	for i, member := range left {
		for j, other := range right {
			if compatibleRecordMember(member, other, true, seen) {
				candidates[i] = append(candidates[i], j)
			}
		}
	}
	owners := make([]int, len(right))
	for j := range owners {
		owners[j] = -1
	}
	visited := make([]bool, len(right))
	// If a candidate is already paired, try moving its owner to another
	// compatible member. This finds a complete match when one exists.
	var assign func(int) bool
	assign = func(i int) bool {
		for _, j := range candidates[i] {
			if visited[j] {
				continue
			}
			visited[j] = true
			if owners[j] < 0 || assign(owners[j]) {
				owners[j] = i
				matches[i] = j
				return true
			}
		}
		return false
	}
	for i := range left {
		clear(visited)
		if !assign(i) {
			return nil
		}
	}
	return matches
}

func compatibleRecordMember(x, y CMember, external bool, seen map[[2]*CRecord]bool) bool {
	if !sameMemberDeclaration(x, y) {
		return false
	}
	if x.Anonymous && x.Typ.IsRecord() && y.Typ.IsRecord() {
		return x.Typ.Qualifiers() == y.Typ.Qualifiers() && compatibleRecordTypes(x.Typ.Record, y.Typ.Record, external, true, seen)
	}
	return compatibleType(x.Typ, y.Typ, external, seen)
}

func sameMemberDeclaration(x, y CMember) bool {
	return x.Name == y.Name && x.Anonymous == y.Anonymous && x.BitField == y.BitField && x.Bits == y.Bits &&
		x.Alignment == y.Alignment && x.HasAlignment == y.HasAlignment
}
