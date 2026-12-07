package frontend

func IntegerStorageBits(bits uint64, typ CType) uint64 {
	if !typ.BitPrecise {
		return bits
	}
	return convertIntBits(bits, typ, CType{Width: typ.MachineBits()})
}
