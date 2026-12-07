//go:build linux && (amd64 || arm64 || 386)

package nyancc

// nativeFrameCallAddress returns the foreign ABI entry of the page-probing
// trampoline. Calling the address getter itself uses the Go ABI.
func nativeFrameCallAddress() uintptr
