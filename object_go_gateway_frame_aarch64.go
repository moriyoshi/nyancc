package nyancc

import (
	"encoding/binary"
	"fmt"

	"github.com/moriyoshi/nyanjit/backend"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/machine"
	"github.com/moriyoshi/nyanjit/backend/op"
	"github.com/moriyoshi/nyanjit/backend/target/arm64"
)

// encodeGoFrameGatewayARM64 marshals values through the C adapter's frame.
// X19-X22 are saved before use and are preserved by the C calling convention;
// X16 and X17 are scratch registers outside Go's argument and result sets.
func encodeGoFrameGatewayARM64(plan goFrameGatewayPlan, worker string) ([]byte, []machine.Relocation, error) {
	const sp backend.Register = 31
	const goBase backend.Register = 19
	const frameBase backend.Register = 20
	const count backend.Register = 21
	const temp backend.Register = 22
	const addr backend.Register = 16
	const scratch backend.Register = 17

	align := plan.frameAlign
	if align < 16 {
		align = 16
	}
	if align > 64 || align&(align-1) != 0 || plan.frameSize < 0 {
		return nil, nil, fmt.Errorf("invalid ARM64 gateway frame size or alignment")
	}
	// Reserve enough room to align the buffer independently of the entry SP.
	allocation := (int64(plan.frameSize) + int64(align-1) + 15) &^ 15
	if allocation > 1<<31+64 {
		return nil, nil, fmt.Errorf("ARM64 gateway frame is too large")
	}

	a := arm64.NewByteAssembler(abi.StackPlatform, 0)
	var code []byte
	var relocs []machine.Relocation
	flush := func() error {
		if err := a.Err(); err != nil {
			return err
		}
		for _, r := range a.Relocations() {
			r.Offset += len(code)
			relocs = append(relocs, r)
		}
		code = append(code, a.Bytes()...)
		a = arm64.NewByteAssembler(abi.StackPlatform, 0)
		return nil
	}
	emit := func(words ...uint32) {
		for _, word := range words {
			code = binary.LittleEndian.AppendUint32(code, word)
		}
	}
	// Frame record, then four C-preserved registers. FP remains a conventional
	// linked frame record while the C adapter executes.
	emit(0xd100c3ff) // sub sp, sp, #48
	a.StoreOffset(sp, 29, 0)
	a.StoreOffset(sp, 30, 8)
	a.StoreOffset(sp, goBase, 16)
	a.StoreOffset(sp, frameBase, 24)
	a.StoreOffset(sp, count, 32)
	a.StoreOffset(sp, temp, 40)
	a.BinaryImmediateNoFlags(op.OpAdd, 64, 29, sp, 0)
	a.BinaryImmediateNoFlags(op.OpAdd, 64, goBase, sp, 56) // entry SP + 8
	pages, remainder := allocation/4096, allocation%4096
	if pages != 0 {
		a.Constant(addr, uint64(pages))
		if err := flush(); err != nil {
			return nil, nil, err
		}
		// sub sp, sp, #4096; str xzr, [sp]; subs x16, x16, #1; b.ne loop
		emit(0xd14007ff, 0xf90003ff, 0xf1000610, 0x54ffffa1)
	}
	if remainder != 0 {
		if err := flush(); err != nil {
			return nil, nil, err
		}
		emit(0xd10003ff|uint32(remainder)<<10, 0xf90003ff) // sub sp; str xzr, [sp]
	}
	a.BinaryImmediateNoFlags(op.OpAdd, 64, frameBase, sp, uint64(align-1))
	a.BinaryImmediateNoFlags(op.OpAnd, 64, frameBase, frameBase, ^uint64(align-1))

	// Form addresses with a register offset, so all signed 32-bit offsets work
	// without relying on the limited immediate displacement of a load/store.
	address := func(dst, base backend.Register, offset int) {
		a.Constant(dst, uint64(int64(offset)))
		a.BinaryNoFlags(op.OpAdd, 64, dst, base, dst)
	}
	moveValues := func(moves []goFrameGatewayMove, result bool) error {
		for _, move := range moves {
			if move.size <= 0 {
				return fmt.Errorf("invalid ARM64 gateway move size %d", move.size)
			}
			if move.stack >= 0 && (move.size > 8 || move.size&(move.size-1) != 0) {
				if result {
					address(addr, frameBase, move.frame)
					address(scratch, goBase, move.stack)
				} else {
					address(addr, goBase, move.stack)
					address(scratch, frameBase, move.frame)
				}
				if words := move.size / 8; words != 0 {
					a.Constant(count, uint64(words))
					if err := flush(); err != nil {
						return err
					}
					// ldr x22, [x16], #8; str x22, [x17], #8;
					// subs x21, x21, #1; b.ne loop
					emit(0xf8408616, 0xf8008636, 0xf10006b5, 0x54ffffa1)
				}
				if tail := move.size % 8; tail != 0 {
					a.Constant(count, uint64(tail))
					if err := flush(); err != nil {
						return err
					}
					// ldrb w22, [x16], #1; strb w22, [x17], #1;
					// subs x21, x21, #1; b.ne loop
					emit(0x38401616, 0x38001636, 0xf10006b5, 0x54ffffa1)
				}
				continue
			}
			if move.size != 1 && move.size != 2 && move.size != 4 && move.size != 8 {
				return fmt.Errorf("invalid ARM64 gateway register move size %d", move.size)
			}
			if result {
				address(addr, frameBase, move.frame)
				reg := move.reg
				if move.stack >= 0 {
					reg = scratch
				}
				if err := loadGoFrameValue(a, reg, addr, 0, move.size); err != nil {
					return err
				}
				if move.stack >= 0 {
					address(addr, goBase, move.stack)
					if err := storeGoFrameValue(a, addr, reg, 0, move.size); err != nil {
						return err
					}
				}
			} else {
				reg := move.reg
				if move.stack >= 0 {
					address(addr, goBase, move.stack)
					reg = scratch
					if err := loadGoFrameValue(a, reg, addr, 0, move.size); err != nil {
						return err
					}
				}
				address(addr, frameBase, move.frame)
				if err := storeGoFrameValue(a, addr, reg, 0, move.size); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := moveValues(plan.args, false); err != nil {
		return nil, nil, err
	}
	a.Move(0, frameBase)
	a.Symbol(addr, worker)
	a.Load64(addr, addr)
	a.CallC()
	if err := moveValues(plan.results, true); err != nil {
		return nil, nil, err
	}
	// FP still points to the fixed save area, regardless of frame alignment.
	if err := flush(); err != nil {
		return nil, nil, err
	}
	emit(0x910003bf) // mov sp, x29
	a.LoadOffset(goBase, sp, 16)
	a.LoadOffset(frameBase, sp, 24)
	a.LoadOffset(count, sp, 32)
	a.LoadOffset(temp, sp, 40)
	a.LoadOffset(30, sp, 8)
	a.LoadOffset(29, sp, 0)
	if err := flush(); err != nil {
		return nil, nil, err
	}
	emit(0x9100c3ff, 0xd65f03c0) // add sp, sp, #48; ret
	return code, relocs, nil
}
