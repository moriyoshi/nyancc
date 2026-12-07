package frontend

// NativeDataObject describes a zero-initialized native object. Contents may
// initialize a prefix; addresses write native pointers over that prefix.
type NativeDataObject struct {
	Size, Align int
	Contents    []byte
	Addresses   []NativeDataAddress
}

type NativeDataAddress struct {
	Offset   int
	Symbol   string
	Addend   int64
	Function bool
}
