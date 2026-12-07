//go:build linux && (amd64 || arm64)

package frontend

// Direct calls between go_abi functions need Go's split prologue.
var goABICallerSource = func() string {
	if !GoABISplit {
		return ""
	}
	return "[[nyancc::go_abi]] int caller(int x) { [[nyancc::cleanup(note)]] int a = 1; return plain(x) + 100; }\n"
}()
