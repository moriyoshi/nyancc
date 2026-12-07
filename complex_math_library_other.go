//go:build !linux

package nyancc

import "fmt"

func openComplexMathLibrary() (func(string) (uintptr, error), func() error, error) {
	return nil, nil, fmt.Errorf("automatic libm loading is supported on Linux")
}
