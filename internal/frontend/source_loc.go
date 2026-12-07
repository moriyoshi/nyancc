package frontend

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// srcLoc is the exact physical location of a token's spelling: the file
// (an index into the sourceMap, 0 meaning no file), and the byte range of the
// spelling in that file as it was read, before BOM removal, CRLF
// normalisation and line splicing. It is never changed by #line.
const bomString = "\xef\xbb\xbf"

type srcLoc struct {
	file uint32
	off  uint32
	len  uint32
}

// ppToken.flags bits. A synthesized token's spelling does not occur literally
// at its loc; loc then names the token it was derived from.
const (
	locSynthesized uint8 = 1 << iota
	locPasted            // Spelling formed by ##; loc is the left operand.
	locStringified       // Spelling formed by # (or _Pragma); loc is the # operator.
	locBuiltin           // Value computed by the preprocessor (__LINE__, defined, #embed bytes...).
	// locFormSpace marks a source token in a directive that follows a form feed
	// or vertical tab, which 6.10.1p8 does not allow there.
	locFormSpace
)

func (t *PpToken) synthesize(kind uint8) { t.flags |= locSynthesized | kind }

// synthesized reports that the token's spelling is not literally in the source.
func (t PpToken) synthesized() bool { return t.flags&locSynthesized != 0 }

// Expansion records one macro invocation. All tokens of a replacement list
// share it, so the expansion site is recoverable without per-token storage.
type Expansion struct {
	macro  string
	call   srcLoc     // The invocation's name token.
	parent *Expansion // The expansion the name token came from, if any.
	// files resolves call to a file, line and column in diagnostics. It is
	// filled in when preprocessing finishes.
	files *sourceMap
}

// ExpansionNote describes the macro invocations the token came out of, one
// "in expansion of macro" line per level, innermost first. It is empty for a
// token written in the source.
func (t PpToken) ExpansionNote() string {
	var b strings.Builder
	for e := t.Exp; e != nil; e = e.parent {
		if name, line, column, ok := e.files.Position(e.call); ok {
			fmt.Fprintf(&b, "\n\tin expansion of macro %q at %s:%d:%d", e.macro, name, line, column)
		} else {
			fmt.Fprintf(&b, "\n\tin expansion of macro %q", e.macro)
		}
	}
	return b.String()
}

// tokenErrorf is an error at the token's position that also names the macro
// expansions the token was produced by.
func (p *intParser) tokenErrorf(t PpToken, format string, args ...any) error {
	err := t.Pos.Errorf(format, args...)
	if note := t.ExpansionNote(); note != "" {
		return fmt.Errorf("%s%s", err, note)
	}
	return err
}

// expansionDepth returns the number of nested expansions the token is inside.
func (t PpToken) expansionDepth() int {
	n := 0
	for e := t.Exp; e != nil; e = e.parent {
		n++
	}
	return n
}

type sourceFile struct {
	name       string
	source     string // The physical bytes.
	lineStarts []uint32
}

// sourceMap is the per-preprocessor file table. File ids start at 1.
type sourceMap struct {
	files  []*sourceFile
	macros macroTable // The macros defined when preprocessing ended.
}

func (m *sourceMap) add(name, source string) uint32 {
	m.files = append(m.files, &sourceFile{name: name, source: source})
	return uint32(len(m.files))
}

func (m *sourceMap) file(id uint32) *sourceFile {
	if m == nil || id == 0 || int(id) > len(m.files) {
		return nil
	}
	return m.files[id-1]
}

// Name returns the file name of a file id.
func (m *sourceMap) Name(id uint32) string {
	if f := m.file(id); f != nil {
		return f.name
	}
	return ""
}

// Bytes returns the exact physical bytes of the token's spelling. Line
// splices inside the spelling are still present.
func (m *sourceMap) Bytes(l srcLoc) string {
	f := m.file(l.file)
	if f == nil || uint64(l.off)+uint64(l.len) > uint64(len(f.source)) {
		return ""
	}
	return f.source[l.off : l.off+l.len]
}

func (f *sourceFile) lines() []uint32 {
	if f.lineStarts == nil {
		starts := []uint32{0}
		for i := 0; i < len(f.source); i++ {
			j := strings.IndexByte(f.source[i:], '\n')
			if j < 0 {
				break
			}
			i += j
			starts = append(starts, uint32(i+1))
		}
		f.lineStarts = starts
	}
	return f.lineStarts
}

