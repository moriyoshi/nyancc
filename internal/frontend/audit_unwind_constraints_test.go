package frontend

// splitOnly keeps probes that need Go's split prologue (direct calls between
// go_abi functions, a context parameter) when this build has it.
func splitOnly(probes []probe) []probe {
	if GoABISplit {
		return probes
	}
	return nil
}
