package cparse

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"runtime/debug"
	"strings"

	"github.com/nyanjit/nyancc/frontend/ctypes"
	"github.com/nyanjit/nyancc/headers"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// virtualFS gives each search root a distinct first path component, so that
// nested quoted includes stay relative to the root a header was found in.
type virtualFS map[string]fs.FS

func (v virtualFS) resolve(op, name string) (fs.FS, string, error) {
	if !fs.ValidPath(name) {
		return nil, "", &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	root, rest, ok := strings.Cut(name, "/")
	if !ok {
		return nil, "", &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
	}
	if f, ok := v[root]; ok {
		return f, rest, nil
	}
	return nil, "", &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
}

func (v virtualFS) Open(name string) (fs.File, error) {
	f, rest, err := v.resolve("open", name)
	if err != nil {
		return nil, err
	}
	return f.Open(rest)
}

// Stat lets the preprocessor look at a file without opening it (opening a
// FIFO would block).
func (v virtualFS) Stat(name string) (fs.FileInfo, error) {
	f, rest, err := v.resolve("stat", name)
	if err != nil {
		return nil, err
	}
	return fs.Stat(f, rest)
}

// testHook, set by tests, runs at the start of Parse inside the recover guard.
var testHook func()

// session is the state of one Parse or Preprocess call.
type session struct {
	cfg     Config
	target  frontend.Target
	opts    frontend.SourceOptions
	name    string // the public name of the main source
	base    string
	diags   []Diagnostic
	dropped int
	errors  int
}

func (cfg *Config) newSession(ctx context.Context, name string) *session {
	s := &session{cfg: *cfg, name: name}
	s.target = cfg.Target.Internal()
	s.base = path.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "" || s.base == "." || s.base == "/" {
		s.name, s.base = "input.c", "input.c"
	}
	roots := virtualFS{}
	var o frontend.SourceOptions
	o.Name = "source/" + s.base
	if cfg.SourceDir != nil {
		roots["source"] = cfg.SourceDir
	}
	var quote, paths, system []string
	add := func(prefix string, list []fs.FS, into *[]string, isSystem bool) {
		for i, f := range list {
			key := fmt.Sprintf("%s%d", prefix, i)
			roots[key] = f
			*into = append(*into, key)
			if isSystem {
				system = append(system, key)
			}
		}
	}
	add("quote", cfg.Quote, &quote, false)
	add("include", cfg.Include, &paths, false)
	add("system", cfg.System, &paths, true)
	if !cfg.NoStandardHeaders {
		roots["standard"] = headers.Files
		paths = append(paths, "standard")
		system = append(system, "standard")
		o.BundledIncludePath = "standard"
	}
	add("after", cfg.After, &paths, true)
	o.IncludeFS = roots
	o.IncludePaths = paths
	o.QuoteIncludePaths = quote
	o.SystemIncludePaths = system
	for _, f := range cfg.ForcedIncludes {
		if cfg.SourceDir != nil {
			if _, err := fs.Stat(cfg.SourceDir, f); err == nil {
				f = "source/" + f
			}
		}
		o.ForcedIncludes = append(o.ForcedIncludes, f)
	}
	o.GNU = cfg.Standard == GNU23
	o.Hosted = !cfg.Freestanding
	for _, m := range cfg.Macros {
		o.Macros = append(o.Macros, frontend.MacroOption{Undefine: m.Undefine, Text: m.Text})
	}
	o.NoPlatformMacros = cfg.NoPlatformMacros
	o.UContextNoSigmask = cfg.Features.UContextNoSigmask
	o.UnwindLongjmp = cfg.Features.UnwindLongjmp
	o.BluntReturnsTwiceMemory = cfg.Features.BluntSetjmpMemory
	o.Time = cfg.Time
	o.MaxIncludeDepth = cfg.Limits.MaxIncludeDepth
	o.MaxSourceBytes = cfg.Limits.sourceBytes()
	o.MaxTokens = cfg.Limits.tokens()
	o.MaxMacroExpansion = cfg.Limits.MaxMacroExpansion
	o.Context = ctx
	o.Warning = s.warning
	s.opts = o
	return s
}

// publicName maps a virtual file name to the name Positions carry.
func (s *session) publicName(virtual string) string {
	switch {
	case virtual == "source/"+s.base:
		return s.name
	case strings.HasPrefix(virtual, "source/"):
		return strings.TrimPrefix(virtual, "source/")
	}
	return virtual
}

func (s *session) add(d Diagnostic) {
	if d.Severity == Error {
		s.errors++
	}
	if len(s.diags) >= s.cfg.Limits.diagnostics() {
		s.dropped++
		return
	}
	s.diags = append(s.diags, d)
	if s.cfg.Warn != nil {
		s.cfg.Warn(d)
	}
}

// warning receives the formatted warnings of the preprocessor and the parser.
func (s *session) warning(message string) {
	option := frontendClassify(message)
	report, asError := s.cfg.Warnings.Decide(option)
	if !report {
		return
	}
	pos, text, notes := parseMessage(message, s.publicName)
	text = strings.TrimPrefix(text, "warning: ")
	d := Diagnostic{Severity: Warning, Code: WarningCodeOf(text), Message: text, Pos: pos, Notes: notes}
	if option != warnOther {
		d.Option = option
	}
	if asError {
		d.Severity = Error
	}
	s.add(d)
}

func frontendClassify(message string) string { return ClassifyWarning(message) }

// fail records the error that ended the work.
func (s *session) fail(err error) {
	pos, text, notes := parseMessage(err.Error(), s.publicName)
	s.add(Diagnostic{Severity: Error, Code: CodeOf(text), Message: text, Pos: pos, Notes: notes})
}

// canceled returns the context error when err is a cancellation.
func canceled(err error) error {
	var c *frontend.CanceledError
	if errors.As(err, &c) {
		return c.Err
	}
	return nil
}

// internalError makes the diagnostic of a panic inside the front end: the
// panic value and the innermost frames of its stack.
func (s *session) internalError(r any) {
	stack := strings.Split(string(debug.Stack()), "\n")
	var frames []string
	for i := 0; i+1 < len(stack) && len(frames) < 8; i++ {
		line := strings.TrimSpace(stack[i])
		if strings.HasPrefix(line, "nyancc/") && !strings.Contains(line, "cparse.(*session).internalError") && !strings.Contains(line, "cparse.guard") {
			frames = append(frames, line)
		}
	}
	d := Diagnostic{Severity: Error, Code: CodeInternalError, Message: fmt.Sprintf("internal error in the front end: %v", r)}
	for _, f := range frames {
		d.Notes = append(d.Notes, Note{Message: f})
	}
	s.add(d)
}

// guard runs f, turning a panic into an internal-error diagnostic.
func (s *session) guard(f func()) (panicked bool) {
	defer func() {
		if r := recover(); r != nil {
			s.internalError(r)
			panicked = true
		}
	}()
	f()
	return false
}

// Parse preprocesses and parses one C source and returns what it declares.
//
// The error is non-nil only for a configuration that cannot be honoured
// (Config.Validate) and for the cancellation of ctx (the error wraps
// ctx.Err()); everything wrong with the source, including a read error of an
// include file, an exceeded limit and a bug of the front end, is a Diagnostic
// of the returned Unit, which is never nil without an error. The parser stops
// at the first syntax or constraint error: the Unit then has Complete false
// and holds the declarations before it.
//
// Parse is safe to call from many goroutines at once, with any mix of
// targets and configurations; a Config is not modified.
func Parse(ctx context.Context, name string, src []byte, cfg Config) (*Unit, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s := cfg.newSession(ctx, name)
	u := &Unit{Name: s.name, Target: cfg.Target}
	if !u.Target.IsValid() {
		u.Target = ctypes.Host()
	}
	var cancel error
	s.guard(func() {
		if testHook != nil {
			testHook()
		}
		cancel = s.parse(ctx, string(src), u)
	})
	if cancel != nil {
		return nil, cancel
	}
	u.Diagnostics, u.DroppedDiagnostics = s.diags, s.dropped
	u.finish(s)
	return u, nil
}

func (s *session) parse(ctx context.Context, src string, u *Unit) (cancel error) {
	if int64(len(src)) > s.opts.MaxSourceBytes {
		s.add(Diagnostic{Severity: Error, Code: "E0902", Message: fmt.Sprintf("source is larger than %d bytes", s.opts.MaxSourceBytes)})
		return nil
	}
	tokens, files, err := frontend.PreprocessSourceMap(src, s.opts, s.target)
	if err != nil {
		if c := canceled(err); c != nil {
			return c
		}
		s.fail(err)
		return nil
	}
	u.tokens, u.files = tokens, files
	unit, err := frontend.ParseIntTranslationUnitOptions(tokens, s.target, frontend.ParseOptions{
		Hosted: s.opts.Hosted, GNU: s.opts.GNU, Warn: s.warning, Context: ctx})
	if err != nil {
		if c := canceled(err); c != nil {
			return c
		}
		s.fail(err)
	}
	u.internal = unit
	u.build(s)
	return nil
}

// Preprocessed is the result of Preprocess.
type Preprocessed struct {
	Name        string
	Diagnostics []Diagnostic
	// DroppedDiagnostics counts diagnostics beyond Limits.MaxDiagnostics.
	DroppedDiagnostics int
	tokens             []frontend.PpToken
	macros             []MacroDef
	name               func(string) string
}

// Preprocess runs the preprocessor only: directives, includes and macro
// expansion. It reports errors like Parse does; on an error the token list is
// empty.
func Preprocess(ctx context.Context, name string, src []byte, cfg Config) (*Preprocessed, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s := cfg.newSession(ctx, name)
	p := &Preprocessed{Name: s.name, name: s.publicName}
	var cancel error
	s.guard(func() {
		if int64(len(src)) > s.opts.MaxSourceBytes {
			s.add(Diagnostic{Severity: Error, Code: "E0902", Message: fmt.Sprintf("source is larger than %d bytes", s.opts.MaxSourceBytes)})
			return
		}
		tokens, files, err := frontend.PreprocessSourceMap(string(src), s.opts, s.target)
		if err != nil {
			if c := canceled(err); c != nil {
				cancel = c
				return
			}
			s.fail(err)
			return
		}
		p.tokens, p.macros = tokens, macroDefs(files, s.publicName)
	})
	if cancel != nil {
		return nil, cancel
	}
	p.Diagnostics, p.DroppedDiagnostics = s.diags, s.dropped
	return p, nil
}

// Tokens are the preprocessed tokens in order, without newlines.
func (p *Preprocessed) Tokens() []Token { return convertTokens(p.tokens, p.name) }

// Macros is the macro table at the end of the unit, sorted by name.
func (p *Preprocessed) Macros() []MacroDef { return append([]MacroDef(nil), p.macros...) }
