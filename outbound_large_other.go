//go:build !linux || !amd64

package nyancc

func largeOutboundAMD64Address() uintptr { return 0 }
