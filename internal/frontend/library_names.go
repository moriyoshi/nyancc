package frontend

// IsContextBuiltinName reports whether name is one of the four context
// functions. The compiler owns them: their addresses cannot be taken.
func IsContextBuiltinName(name string) bool {
	switch name {
	case "getcontext", "setcontext", "makecontext", "swapcontext":
		return true
	}
	return false
}
