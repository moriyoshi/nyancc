//go:build linux

package nyancc

import (
	"runtime"

	"github.com/ebitengine/purego"
)

// nativeC23TimeSupported reports whether the host C library's timespec_get and
// timespec_getres accept the optional TIME_MONOTONIC, TIME_ACTIVE and
// TIME_THREAD_ACTIVE time bases (N3220 7.29.2.6, glibc 2.41 and later).
func nativeC23TimeSupported(lookup func(string) (uintptr, error)) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	get, err := lookup("timespec_get")
	if err != nil || get == 0 {
		return false
	}
	res, err := lookup("timespec_getres")
	if err != nil || res == 0 {
		return false
	}
	var timespecGet, timespecGetres func(*[2]int64, int32) int32
	purego.RegisterFunc(&timespecGet, get)
	purego.RegisterFunc(&timespecGetres, res)
	var ts [2]int64
	for base := int32(2); base <= 4; base++ {
		if timespecGet(&ts, base) != base || timespecGetres(&ts, base) != base {
			return false
		}
	}
	return true
}
