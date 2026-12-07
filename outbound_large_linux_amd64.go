package nyancc

// largeOutboundAMD64Address returns the address of a SysV entry using the
// foreign stack. The Go ABI wrapper only exposes its address.
func largeOutboundAMD64Address() uintptr
