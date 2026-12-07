//go:build !linux || (!amd64 && !arm64 && !386)

package nyancc

func nativeFrameCallAddress() uintptr { return 0 }
