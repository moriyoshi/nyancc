//go:build linux && (amd64 || arm64 || 386)

package nyancc

import "unsafe"

// unsafePointerValue is the address of v as a call word (the object does not
// move: it is a Go heap object that the test keeps alive).
func unsafePointerValue(v *int32) uintptr { return uintptr(unsafe.Pointer(v)) }
