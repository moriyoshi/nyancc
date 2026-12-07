package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
)

// Compile the private routines used for implicit object copies and clears.
func objectMemoryTemplates(target compile.Target, context compile.Context, names ...string) ([]intNativeTemplate, error) {
	config := compile.Func{
		ABI: abi.C, Context: context,
		Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 4096},
	}
	var templates []intNativeTemplate
	for _, name := range names {
		b := nyanjit.NewBuilder()
		// The helpers take size_t and pointers, which are words of the target.
		bits := wordBits(target.Architecture())
		dst, src, count := b.ParamBits(bits), b.ParamBits(bits), b.ParamBits(bits)
		zero, one := b.ConstBits(bits, 0), b.ConstBits(bits, 1)
		i := b.Var(zero)
		forward, loop, done := b.NewLabel(), b.NewLabel(), b.NewLabel()
		if name == objectMoveSymbol {
			backward := b.NewLabel()
			b.Branch(b.Compare(dst, ir.BranchAbove, src), backward)
			b.Jump(forward)
			b.Bind(backward)
			b.Set(i, count)
			reverse := b.NewLabel()
			b.Jump(reverse)
			b.Bind(reverse)
			pos := b.Get(i)
			b.Branch(b.IsZero(pos), done)
			pos = b.Sub(pos, one)
			b.StoreBits(b.Add(dst, pos), b.LoadBits(b.Add(src, pos), 8))
			b.Set(i, pos)
			b.Jump(reverse)
		} else {
			b.Jump(forward)
		}
		b.Bind(forward)
		b.Jump(loop)
		b.Bind(loop)
		pos := b.Get(i)
		b.Branch(b.Compare(pos, ir.BranchEqual, count), done)
		value := b.CastUnsigned(src, 8)
		if name == objectMoveSymbol {
			value = b.LoadBits(b.Add(src, pos), 8)
		}
		b.StoreBits(b.Add(dst, pos), value)
		b.Set(i, b.Add(pos, one))
		b.Jump(loop)
		b.Bind(done)
		b.Return(dst)
		body, err := b.Finish()
		if err != nil {
			return nil, fmt.Errorf("build memory helper %s: %w", name, err)
		}
		stub, err := compileIntTemplate(target, loweredIntFunction{program: body}, config, name)
		if err != nil {
			return nil, fmt.Errorf("encode memory helper %s: %w", name, err)
		}
		templates = append(templates, stub)
	}
	return templates, nil
}
