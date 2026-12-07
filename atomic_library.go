package nyancc

import (
	"errors"
	"fmt"
)

const atomicLibraryName = "libatomic.so.1"

// Runtime calls use a private binding to avoid collisions with C declarations.
func atomicRuntimeSymbol(name string) string { return "c:atomic-runtime:" + name }

// Load libatomic only when a required helper has not been supplied by the caller.
func bindAtomicBuiltins(required map[string]struct{}, functions, supplied map[string]uintptr) (func() error, error) {
	var lookup func(string) (uintptr, error)
	var close func() error
	for name := range required {
		address := supplied[name]
		if address == 0 {
			var err error
			if lookup == nil {
				lookup, close, err = openAtomicLibrary()
				if err != nil {
					return nil, fmt.Errorf("load atomic runtime for %s: %w", name, err)
				}
			}
			address, err = lookup(name)
			if err != nil {
				return nil, errors.Join(fmt.Errorf("resolve atomic runtime symbol %s: %w", name, err), close())
			}
		}
		functions[atomicRuntimeSymbol(name)] = address
	}
	return close, nil
}
