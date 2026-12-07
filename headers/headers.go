// Package headers holds nyancc's own C23 headers (the freestanding subset and
// the hosted declarations), embedded for the preprocessor.
package headers

import "embed"

// Files is the embedded directory of headers, rooted at the headers
// themselves (stdint.h, stddef.h, ...).
//
//go:embed *.h nyancc/*.h
var Files embed.FS
