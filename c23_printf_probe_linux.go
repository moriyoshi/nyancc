//go:build linux

package nyancc

import (
	"runtime"

	"github.com/ebitengine/purego"
)

// Probe the actual entry points: printf has no distinct C23 symbol, and a libc
// may backport support independently of its version.
func nativeC23PrintfSupported(lookup func(string) (uintptr, error)) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	narrow, err := lookup("snprintf")
	if err != nil || narrow == 0 {
		return false
	}
	wide, err := lookup("swprintf")
	if err != nil || wide == 0 {
		return false
	}
	if errnoAddr, err := lookup("__errno_location"); err == nil && errnoAddr != 0 {
		var errnoLocation func() *int32
		purego.RegisterFunc(&errnoLocation, errnoAddr)
		errno := errnoLocation()
		if errno != nil {
			saved := *errno
			defer func() { *errno = saved }()
		}
	}
	var snprintf func(*byte, uintptr, *byte, uint64) int32
	var swprintf func(*uint32, uintptr, *uint32, uint64) int32
	purego.RegisterFunc(&snprintf, narrow)
	purego.RegisterFunc(&swprintf, wide)
	var output [32]byte
	format := []byte("%w8d\x00")
	n := snprintf(&output[0], uintptr(len(output)), &format[0], 257)
	if n != 1 || output[0] != '1' || output[1] != 0 {
		return false
	}
	format = []byte("%wf32u\x00")
	n = snprintf(&output[0], uintptr(len(output)), &format[0], 4294967297)
	if n != 10 || string(output[:11]) != "4294967297\x00" {
		return false
	}
	var woutput [32]uint32
	wformat := []uint32{'%', 'w', '8', 'd', 0}
	n = swprintf(&woutput[0], uintptr(len(woutput)), &wformat[0], 257)
	if n != 1 || woutput[0] != '1' || woutput[1] != 0 {
		return false
	}
	wformat = []uint32{'%', 'w', 'f', '3', '2', 'u', 0}
	n = swprintf(&woutput[0], uintptr(len(woutput)), &wformat[0], 4294967297)
	if n != 10 {
		return false
	}
	for i, c := range "4294967297" {
		if woutput[i] != uint32(c) {
			return false
		}
	}
	return woutput[10] == 0
}
