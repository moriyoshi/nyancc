//go:build !linux

package nyancc

import "fmt"

func openNativeLibc() (func(string) (uintptr, error), func() error, error) {
	return nil, nil, fmt.Errorf("GNU libc loading is supported on Linux")
}
