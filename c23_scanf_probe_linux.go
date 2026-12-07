//go:build linux

package nyancc

import "github.com/ebitengine/purego"

// Some C23 symbols report EOF after a completed, assignment-suppressed
// conversion or accept a partial character field.
func nativeC23NarrowScanfSupported(lookup func(string) (uintptr, error)) bool {
	addr, err := lookup("__isoc23_sscanf")
	if err != nil || addr == 0 {
		return false
	}
	var scan func(*byte, *byte, *int32) int32
	purego.RegisterFunc(&scan, addr)
	input, format := []byte("7\x00"), []byte("%*d%d\x00")
	var value int32
	if scan(&input[0], &format[0], &value) != 0 {
		return false
	}
	value = -1
	format = []byte("%2c\x00")
	return scan(&input[0], &format[0], &value) == 0 && value == -1
}

func nativeC23WideScanfSupported(lookup func(string) (uintptr, error)) bool {
	addr, err := lookup("__isoc23_swscanf")
	if err != nil || addr == 0 {
		return false
	}
	var scan func(*uint32, *uint32, *int32) int32
	purego.RegisterFunc(&scan, addr)
	input, format := []uint32{'7', 0}, []uint32{'%', '*', 'd', '%', 'd', 0}
	var value int32
	if scan(&input[0], &format[0], &value) != 0 {
		return false
	}
	value = -1
	format = []uint32{'%', '2', 'c', 0}
	return scan(&input[0], &format[0], &value) == 0 && value == -1
}
