//go:build !linux

package nyancc

import "fmt"

func openLibgcc() (lookup func(string) (uintptr, error), close func() error, err error) {
	return nil, nil, fmt.Errorf("automatic libgcc_s loading is supported on Linux")
}
