package frontend

import (
	"reflect"
)

func MatchesGoScalar(c CType, g reflect.Type) bool {
	if c.IsBool() {
		return g.Kind() == reflect.Bool
	}
	if c.IsPointer() || c.IsNullptr() {
		return g.Kind() == reflect.Uintptr
	}
	if c.Size() != int(g.Size()) {
		return false
	}
	switch g.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return c.IsInteger() && !c.Unsigned
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return c.IsInteger() && c.Unsigned
	case reflect.Float32, reflect.Float64:
		return c.IsFloating() && !c.IsLongDouble()
	default:
		return false
	}
}