// Position converts a loc to the physical file name, 1-based line and 1-based
// column counted in code points. ok is false for a loc without a file.
func (m *sourceMap) Position(l srcLoc) (name string, line, column int, ok bool) {
	f := m.file(l.file)
	if f == nil || int(l.off) > len(f.source) {
		return "", 0, 0, false
	}
	starts := f.lines()
	i := sort.Search(len(starts), func(i int) bool { return starts[i] > l.off }) - 1
	begin := int(starts[i])
	if i == 0 && strings.HasPrefix(f.source, bomString) {
		begin = 3
	}
	if begin > int(l.off) {
		begin = int(l.off)
	}
	return f.name, i + 1, utf8.RuneCountInString(f.source[begin:l.off]) + 1, true
}

// logicalText is the source after the translation phases that change bytes:
// BOM removal, CRLF normalisation and line splicing. When none apply, text is
// the original string and the maps are empty.
type logicalText struct {
	text    string
	bom     uint32
	skipAt  []uint32 // Logical offsets before which physical bytes were dropped.
	skipCum []uint32 // Cumulative bytes dropped up to and including that entry.
	splices []uint32 // Logical offsets that begin a new physical line by splicing.
	// synthNL reports that the last byte of text is a newline the file did
	// not have (5.1.1.2 phase 2 wants one; a missing one is accepted). It has
	// an empty loc at the end of the file.
	synthNL bool
	// eofSplice is set when the file ends in a backslash, or a backslash-newline,
	// which splices with nothing after it. It is the backslash's position.
	eofSplice *SourcePosition
}

// physical maps a logical byte offset to its physical offset.
func (t *logicalText) physical(l int) uint32 {
	n := len(t.skipAt)
	if n == 0 {
		return uint32(l) + t.bom
	}
	i := sort.Search(n, func(i int) bool { return int(t.skipAt[i]) > l })
	off := uint32(l) + t.bom
	if i > 0 {
		off += t.skipCum[i-1]
	}
	return off
}

// loc returns the physical loc of logical range [a, b).
func (t *logicalText) loc(file uint32, a, b int) srcLoc {
	if t.synthNL {
		// The synthesized newline occupies no bytes: clamp to the file end.
		last := len(t.text) - 1
		a, b = min(a, last), min(b, last)
	}
	start := t.physical(a)
	end := start
	if b > a {
		end = t.physical(b-1) + 1
	}
	return srcLoc{file: file, off: start, len: end - start}
}

// newLogicalText applies the source-character mapping used by this target.
// It copies nothing unless the source has a CR, a backslash-newline, no final
// newline or an error to report. A non-empty source without a final newline
// gets one (a documented relaxation of 5.1.1.2 phase 2), and a backslash right
// before the end of the file is a splice with nothing after it.
func newLogicalText(source string) (*logicalText, error) {
	t := &logicalText{}
	if strings.HasPrefix(source, bomString) {
		// A leading UTF-8 byte order mark is part of the file encoding, not a
		// source character (J.3.3 (1)).
		source = source[3:]
		t.bom = 3
	}
	if strings.IndexByte(source, 0) < 0 && strings.IndexByte(source, '\r') < 0 &&
		!strings.Contains(source, "\\\n") && utf8.ValidString(source) &&
		(source == "" || source[len(source)-1] == '\n') {
		t.text = source
		return t, nil
	}
	var result strings.Builder
	result.Grow(len(source))
	pos := SourcePosition{Line: 1, column: 1}
	var skipped, total uint32
	flush := func() {
		if skipped != 0 {
			total += skipped
			t.skipAt = append(t.skipAt, uint32(result.Len()))
			t.skipCum = append(t.skipCum, total)
			skipped = 0
		}
	}
	for i := 0; i < len(source); i++ {
		c := source[i]
		if c == '\r' && i+1 < len(source) && source[i+1] == '\n' {
			skipped++
			continue
		}
		if c == 0 || c == '\r' {
			return nil, pos.Errorf("unsupported source character %#x", c)
		}
		if c >= utf8.RuneSelf {
			r, width := utf8.DecodeRuneInString(source[i:])
			if r == utf8.RuneError && width == 1 {
				return nil, pos.Errorf("invalid UTF-8 source character")
			}
			flush()
			result.WriteString(source[i : i+width])
			i += width - 1
			pos.column++
			continue
		}
		if c == '\\' {
			n := 0
			if i+1 < len(source) && source[i+1] == '\n' {
				n = 2
			} else if i+2 < len(source) && source[i+1] == '\r' && source[i+2] == '\n' {
				n = 3
			}
			if n != 0 {
				if i+n == len(source) {
					at := pos
					t.eofSplice = &at
				}
				i += n - 1
				skipped += uint32(n)
				t.splices = append(t.splices, uint32(result.Len()))
				pos.Line++
				pos.column = 1
				continue
			}
			if i+1 == len(source) {
				// A backslash that ends a file without a newline.
				at := pos
				t.eofSplice = &at
				skipped++
				continue
			}
		}
		flush()
		result.WriteByte(c)
		if c == '\n' {
			pos.Line++
			pos.column = 1
		} else {
			pos.column++
		}
	}
	if source != "" && (result.Len() == 0 || result.String()[result.Len()-1] != '\n') {
		flush()
		result.WriteByte('\n')
		t.synthNL = true
	} else {
		flush()
	}
	t.text = result.String()
	return t, nil
}

