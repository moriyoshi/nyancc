package nyancc

import (
	"io/fs"

	"github.com/nyanjit/nyancc/headers"
)

// StandardHeaders returns a virtual include root for the compiler's C23 header
// subset, suitable for SourceOptions.IncludeFS. The headers target the
// compiler's LP64 data model. On Linux amd64 and arm64, Program links supported
// hosted declarations from the I/O, general utility, string, character,
// locale, time, assertion, and errno headers against GNU libc. C23 scanning
// and integer conversion use symbols available since glibc 2.38. Termination
// callbacks registered in a compiled Program are run by its exit or quick_exit.
// RunMain calls exit when the initial call to main returns.
// Signal and non-local jump interfaces use GNU libc. A non-local jump must
// stay within the C call chain on the same OS thread. Math and floating-point
// environment functions use GNU libm or the compiler's bundled implementations.
//
// stdarg.h uses the native argument layout on Linux amd64 and arm64. The
// compiler bundles the external functions declared by stdbit.h and lowers the
// checked-arithmetic macros in stdckdint.h directly.
func StandardHeaders() fs.FS {
	return headers.Files
}
