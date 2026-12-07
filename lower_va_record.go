package nyancc

import (
	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

type vaRecordBank struct {
	offsetField, baseField, stride, limit int
	count                                 int
}

func (l *intLowerer) vaRecordArg(list nyanjit.Value, typ frontend.CType) (nyanjit.Value, error) {
	class, err := classifyRecord(l.architecture, typ)
	if err != nil {
		return nyanjit.Value{}, err
	}
	dst := l.newStackArea(typ.Size(), typ.Align())
	if class.x87 {
		l.vaRecordFromStack(dst, list, typ)
		return dst, nil
	}
	if class.memory {
		if l.architecture == "arm64" {
			// A large non-homogeneous aggregate was passed as a pointer to
			// a caller-owned copy, through either the GP bank or the stack.
			l.copyRecord(dst, l.vaArg(list, frontend.PointerTo(typ)), typ)
		} else {
			l.vaRecordFromStack(dst, list, typ)
		}
		return dst, nil
	}
	arm := l.architecture == "arm64"
	banks := [2]vaRecordBank{{offsetField: 0, baseField: 16, stride: 8, limit: 48}, {offsetField: 4, baseField: 16, stride: 16, limit: 176}}
	condition := ir.BranchBelowEqual
	if arm {
		banks = [2]vaRecordBank{{offsetField: 24, baseField: 8, stride: 8}, {offsetField: 28, baseField: 16, stride: 16}}
		condition = ir.BranchLessEqual
	}
	for _, piece := range class.pieces {
		bank := 0
		if piece.floating {
			bank = 1
		}
		banks[bank].count++
	}
	b := l.b
	var offsets [2]nyanjit.Value
	available := b.ConstBits(32, 1)
	for i, bank := range banks {
		if bank.count == 0 {
			continue
		}
		offset := b.Load32(l.offsetAddress(list, bank.offsetField))
		if arm && i == 0 && typ.Align() == 16 {
			offset = b.And(b.Add(offset, b.ConstBits(32, 15)), b.ConstBits(32, 0xfffffff0))
		}
		offsets[i] = offset
		fits := b.Compare(offset, condition, b.ConstBits(32, uint64(bank.limit-bank.count*bank.stride)))
		available = b.And(available, b.PredicateValue(fits, 32))
	}
	spill, done := b.NewLabel(), b.NewLabel()
	b.Branch(b.IsZero(available), spill)
	var slots [2]nyanjit.Value
	for i, bank := range banks {
		if bank.count == 0 {
			continue
		}
		base := b.Load64(l.offsetAddress(list, bank.baseField))
		offset := b.CastUnsigned(offsets[i], 64)
		if arm {
			offset = b.ShiftRightArithmetic(b.ShiftLeft(offset, 32), 32)
		}
		slots[i] = b.Add(base, offset)
		end := b.Add(offsets[i], b.ConstBits(32, uint64(bank.count*bank.stride)))
		b.Store32(l.offsetAddress(list, bank.offsetField), end)
	}
	var register [2]int
	for _, piece := range class.pieces {
		bank := 0
		if piece.floating {
			bank = 1
		}
		l.copyObjectBytes(l.offsetAddress(dst, piece.offset), l.offsetAddress(slots[bank], register[bank]*banks[bank].stride), piece.size)
		register[bank]++
	}
	b.Jump(done)
	b.Bind(spill)
	if arm {
		// An aggregate that does not fit exhausts its AAPCS64 register
		// bank. SysV instead leaves both offsets unchanged on rollback.
		for _, bank := range banks {
			if bank.count != 0 {
				b.Store32(l.offsetAddress(list, bank.offsetField), b.ConstBits(32, 0))
			}
		}
	}
	l.vaRecordFromStack(dst, list, typ)
	b.Jump(done)
	b.Bind(done)
	return dst, nil
}

func (l *intLowerer) vaRecordFromStack(dst, list nyanjit.Value, typ frontend.CType) {
	b := l.b
	field := 0
	alignment := typ.Align()
	if l.architecture == "amd64" {
		field = 8
	} else if l.architecture == "arm64" {
		// AAPCS64 caps stack alignment for a spilled HFA at 16 bytes.
		alignment = min(alignment, 16)
	}
	address := l.offsetAddress(list, field)
	stack := b.Load64(address)
	if alignment > 8 {
		mask := uint64(alignment - 1)
		stack = b.And(b.Add(stack, b.ConstBits(64, mask)), b.ConstBits(64, ^mask))
	}
	l.copyRecord(dst, stack, typ)
	b.Store64(address, l.offsetAddress(stack, (typ.Size()+7)&^7))
}
