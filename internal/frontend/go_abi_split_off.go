//go:build !(go1.27 && !go1.28 && !nyanjit_no_split_prologue)

package frontend

// GoABISplit is false: other Go releases, and the nyanjit_no_split_prologue
// tag, keep nyanjit's earlier managed frames (no stack check, at most 640
// bytes, no generated Go-to-Go calls).
const GoABISplit = false
