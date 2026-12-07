package frontend

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"
)

// SourceOptions controls the virtual source name and header search filesystem.
// Quoted includes search the including file's directory first. Both forms
// then search IncludePaths in order, followed by the filesystem root.
// Names and paths use slash-separated fs.FS paths; absolute paths are
// rejected, and a name with ".." is accepted only when the resolved path
// stays inside the include root that holds the including file (the root of
// a search path, or of the main source's directory).
// Binary resources for #embed use the same IncludeFS search. Each #embed
// directive can supply up to 16 MiB before conversion to preprocessing tokens.
type SourceOptions struct {
	// GNU (-std=gnu23) enables the GNU extensions the frontend implements:
	// named variadic macro parameters, alternate keywords (__inline__ ...),
	// zero-length arrays, a flexible-array structure as a last member and
	// extra ';' between external declarations. Strict C23 rejects them.
	GNU          bool
	Name         string
	IncludeFS    fs.FS
	IncludePaths []string
	// Hosted sets __STDC_HOSTED__ to 1 for this translation unit.
	Hosted bool
	// UContextNoSigmask (-fucontext-no-sigmask) makes getcontext, swapcontext
	// and setcontext skip the signal mask system call; uc_sigmask is then
	// unspecified. The setting of any unit of a program applies to the
	// program's context library.
	UContextNoSigmask bool
	// UnwindLongjmp (-funwind-longjmp) makes longjmp, _longjmp and siglongjmp
	// run the clean-ups, defer bodies and VLA releases of the scopes they
	// skip, innermost first, as phase two of a raise does, instead of
	// stopping the program (docs/DESIGN-unwind.md, "longjmp"). The setting of
	// any unit of a program applies to the program's setjmp and signal
	// libraries. Objects made with and without it should not be linked
	// together: the linker keeps one copy of each library, the first one
	// (never a silent skip either way; see the design).
	UnwindLongjmp bool
	// NoUnwindTables (-fno-asynchronous-unwind-tables, -fno-unwind-tables)
	// leaves the call frame information (.eh_frame) out of the ELF objects
	// made from the unit. Without it the object describes every function it
	// has machine code for, as GCC does for Linux (docs/IMPLEMENTATION_DEFINED.md,
	// ".eh_frame"). The setting of any unit of an object applies to all of it.
	NoUnwindTables bool
	// PlainChar overrides the signedness of plain char (-fsigned-char,
	// -funsigned-char); the zero value keeps the target's default. The code
	// that supplies the Target applies it with Target.WithPlainChar: bundled
	// library units never set it.
	PlainChar CharSigning
	// Time is the translation time reported by __DATE__ and __TIME__. The
	// zero value means the time of the call.
	Time time.Time
	// BluntReturnsTwiceMemory (-fblunt-setjmp-memory) keeps every local and
	// parameter of a function that calls setjmp, getcontext or try in
	// memory instead of applying the precise rule (setjmp_memory.go). The
	// environment variable NYANCC_BLUNT_SETJMP=1 does the same for every unit.
	BluntReturnsTwiceMemory bool
	// Macros are the -D and -U options, applied in order after the predefined
	// macros and before the source (docs/IMPLEMENTATION_DEFINED.md,
	// "Predefined macros"). An invalid one makes preprocessing fail.
	Macros []MacroOption
	// NoPlatformMacros (-undef) leaves out the macros that describe the
	// target (__linux__, __aarch64__, __SIZEOF_INT__ and the rest of
	// platformMacros). The standard predefined macros stay.
	NoPlatformMacros bool
	// SystemIncludePaths are the search paths (names as in IncludePaths) whose
	// headers are system headers: -isystem and -idirafter directories and the
	// bundled headers. As in gcc, a system header may redefine a macro with a
	// different replacement list (glibc's <math.h> redefines INFINITY and NAN,
	// which <float.h> defines in C23); the new definition replaces the old one
	// without a diagnostic. Elsewhere it is still an error.
	SystemIncludePaths []string
	// BundledIncludePath is the search path (a name as in IncludePaths) of
	// nyancc's own headers. The headers of compilerOwnedHeaders are looked up
	// there first, whatever the order of the search paths: their contents
	// belong to the compiler (setjmp.h and ucontext.h declare built-ins), so a
	// copy in a system directory (glibc's) must not shadow them.
	BundledIncludePath string
	// QuoteIncludePaths (-iquote) are searched after the including file's
	// directory and before IncludePaths, for #include "name" only.
	QuoteIncludePaths []string
	// ForcedIncludes (-include FILE) are included, in order, before the first
	// line of the source and after the macro options, as if the source began
	// with #include "FILE". They are looked up like a quoted include of a
	// file in the current directory.
	ForcedIncludes []string
	// MaxIncludeDepth (-fmax-include-depth=N) bounds #include nesting. Zero
	// selects the default, 100.
	MaxIncludeDepth int
	// IncludeObserver, when set, receives the search-filesystem path of every
	// file the preprocessor includes (for -M dependency output).
	IncludeObserver func(path string)
	// Warning receives formatted preprocessing diagnostics, including #warning.
	Warning func(string)
	// Context, when set, is checked while preprocessing and parsing: once it
	// is done the call returns a *CanceledError wrapping its error. The check
	// runs at least once per source line and per 1024 parser steps.
	Context context.Context
	// MaxSourceBytes bounds the main source and every included or embedded
	// file (zero: 256 MiB, the limit that always applied).
	MaxSourceBytes int64
	// MaxTokens bounds the number of preprocessing tokens the preprocessor
	// produces (zero: no limit).
	MaxTokens int
	// MaxMacroExpansion bounds how many more tokens than its input one
	// macro-expanded chunk may produce (zero: the built-in 65536; a larger
	// value does not raise the built-in bound).
	MaxMacroExpansion int
}

