package nyancc

import "github.com/ebitengine/purego"

func openAtomicLibrary() (lookup func(string) (uintptr, error), close func() error, err error) {
	handle, err := purego.Dlopen(atomicLibraryName, purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, nil, err
	}
	return func(name string) (uintptr, error) { return purego.Dlsym(handle, name) }, func() error { return purego.Dlclose(handle) }, nil
}
