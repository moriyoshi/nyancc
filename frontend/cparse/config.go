package cparse

import (
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/nyanjit/nyancc/frontend/ctypes"
)

// Standard is the language standard. Only C23 is implemented.
type Standard uint8

const (
	// C23 is ISO C23 (N3220); the GNU extensions the front end implements are
	// rejected.
	C23 Standard = iota
	// GNU23 is -std=gnu23: C23 plus those GNU extensions (named variadic
	// macro parameters, alternate keywords such as __inline__, zero-length
	// arrays, flexible-array structures as last members, stray ';' at file
	// scope, the function-pointer to void * conversion).
	GNU23
)

func (s Standard) String() string {
	if s == GNU23 {
		return "gnu23"
	}
	return "c23"
}

// Macro is one -D or -U option. A definition is NAME (the value 1),
// NAME=VALUE (VALUE may be empty) or NAME(parameters)=VALUE; an Undefine holds
// only a NAME.
type Macro struct {
	Undefine bool
	Text     string
}

// Define returns the option -DTEXT.
func Define(text string) Macro { return Macro{Text: text} }

// Undefine returns the option -UNAME.
func Undefine(name string) Macro { return Macro{Undefine: true, Text: name} }

// Limits bound the work done for one unit. Zero selects the default; the
// defaults are chosen so that a hostile input cannot use unbounded time or
// memory with the other limits at their defaults. A negative value is
// invalid.
type Limits struct {
	// MaxSourceBytes bounds the main source and every included or embedded
	// file (default DefaultMaxSourceBytes).
	MaxSourceBytes int64
	// MaxIncludeDepth bounds #include nesting (default 100).
	MaxIncludeDepth int
	// MaxTokens bounds the number of preprocessing tokens of the unit after
	// macro expansion (default DefaultMaxTokens).
	MaxTokens int
	// MaxMacroExpansion bounds how many more tokens than its input one
	// macro-expanded chunk may produce (default and upper bound: 65536).
	MaxMacroExpansion int
	// MaxDiagnostics bounds the diagnostics kept in the Unit (default 1000);
	// the rest are counted in Unit.DroppedDiagnostics.
	MaxDiagnostics int
}

// Default limits.
const (
	DefaultMaxSourceBytes = 16 << 20
	DefaultMaxTokens      = 4 << 20
	DefaultMaxDiagnostics = 1000
)

// Features are the translation options of the compiler that change what the
// parser accepts or how declarations are analysed.
type Features struct {
	// UContextNoSigmask is -fucontext-no-sigmask.
	UContextNoSigmask bool
	// UnwindLongjmp is -funwind-longjmp.
	UnwindLongjmp bool
	// BluntSetjmpMemory is -fblunt-setjmp-memory.
	BluntSetjmpMemory bool
}

// Config is the whole configuration of the front end: the target, the
// language, the translation environment, macros, include search, features,
// warning policy and limits. The zero value is valid: host target, C23, hosted,
// the bundled standard headers, default limits, every warning on.
//
// Include search. Every root is an fs.FS holding the files of one directory,
// in the order given. Quoted includes search the directory of the including
// file (SourceDir for the main source), then Quote, Include, System, the
// bundled headers (unless NoStandardHeaders) and After. Angle-bracket includes
// skip the first two. System and After are system headers: a system header
// may redefine a macro with a different replacement list without a diagnostic.
// File names in positions are virtual: the main source keeps the name given
// to Parse, files of SourceDir are named relative to it, and the other roots
// are "quote0/", "include0/", "system0/", "after0/" and "standard/" followed
// by the path in the root (the index counts within its list).
type Config struct {
	// Target is the machine; the zero value is the host.
	Target ctypes.Target
	// Standard is the language standard.
	Standard Standard
	// Freestanding selects a freestanding environment (__STDC_HOSTED__ 0).
	Freestanding bool

	// Macros are the -D and -U options in order; NoPlatformMacros is -undef
	// (no __linux__, __SIZEOF_INT__ and the like; the standard macros stay).
	Macros           []Macro
	NoPlatformMacros bool

	// SourceDir is the directory of the main source for quoted includes
	// (nil: none).
	SourceDir fs.FS
	// Quote, Include, System and After are the search roots (-iquote, -I,
	// -isystem, -idirafter).
	Quote, Include, System, After []fs.FS
	// NoStandardHeaders (-nostdinc) leaves out the bundled C23 headers.
	NoStandardHeaders bool
	// ForcedIncludes (-include) are included before the first line, looked up
	// in SourceDir and then like a quoted include.
	ForcedIncludes []string

	// Features are the compiler's translation options.
	Features Features
	// Warnings is the warning policy. Warnings are always collected in
	// Unit.Diagnostics after the policy has been applied.
	Warnings WarningPolicy
	// Warn, when set, is called for every diagnostic that is kept, as it is
	// produced (a warning, and the error that ends the parse). It runs on the
	// goroutine that called Parse.
	Warn func(Diagnostic)
	// Limits bound the work.
	Limits Limits
	// Time is the translation time of __DATE__ and __TIME__ (zero: now).
	// Fix it for reproducible output.
	Time time.Time
}

// Validate reports a configuration the front end cannot honour.
func (c *Config) Validate() error {
	if c.Standard != C23 && c.Standard != GNU23 {
		return fmt.Errorf("cparse: unsupported language standard %d", int(c.Standard))
	}
	l := c.Limits
	if l.MaxSourceBytes < 0 || l.MaxIncludeDepth < 0 || l.MaxTokens < 0 || l.MaxMacroExpansion < 0 || l.MaxDiagnostics < 0 {
		return errors.New("cparse: negative limit")
	}
	for _, list := range [][]fs.FS{c.Quote, c.Include, c.System, c.After} {
		for _, f := range list {
			if f == nil {
				return errors.New("cparse: nil include root")
			}
		}
	}
	return nil
}

func (l Limits) sourceBytes() int64 {
	if l.MaxSourceBytes > 0 {
		return l.MaxSourceBytes
	}
	return DefaultMaxSourceBytes
}

func (l Limits) tokens() int {
	if l.MaxTokens > 0 {
		return l.MaxTokens
	}
	return DefaultMaxTokens
}

func (l Limits) diagnostics() int {
	if l.MaxDiagnostics > 0 {
		return l.MaxDiagnostics
	}
	return DefaultMaxDiagnostics
}
