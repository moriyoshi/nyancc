package frontend

import (
	"fmt"
	"strconv"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

type unicodeRange struct{ lo, hi rune }

func inUnicodeRanges(r rune, ranges []unicodeRange) bool {
	lo, hi := 0, len(ranges)
	for lo < hi {
		mid := (lo + hi) / 2
		if r < ranges[mid].lo {
			hi = mid
		} else if r > ranges[mid].hi {
			lo = mid + 1
		} else {
			return true
		}
	}
	return false
}

// identifierRune returns the decoded character and its source width. A UCN
// outside a literal cannot designate a basic source character or a control.
func fmtIdentifierError() error { return fmt.Errorf("invalid universal character name") }

func identifierRune(s string) (rune, int, error) {
	if len(s) == 0 {
		return 0, 0, nil
	}
	if s[0] == '\\' && len(s) > 1 && (s[1] == 'u' || s[1] == 'U') {
		n := 4
		if s[1] == 'U' {
			n = 8
		}
		if len(s) < n+2 {
			return 0, 0, fmtIdentifierError()
		}
		for _, c := range s[2 : n+2] {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return 0, 0, fmtIdentifierError()
			}
		}
		v, err := strconv.ParseUint(s[2:n+2], 16, 32)
		if err != nil || v > utf8.MaxRune || v >= 0xd800 && v <= 0xdfff || v < 0xa0 {
			return 0, 0, fmtIdentifierError()
		}
		return rune(v), n + 2, nil
	}
	r, n := utf8.DecodeRuneInString(s)
	return r, n, nil
}

func identifierAllowed(r rune, first bool) bool {
	if r == '_' {
		return true
	}
	if first {
		return inUnicodeRanges(r, xidStartRanges[:])
	}
	return inUnicodeRanges(r, xidContinueRanges[:])
}

func identifierNFC(s string) bool { return norm.NFC.IsNormalString(s) }
