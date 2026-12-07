//go:build !linux

package nyancc

func nativeC23TimeSupported(func(string) (uintptr, error)) bool { return false }
