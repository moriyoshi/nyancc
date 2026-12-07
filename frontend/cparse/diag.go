package cparse

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Severity of a diagnostic.
type Severity uint8

const (
	// Error means the unit is not valid C (or not supported); the parse
	// stopped there.
	Error Severity = iota
	// Warning is advisory; the policy of the Config may have promoted it to
	// an Error.
	Warning
)

func (s Severity) String() string {
	if s == Warning {
		return "warning"
	}
	return "error"
}

// Position is a place in a source file. Line and Col are 1-based; Col counts
// bytes. File is the name the include lookup used: the name given to Parse
// for the main source, "include0/x.h" style virtual paths for files found
// under Config.Include (see Config). The zero Position means unknown.
type Position struct {
	File string
	Line int
	Col  int
}

// IsValid reports a known position.
func (p Position) IsValid() bool { return p.Line > 0 }

func (p Position) String() string {
	switch {
	case p.File != "" && p.Line > 0:
		return fmt.Sprintf("%s:%d:%d", p.File, p.Line, p.Col)
	case p.Line > 0:
		return fmt.Sprintf("%d:%d", p.Line, p.Col)
	}
	return p.File
}

// Note is a secondary message of a diagnostic: where a macro was expanded,
// which file included the one with the error.
type Note struct {
	Message string
	Pos     Position
}

// Diagnostic is one message of the front end.
type Diagnostic struct {
	Severity Severity
	// Code is the stable class of the message (see Codes).
	Code string
	// Option is the -W name of a warning ("deprecated-declarations"), "" for
	// errors and for warnings without a name.
	Option  string
	Message string
	Pos     Position
	Notes   []Note
}

// String formats the diagnostic like a compiler: "file:3:5: error: message
// [E0301]" followed by one indented line per note.
func (d Diagnostic) String() string {
	var b strings.Builder
	if p := d.Pos.String(); p != "" {
		b.WriteString(p)
		b.WriteString(": ")
	}
	b.WriteString(d.Severity.String())
	b.WriteString(": ")
	b.WriteString(d.Message)
	b.WriteString(" [")
	b.WriteString(d.Code)
	b.WriteString("]")
	for _, n := range d.Notes {
		b.WriteString("\n\tnote: ")
		b.WriteString(n.Message)
		if n.Pos.IsValid() {
			b.WriteString(" at " + n.Pos.String())
		}
	}
	return b.String()
}

// Error makes a diagnostic usable as an error value.
func (d Diagnostic) Error() string { return d.String() }

var (
	positionRE = regexp.MustCompile(`^(.*?):(\d+):(\d+): (?s:(.*))$`)
	noteRE     = regexp.MustCompile(`^in expansion of macro "(.*)" at (.*?):(\d+):(\d+)$`)
	noteBareRE = regexp.MustCompile(`^in expansion of macro "(.*)"$`)
	includedRE = regexp.MustCompile(`^in included file "(.*?)": (?s:(.*))$`)
	prefixTrim = "integer function: "
)

// splitPosition splits "file:L:C: rest".
func splitPosition(s string) (Position, string, bool) {
	m := positionRE.FindStringSubmatch(s)
	if m == nil {
		return Position{}, s, false
	}
	line, _ := strconv.Atoi(m[2])
	col, _ := strconv.Atoi(m[3])
	return Position{File: m[1], Line: line, Col: col}, m[4], true
}

// parseMessage turns the text of an internal error or warning into a
// Diagnostic body: position, message and notes. name maps a virtual file name
// to the public one.
func parseMessage(text string, name func(string) string) (pos Position, message string, notes []Note) {
	var ok bool
	pos, message, ok = splitPosition(text)
	if !ok {
		message = text
	}
	for {
		m := includedRE.FindStringSubmatch(message)
		if m == nil {
			break
		}
		// "in included file X: inner": the inner position is the real one;
		// the outer one becomes a note.
		notes = append(notes, Note{Message: "in file included from " + strconv.Quote(m[1]), Pos: Position{File: name(pos.File), Line: pos.Line, Col: pos.Col}})
		inner, rest, ok := splitPosition(m[2])
		if !ok {
			message = m[2]
			break
		}
		pos, message = inner, rest
	}
	lines := strings.Split(message, "\n")
	message = lines[0]
	for _, l := range lines[1:] {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if m := noteRE.FindStringSubmatch(l); m != nil {
			line, _ := strconv.Atoi(m[3])
			col, _ := strconv.Atoi(m[4])
			notes = append(notes, Note{Message: "in expansion of macro " + m[1], Pos: Position{File: name(m[2]), Line: line, Col: col}})
		} else if m := noteBareRE.FindStringSubmatch(l); m != nil {
			notes = append(notes, Note{Message: "in expansion of macro " + m[1]})
		} else {
			notes = append(notes, Note{Message: l})
		}
	}
	message = strings.TrimPrefix(message, prefixTrim)
	pos.File = name(pos.File)
	return pos, message, notes
}
