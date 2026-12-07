//go:build !linux

package nyancc

import "fmt"

func openAtomicLibrary() (lookup func(string) (uintptr, error), close func() error, err error) {
	return nil, nil, fmt.Errorf("automatic libatomic loading is supported on Linux")
}
