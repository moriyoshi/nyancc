package cparse

import "strings"

// WarningKind says what a -W option does to one named warning.
type WarningKind int

const (
	WarnEnable  WarningKind = iota // -Wname
	WarnDisable                    // -Wno-name
	WarnError                      // -Werror=name
	WarnNoError                    // -Wno-error=name
)

// WarningOption is one -W option naming a warning, in command-line order.
type WarningOption struct {
	Kind WarningKind
	Name string
}

// WarningPolicy is the warning-related part of a Config.
//
// Every warning nyancc has is on by default, so -Wall, -Wextra and -Wname for
// a known warning change nothing; -Wno-name, -w, -Werror and -Werror=name do.
// Names this version does not know (-Wshadow, -Wno-foo) are kept in Options
// and have no effect, as gcc ignores an unknown -Wno-*.
type WarningPolicy struct {
	// Suppress is -w: no warnings at all.
	Suppress bool
	// Error is -Werror: every warning that is not disabled is an error.
	// -Wno-error clears it.
	Error bool
	// Pedantic is -pedantic; PedanticErrors is -pedantic-errors, which also
	// turns the nyancc-extension warning into an error. Neither adds warnings:
	// nyancc already diagnoses the extensions it has.
	Pedantic, PedanticErrors bool
	// Options are the named -W options, in order; the last one for a name wins.
	Options []WarningOption
}

// Stable warning names. WarningNames lists them.
const (
	WarnCpp                 = "cpp"                     // #warning
	WarnDeprecated          = "deprecated-declarations" // use of a [[deprecated]] entity
	WarnUnusedResult        = "unused-result"           // dropped result of a [[nodiscard]] call
	WarnBackslashNewlineEOF = "backslash-newline-at-eof"
	WarnPragmas             = "pragmas" // malformed or ignored #pragma
	WarnNyanccExtension     = "nyancc-extension"
	WarnTryUnreachable      = "try-unreachable-catch"
	// WarnFunctionPointerToVoid is the GNU conversion between a function
	// pointer and void * (-std=gnu23 only; strict C23 rejects it).
	WarnFunctionPointerToVoid = "function-pointer-to-void"
	warnOther                 = "other"
)

// WarningNames returns the warning names the options -W<name>, -Wno-<name> and
// -Werror=<name> act on.
func WarningNames() []string {
	return []string{WarnBackslashNewlineEOF, WarnCpp, WarnDeprecated, WarnFunctionPointerToVoid, WarnNyanccExtension, WarnPragmas, WarnTryUnreachable, WarnUnusedResult}
}

// ClassifyWarning returns the stable name of a formatted warning message, or
// "other" for one that has none.
func ClassifyWarning(message string) string {
	switch {
	case strings.Contains(message, "#warning"):
		return WarnCpp
	case strings.Contains(message, "is deprecated"):
		return WarnDeprecated
	case strings.Contains(message, "attribute nodiscard"):
		return WarnUnusedResult
	case strings.Contains(message, "backslash-newline at end of file"):
		return WarnBackslashNewlineEOF
	case strings.Contains(message, "#pragma pack"), strings.Contains(message, "malformed #pragma"):
		return WarnPragmas
	case strings.Contains(message, "is a Nyancc extension"):
		return WarnNyanccExtension
	case strings.Contains(message, "no catch clause can ever run"):
		return WarnTryUnreachable
	case strings.Contains(message, "conversion between a function pointer and 'void *'"):
		return WarnFunctionPointerToVoid
	}
	return warnOther
}

// Decide applies the policy to a warning with the given stable name: whether
// it is reported at all, and whether it is reported as an error.
func (p WarningPolicy) Decide(name string) (report, asError bool) {
	if p.Suppress {
		return false, false
	}
	asError = p.Error || p.PedanticErrors && name == WarnNyanccExtension
	report = true
	for _, o := range p.Options {
		if o.Name != name {
			continue
		}
		switch o.Kind {
		case WarnEnable:
			report = true
		case WarnDisable:
			report = false
		case WarnError:
			asError, report = true, true
		case WarnNoError:
			asError = false
		}
	}
	return report, report && asError
}
