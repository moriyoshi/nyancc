package frontend

// Template cache for object-like macros (docs/PREPROCESSOR.md).
//
// Expanding a constant such as a 30-level chain of object-like macros costs
// microseconds per use, nearly all of it allocation. A token of an expansion
// carries per-site provenance (pos, the expansion records behind
// ExpansionNote), so the finished tokens cannot be shared between uses; the
// cache keeps a template and stamps it per invocation.

const (
	memoMaxEntries = 4096
	memoMaxTokens  = 1 << 16
	// memoAdmit is the number of sightings of a (macro, hide set) pair after
	// which a template is built. Building costs one extra expansion, which a
	// macro used once never earns back.
	memoAdmit = 2
)

type macroMemo struct {
	entries map[memoKey]memoEntry
	gen     uint32              // Bumped when a #define or #undef changes a name a probe looked up; older entries are stale.
	deps    map[string]struct{} // Names the live entries depend on.
	tokens  int                 // Template tokens held.
	admit   uint8
}

// memoKey names an expansion: the macro and the hide set of the invocation's
// name token, by identity (equal sets built twice are distinct keys, which
// costs a hit and never correctness).
type memoKey struct {
	name   string
	hidden hideSet
}

type memoEntry struct {
	gen  uint32
	seen uint8
	dead bool // Not cacheable; remembered so the probe is not repeated.
	tpl  *macroTemplate
}

type memoShape struct {
	macro    string
	callSite bool   // call is the invocation's name token (the top-level record).
	call     srcLoc // Otherwise the fixed location of a replacement token.
	parent   int    // Index of the parent shape; -1 means the invocation's own Exp.
}

type memoToken struct {
	expansionToken // Pos and Exp are filled in by replay.
	shape          int
}

// macroTemplate is the fully rescanned expansion of an object-like macro,
// computed for an invocation token with no position, no expansion record and
// no leading space.
type macroTemplate struct {
	tokens   []memoToken
	shapes   []memoShape
	endSpace bool // Whitespace owed to the token after the invocation.
	copied   int  // What expansionWork.copied grew by.
	peak     int  // Largest len(output)+len(stack) of the rescan, see expandLoop.
}

// memoCrossCheck, when a test sets it, replaces PreprocessSourceMap so that
// the whole test suite can run every source with and without the cache.
var memoCrossCheck func(source string, options SourceOptions, target Target) ([]PpToken, *sourceMap, error)

func newMacroMemo() *macroMemo {
	return &macroMemo{entries: make(map[memoKey]memoEntry), deps: make(map[string]struct{}), admit: memoAdmit}
}

// invalidate is called whenever the macro name is defined or undefined. A
// template is only stale when a probe looked the name up, so defining a macro
// that no expansion has met (the usual case in a header) keeps the cache.
func (m *macroMemo) invalidate(name string) {
	if m == nil {
		return
	}
	if _, ok := m.deps[name]; ok {
		m.gen++
		clear(m.deps)
	}
}

// lookup returns the template for an invocation of the object-like macro def,
// or nil when the normal expansion must be used.
func (m *macroMemo) lookup(macros macroTable, def macroDefinition, name expansionToken) *macroTemplate {
	key := memoKey{name.Text, name.hidden}
	e, ok := m.entries[key]
	if ok && e.gen == m.gen {
		if e.dead || e.tpl != nil {
			return e.tpl
		}
	} else {
		if len(m.entries) >= memoMaxEntries {
			m.reset()
		}
		e = memoEntry{gen: m.gen}
	}
	e.seen++
	if e.seen < m.admit {
		m.entries[key] = e
		return nil
	}
	e.tpl = m.build(macros, name)
	e.dead = e.tpl == nil
	if e.tpl != nil {
		m.tokens += len(e.tpl.tokens)
		if m.tokens > memoMaxTokens {
			m.reset()
			return e.tpl // Its dependencies were dropped with the entries.
		}
	}
	m.entries[key] = e
	return e.tpl
}

func (m *macroMemo) reset() {
	clear(m.entries)
	clear(m.deps)
	m.tokens = 0
}

// build expands an invocation of name in isolation and keeps the result when
// it cannot depend on anything but the macro table and the invocation's hide
// set. nil means it can: an error, a use of the position or of the tokens that
// follow (a function-like macro name or _Pragma left at the end, __has_include,
// __LINE__ and __FILE__), or a replacement that never reaches a fixed point
// within the limits.
func (m *macroMemo) build(macros macroTable, name expansionToken) *macroTemplate {
	probe := expansionToken{PpToken: PpToken{Kind: name.Kind, Text: name.Text, loc: name.loc}, hidden: name.hidden}
	work := &expansionWork{limit: maxExpansionWork + expansionWorkPerTok, track: true, deps: make(map[string]struct{})}
	out, endSpace, err := macros.expandTokensIn([]expansionToken{probe}, nil, 0, work)
	for name := range work.deps {
		m.deps[name] = struct{}{}
	}
	if err != nil || work.unsafe {
		return nil
	}
	tpl := &macroTemplate{endSpace: endSpace, copied: work.copied, peak: work.peak, tokens: make([]memoToken, len(out))}
	index := make(map[*Expansion]int)
	var shapeOf func(e *Expansion) int
	shapeOf = func(e *Expansion) int {
		if e == nil {
			return -1
		}
		if i, ok := index[e]; ok {
			return i
		}
		parent := shapeOf(e.parent)
		i := len(tpl.shapes)
		tpl.shapes = append(tpl.shapes, memoShape{macro: e.macro, callSite: e.parent == nil, call: e.call, parent: parent})
		index[e] = i
		return i
	}
	for i, token := range out {
		// A function-like name left over would take its arguments from the
		// tokens after the invocation.
		if token.Kind == ppIdentifier {
			if def, defined := macros[token.Text]; defined && def.function && !token.hidden.has(token.Text) {
				return nil
			}
		}
		if token.Exp == nil || token.Kind == PpNewline || token.Kind == PpEOF {
			return nil
		}
		token.Pos = SourcePosition{}
		shape := shapeOf(token.Exp)
		token.Exp = nil
		tpl.tokens[i] = memoToken{expansionToken: token, shape: shape}
	}
	return tpl
}

// replay appends the expansion for the invocation name to output.
func (t *macroTemplate) replay(output []expansionToken, name expansionToken) []expansionToken {
	var records []Expansion
	if len(t.shapes) != 0 {
		records = make([]Expansion, len(t.shapes))
		for i, s := range t.shapes {
			r := &records[i]
			r.macro, r.call = s.macro, s.call
			if s.callSite {
				r.call = name.loc
			}
			if s.parent < 0 {
				r.parent = name.Exp
			} else {
				r.parent = &records[s.parent]
			}
		}
	}
	first := len(output)
	if cap(output)-first < len(t.tokens) {
		// Double, as append does not for large slices: the output of a
		// chunk with many uses is the largest allocation of a replay.
		grown := make([]expansionToken, first, max(2*cap(output), first+len(t.tokens)))
		copy(grown, output)
		output = grown
	}
	for i := range t.tokens {
		token := t.tokens[i].expansionToken
		token.Pos = name.Pos
		token.Exp = &records[t.tokens[i].shape]
		output = append(output, token)
	}
	if name.Space && first < len(output) {
		output[first].Space = true
	}
	return output
}
