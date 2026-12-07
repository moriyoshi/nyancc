package nyancc

import "testing"

// A UTF-8 byte order mark at the start of a source file is skipped rather than
// treated as a stray source character (J.3.3 (1): the mapping from physical
// source characters is implementation-defined).
func TestAuditHJSourceByteOrderMark(t *testing.T) {
	auditRun(t, "\xef\xbb\xbfint f(void) { return 3; }\n", 3)
}

// A BOM combines with CRLF line ends.
func TestAuditHJSourceBOMWithCRLF(t *testing.T) {
	auditRun(t, "\xef\xbb\xbf#define V 4\r\nint f(void) { return V; }\r\n", 4)
}
