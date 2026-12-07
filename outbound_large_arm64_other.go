//go:build !linux || !arm64

package nyancc

func largeOutboundARM64Address() uintptr { return 0 }
