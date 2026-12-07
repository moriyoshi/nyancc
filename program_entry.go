package nyancc

import (
	"fmt"
	"math"
	"reflect"

	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// CEntryAddress returns the platform C ABI entry point of an external
// definition. Programs compiled with the Go entry convention also provide
// this entry for C callers. The address can be used for variadic and
// aggregate signatures according to the platform C ABI.
//
// Raw calls bypass Program's lifetime synchronization. The caller must
// finish all uses of the address before closing the program.
func (p *Program) CEntryAddress(name string) (uintptr, error) {
	if p == nil {
		return 0, execution.ErrClosed
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.native == nil || p.closed {
		return 0, execution.ErrClosed
	}
	if p.exports[name] == "" {
		return 0, fmt.Errorf("no external function %q", name)
	}
	code := p.native.codes[name]
	if code == nil {
		return 0, fmt.Errorf("function %q has no C entry: a [[nyancc::go_abi]] function exists only as a Go entry", name)
	}
	return code.EntryAddress()
}

// GoFunc sets a function variable to invoke an external definition through
// its Go ABI entry. Compile with abi.Go or declare that function extern "Go".
// fptr must point to a Go function variable. Use Go integer types of the
// C representation's width and signedness, float32 or float64, bool,
// and uintptr for C pointers. Use CallWithRecords or CallVariadic for
// signatures that contain aggregates, long double, complex, or varargs.
// Keep Go-backed objects passed by address alive and pinned for as long as
// C can access them.
// The function keeps the program reachable and panics if a call fails,
// including calls after Close. Use Call to receive execution errors.
func (p *Program) GoFunc(name string, fptr any) error {
	if p == nil {
		return execution.ErrClosed
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.native == nil || p.closed {
		return execution.ErrClosed
	}
	if p.goSignatures == nil {
		return fmt.Errorf(`GoFunc requires abi.Go or an extern "Go" declaration`)
	}
	fn := p.goSignatures[name]
	if fn == nil {
		if p.exports[name] != "" {
			return fmt.Errorf("function %q has no Go entry", name)
		}
		return fmt.Errorf("no external function %q", name)
	}
	dst := reflect.ValueOf(fptr)
	if !dst.IsValid() || dst.Kind() != reflect.Pointer || dst.IsNil() || dst.Elem().Kind() != reflect.Func || !dst.Elem().CanSet() {
		return execution.ErrSignature
	}
	typ := dst.Elem().Type()
	if fn.Variadic || typ.IsVariadic() || typ.NumIn() != len(fn.Params) {
		return execution.ErrSignature
	}
	for i, param := range fn.Params {
		if !frontend.MatchesGoScalar(param.Typ, typ.In(i)) {
			return fmt.Errorf("%w: %q parameter %d has C type %s", execution.ErrSignature, name, i+1, param.Typ.Name)
		}
	}
	if fn.Result.IsVoid() {
		if typ.NumOut() != 0 {
			return execution.ErrSignature
		}
	} else if typ.NumOut() != 1 || !frontend.MatchesGoScalar(fn.Result, typ.Out(0)) {
		return fmt.Errorf("%w: %q returns C type %s", execution.ErrSignature, name, fn.Result.Name)
	}

	dst.Elem().Set(reflect.MakeFunc(typ, func(args []reflect.Value) []reflect.Value {
		words := make([]uintptr, len(args))
		for i, arg := range args {
			words[i] = goScalarWord(arg)
		}
		result, err := p.Call(name, words...)
		if err != nil {
			panic(err)
		}
		if fn.Result.IsVoid() {
			return nil
		}
		return []reflect.Value{goScalarResult(typ.Out(0), result)}
	}))
	return nil
}

func goScalarWord(arg reflect.Value) uintptr {
	switch arg.Kind() {
	case reflect.Bool:
		if arg.Bool() {
			return 1
		}
		return 0
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return uintptr(arg.Int())
	case reflect.Float32:
		f := arg.Convert(reflect.TypeFor[float32]()).Interface().(float32)
		return uintptr(math.Float32bits(f))
	case reflect.Float64:
		f := arg.Convert(reflect.TypeFor[float64]()).Interface().(float64)
		return uintptr(math.Float64bits(f))
	default:
		return uintptr(arg.Uint())
	}
}

func goScalarResult(typ reflect.Type, word uintptr) reflect.Value {
	result := reflect.New(typ).Elem()
	switch typ.Kind() {
	case reflect.Bool:
		result.SetBool(word != 0)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		result.SetInt(int64(word))
	case reflect.Float32:
		result.Set(reflect.ValueOf(math.Float32frombits(uint32(word))).Convert(typ))
	case reflect.Float64:
		result.Set(reflect.ValueOf(math.Float64frombits(uint64(word))).Convert(typ))
	default:
		result.SetUint(uint64(word))
	}
	return result
}