// CanceledError reports that SourceOptions.Context ended the work.
type CanceledError struct{ Err error }

func (e *CanceledError) Error() string { return "canceled: " + e.Err.Error() }
func (e *CanceledError) Unwrap() error { return e.Err }

// checkpoint is called from the loops of the preprocessor and the parser. It
// panics with a *CanceledError, recovered by the entry points, when the
// context is done; the context is looked at once per 256 calls.
type checkpoint struct {
	ctx context.Context
	n   uint32
}

func (c *checkpoint) tick() {
	if c.ctx == nil {
		return
	}
	c.n++
	if c.n&255 == 0 {
		if err := c.ctx.Err(); err != nil {
			panic(&CanceledError{Err: err})
		}
	}
}

// recoverCanceled turns the panic of checkpoint.tick into an error.
func recoverCanceled(err *error) {
	if r := recover(); r != nil {
		if c, ok := r.(*CanceledError); ok {
			*err = c
			return
		}
		panic(r)
	}
}

// systemFile reports whether the file at an IncludeFS path was found under a
// system search path.
func (o SourceOptions) systemFile(file string) bool {
	root, _, _ := strings.Cut(file, "/")
	for _, system := range o.SystemIncludePaths {
		if system == root {
			return true
		}
	}
	return false
}

type preprocessor struct {
	macros  macroTable
	options SourceOptions
	target  Target
	once    map[string]bool // Files that executed #pragma once, by search path.
	current string          // The file being processed, for _Pragma("once").
	files   *sourceMap      // Every file read so far; a token's loc.file indexes it.
	memo    *macroMemo      // Object-like macro template cache; nil when off.
	check   checkpoint
}

// markOnce records that the file at path must not be included again.
func (p *preprocessor) markOnce(path string) {
	if path == "" {
		return
	}
	if p.once == nil {
		p.once = make(map[string]bool)
	}
	p.once[path] = true
}

// compilerOwnedHeaders are the standard headers that glibc also has and that
// nyancc must supply itself.
var compilerOwnedHeaders = map[string]bool{"setjmp.h": true, "ucontext.h": true}

const maxIncludeDepth = 100

func (o SourceOptions) includeDepthLimit() int {
	if o.MaxIncludeDepth > 0 {
		return o.MaxIncludeDepth
	}
	return maxIncludeDepth
}

func (p *preprocessor) include(directive PpToken, operands []PpToken, from string, depth int) ([]PpToken, error) {
	if depth >= p.options.includeDepthLimit() {
		return nil, directive.Pos.Errorf("maximum #include depth exceeded")
	}
	name, quoted, err := p.includeName(operands)
	if err != nil {
		return nil, directive.Pos.Errorf("invalid #include: %v", err)
	}
	original := name
	name, ok := cleanIncludeName(name)
	if !ok {
		return nil, directive.Pos.Errorf("invalid #include path %q", original)
	}
	if !quoted && name == "stdc-predef.h" {
		// The compiler owns this header, as gcc does (glibc's features.h
		// includes it and says gcc preincludes it): it states the
		// __STDC_IEC_*__ macros that nyancc predefines itself and that a
		// program may not redefine, so a copy found in a search directory
		// (glibc's) would be an error. Including it is a no-op.
		return nil, nil
	}
	if p.options.IncludeFS == nil {
		return nil, directive.Pos.Errorf("cannot include %q: no include filesystem configured", name)
	}
	var dirs []string
	roots := map[string]string{} // search directory -> the root it must not leave
	if quoted {
		if from != "" && !validIncludePath(from) {
			return nil, directive.Pos.Errorf("invalid source path %q", from)
		}
		dirs = append(dirs, path.Dir(from))
		roots[path.Dir(from)] = p.options.includeRoot(from)
	}
	if quoted {
		dirs = append(dirs, p.options.QuoteIncludePaths...)
	}
	if !quoted && p.options.BundledIncludePath != "" && compilerOwnedHeaders[name] {
		dirs = append(dirs, p.options.BundledIncludePath)
	}
	dirs = append(dirs, p.options.IncludePaths...)
	dirs = append(dirs, ".")
	escaped := ""
	for _, dir := range dirs {
		if !validIncludePath(dir) {
			return nil, directive.Pos.Errorf("invalid include search path %q", dir)
		}
		root := dir
		if r, ok := roots[dir]; ok {
			root = r
		}
		candidate, inside := includeCandidate(dir, root, name)
		if !inside {
			if escaped == "" {
				escaped = fmt.Sprintf("%q leaves the include root %q (from %q)", original, root, dir)
			}
			continue
		}
		if p.once[candidate] {
			if _, statErr := fs.Stat(p.options.IncludeFS, candidate); statErr == nil {
				return nil, nil
			}
		}
		data, readErr := readIncludeFile(p.options.IncludeFS, candidate, p.options.sourceLimit())
		if errors.Is(readErr, fs.ErrNotExist) {
			continue
		}
		if readErr != nil {
			return nil, directive.Pos.Errorf("cannot include %q: %v", candidate, readErr)
		}
		if p.options.IncludeObserver != nil {
			p.options.IncludeObserver(candidate)
		}
		saved := p.current
		result, err := p.file(string(data), candidate, depth+1)
		p.current = saved
		if err != nil {
			return nil, directive.Pos.Errorf("in included file %q: %v", candidate, err)
		}
		return result[:len(result)-1], nil
	}
	if escaped != "" {
		return nil, directive.Pos.Errorf("include file %q not found: the path %s", original, escaped)
	}
	return nil, directive.Pos.Errorf("include file %q not found", name)
}