// posTracker computes presumed-free line and column (before any #line) for
// increasing logical offsets without storing anything per byte.
type posTracker struct {
	t         *logicalText
	off       int
	line, col int
	si        int
}

func newPosTracker(t *logicalText) *posTracker {
	return &posTracker{t: t, line: 1, col: 1}
}

func (p *posTracker) at(off int) SourcePosition {
	if off < p.off {
		*p = posTracker{t: p.t, line: 1, col: 1}
	}
	s := p.t.text
	for {
		boundary, nl := off, strings.IndexByte(s[p.off:off], '\n')
		if nl >= 0 {
			boundary = p.off + nl
		}
		if p.si < len(p.t.splices) && int(p.t.splices[p.si]) <= boundary {
			b := int(p.t.splices[p.si])
			p.col += utf8.RuneCountInString(s[p.off:b])
			p.off = b
			p.line++
			p.col = 1
			p.si++
			continue
		}
		p.col += utf8.RuneCountInString(s[p.off:boundary])
		p.off = boundary
		if nl < 0 {
			break
		}
		p.off++
		p.line++
		p.col = 1
	}
	return SourcePosition{Line: p.line, column: p.col}
}

func (l srcLoc) String() string { return fmt.Sprintf("file%d[%d+%d]", l.file, l.off, l.len) }

// MacroInfo describes a macro defined at the end of preprocessing.
type MacroInfo struct {
	Name     string
	Function bool
	Variadic bool
	Params   []string
	// Body is the replacement list, tokens joined by single spaces where the
	// source had white space.
	Body string
	// Pos is the #define's macro name (zero when Predefined).
	Pos        SourcePosition
	Predefined bool
}

// Macros returns the macro table as it was when preprocessing ended, sorted by
// name.
func (m *sourceMap) Macros() []MacroInfo {
	if m == nil {
		return nil
	}
	out := make([]MacroInfo, 0, len(m.macros))
	for name, def := range m.macros {
		var b strings.Builder
		for i, tok := range def.replacement {
			if i > 0 && tok.Space {
				b.WriteByte(' ')
			}
			b.WriteString(tok.SourceSpelling())
		}
		params := def.params
		if def.paramSpellings != nil {
			params = def.paramSpellings
		}
		out = append(out, MacroInfo{Name: name, Function: def.function, Variadic: def.variadic, Params: append([]string(nil), params...),
			Body: b.String(), Pos: def.pos, Predefined: def.pos == (SourcePosition{})})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Column is the 1-based column of the position.
func (p SourcePosition) Column() int { return p.column }

// ExpansionFrame is one macro invocation a token came out of.
type ExpansionFrame struct {
	Macro  string
	File   string
	Line   int
	Column int
}

// ExpansionChain returns the invocations the token came out of, innermost
// first; it is empty for a token written in the source.
func (t PpToken) ExpansionChain() []ExpansionFrame {
	var out []ExpansionFrame
	for e := t.Exp; e != nil; e = e.parent {
		f := ExpansionFrame{Macro: e.macro}
		if name, line, column, ok := e.files.Position(e.call); ok {
			f.File, f.Line, f.Column = name, line, column
		}
		out = append(out, f)
	}
	return out
}
