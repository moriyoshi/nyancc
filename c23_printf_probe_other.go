//go:build !linux

package nyancc

func nativeC23PrintfSupported(func(string) (uintptr, error)) bool { return false }