// maxIncludeBytes bounds one included file.
const maxIncludeBytes = 256 << 20

// readIncludeFile reads a regular file. Opening a FIFO would block forever and
// a device such as /dev/zero never ends, so anything else is refused before it
// is opened, and the read is bounded.
func (o SourceOptions) sourceLimit() int64 {
	if o.MaxSourceBytes > 0 {
		return o.MaxSourceBytes
	}
	return maxIncludeBytes
}

func readIncludeFile(fsys fs.FS, name string, limit int64) ([]byte, error) {
	info, err := fs.Stat(fsys, name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() && !info.IsDir() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%s is larger than %d bytes", name, limit)
	}
	return data, nil
}

func validIncludePath(name string) bool {
	return !strings.Contains(name, "\\") && fs.ValidPath(name)
}

// cleanIncludeName validates the name of an #include or #embed and cleans it
// with path.Clean: "./x.h" and "a/../x.h" are accepted. A leading "..", as in
// "../x.h", survives the cleaning; whether it leaves the include root is
// decided against each search directory (includeCandidate).
func cleanIncludeName(name string) (string, bool) {
	if name == "" || strings.ContainsAny(name, "\\\x00") || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") {
		return "", false
	}
	cleaned := path.Clean(name)
	if cleaned == "." || cleaned == ".." {
		return "", false
	}
	return cleaned, true
}

// includeRoot returns the declared include root that holds file: the longest
// of the search paths and of the directory of the main source that is a
// prefix of it, or "." (the whole file system) when none is.
func (o SourceOptions) includeRoot(file string) string {
	best := "."
	for _, list := range [][]string{o.IncludePaths, o.QuoteIncludePaths, o.SystemIncludePaths, {o.BundledIncludePath, path.Dir(o.Name)}} {
		for _, root := range list {
			if root != "" && root != "." && strings.HasPrefix(file, root+"/") && (best == "." || len(root) > len(best)) {
				best = root
			}
		}
	}
	return best
}

// includeCandidate joins a search directory and a cleaned include name. The
// candidate must stay inside root: "../x.h" may climb out of a subdirectory
// of the root but never out of the root itself.
func includeCandidate(dir, root, name string) (candidate string, inside bool) {
	candidate = path.Join(dir, name)
	if !fs.ValidPath(candidate) {
		return candidate, false
	}
	return candidate, root == "." || candidate == root || strings.HasPrefix(candidate, root+"/")
}

func (p *preprocessor) includeName(tokens []PpToken) (string, bool, error) {
	if len(tokens) == 1 && tokens[0].Kind == ppHeader {
		return headerSpelling(tokens[0].Text)
	}
	if len(tokens) == 1 && tokens[0].Kind == ppString && strings.HasPrefix(tokens[0].Text, "\"") {
		return headerSpelling(tokens[0].Text)
	}
	expanded, err := p.expandChunk(nil, tokens)
	if err != nil {
		return "", false, err
	}
	if len(expanded) == 1 && (expanded[0].Kind == ppHeader || expanded[0].Kind == ppString) {
		return headerSpelling(expanded[0].Text)
	}
	if len(expanded) >= 2 && expanded[0].Text == "<" && expanded[len(expanded)-1].Text == ">" {
		var b strings.Builder
		for _, token := range expanded[1 : len(expanded)-1] {
			if token.Text == ">" {
				return "", false, fmt.Errorf("extra tokens after header name")
			}
			if token.Space {
				b.WriteByte(' ')
			}
			b.WriteString(token.SourceSpelling())
		}
		return b.String(), false, nil
	}
	return "", false, fmt.Errorf("expected one header name")
}

func headerSpelling(s string) (string, bool, error) {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1], true, nil
	}
	if len(s) >= 2 && s[0] == '<' && s[len(s)-1] == '>' {
		return s[1 : len(s)-1], false, nil
	}
	return "", false, fmt.Errorf("expected one header name")
}
