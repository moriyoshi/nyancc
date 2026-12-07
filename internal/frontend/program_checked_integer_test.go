package frontend

import (
	"math/big"
)

type checkedTestType struct {
	name   string
	width  int
	signed bool
}

func (typ checkedTestType) integer(bits uint64) *big.Int {
	bits &= IntMask(typ.width)
	n := new(big.Int).SetUint64(bits)
	if typ.signed && bits>>(typ.width-1) != 0 {
		n.Sub(n, new(big.Int).Lsh(big.NewInt(1), uint(typ.width)))
	}
	return n
}
