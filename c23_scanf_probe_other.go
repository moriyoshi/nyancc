//go:build !linux

package nyancc

func nativeC23NarrowScanfSupported(func(string) (uintptr, error)) bool { return false }
func nativeC23WideScanfSupported(func(string) (uintptr, error)) bool   { return false }
