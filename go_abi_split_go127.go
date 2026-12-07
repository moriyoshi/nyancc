//go:build go1.27 && !go1.28 && !nyanjit_no_split_prologue

package nyancc

const goABIFrameBytes = 32 << 10
