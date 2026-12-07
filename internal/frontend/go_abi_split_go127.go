//go:build go1.27 && !go1.28 && !nyanjit_no_split_prologue

package frontend

// GoABISplit mirrors nyanjit's gate: managed Go functions begin with Go's
// split prologue, so their frames can grow the goroutine stack and they can
// call each other (execution.BindGroup).
const GoABISplit = true
