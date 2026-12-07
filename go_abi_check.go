package nyancc

// The restrictions on [[nyancc::go_abi]] functions that can be decided from the
// parsed and linked program (docs/STUDY-go-abi.md section 5). They are compile
// errors, never fallbacks: a go_abi function runs on the goroutine stack with a
// registered frame, and anything that cannot be proved sound there is refused
// with its position.
//
//	G1  no setjmp/longjmp/context functions/checkpoints
//	G1b no try, raise, clean-up attributes or defer (not yet supported)
//	G5  scalar signature (records, complex, long double need nyanjit R3 stage 3)
//	G6  thread-affine state is handled by the thread pin (go_abi_pin.go)
//	G9  a go_abi function has no C-ABI entry: C-ABI code cannot call it or take
//	    its address
//
// The object-level rules (pointers to locals) are in go_abi_objects.go.

import (
	"errors"
	"github.com/nyanjit/nyancc/internal/frontend"
	"strings"
)

// goABILowerError positions an error of the lowering of a go_abi body.
func goABILowerError(fn *frontend.IntFunction, err error) error {
	var diagnostic *frontend.GoABIError
	if errors.As(err, &diagnostic) {
		return err
	}
	if strings.Contains(err.Error(), "stack area") && strings.Contains(err.Error(), "bytes") {
		return goABICompileError(fn, err)
	}
	return fn.GoABIPos.Errorf("go_abi function %q: %v", fn.Name, err)
}
