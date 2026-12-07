package nyancc

import "github.com/ebitengine/purego"

func openNativeLibc() (func(string) (uintptr, error), func() error, error) {
	handle, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil, nil, err
	}
	return func(name string) (uintptr, error) { return purego.Dlsym(handle, name) }, func() error { return purego.Dlclose(handle) }, nil
}
