//go:build !linux

package nyancc

import (
	"fmt"

	"github.com/moriyoshi/nyanjit/compile"
)

const tlsGetterSymbol = "c:tls:get"

func prepareTLSRuntime(target compile.Target, size, align int, functions, overrides map[string]uintptr) ([]intNativeTemplate, func() error, error) {
	return nil, nil, fmt.Errorf("native thread-local storage is unsupported on this platform")
}
