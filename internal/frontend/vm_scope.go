package frontend

import "fmt"

// vmIdentifier identifies one declaration whose scope imposes constraints on
// jumps. The ID distinguishes shadowed identifiers with the same spelling.
type vmIdentifier struct {
	id   int
	name string
}

// A declaration whose scope a jump may not enter is either variably modified
// (the name is stored as is) or an object with a clean-up or a defer
// statement, which must not run without its declaration having been reached.
// The scope snapshots map an id to the name, with a marker prefix for the
// second kind.
const (
	scopeMarkCleanup = "\x01"
	scopeMarkDefer   = "\x02"
)

// registerVMIdentifier is called at the point where a block-scope ordinary
// identifier is declared, including typedef names.
func (p *intParser) registerVMIdentifier(name string, typ CType) {
	if !typ.isVariablyModified() {
		return
	}
	p.registerScopeEntry(name)
}

// registerCleanupObject records an object with a clean-up attribute.
func (p *intParser) registerCleanupObject(name string) {
	p.registerScopeEntry(scopeMarkCleanup + name)
}

// registerDeferScope records a defer statement. Its name is the line it is on.
func (p *intParser) registerDeferScope(pos SourcePosition) {
	p.registerScopeEntry(fmt.Sprintf("%s%d", scopeMarkDefer, pos.Line))
}

func (p *intParser) registerScopeEntry(name string) {
	p.vmNextID++
	p.vmIdentifiers = append(p.vmIdentifiers, vmIdentifier{id: p.vmNextID, name: name})
}

func (p *intParser) vmScopeSnapshot() map[int]string {
	result := make(map[int]string, len(p.vmIdentifiers))
	for _, id := range p.vmIdentifiers {
		result[id.id] = id.name
	}
	return result
}

// vmScopeEntered reports the first (lowest id) identifier present at the
// target but not at the jump.
func vmScopeEntered(from, to map[int]string) (string, bool) {
	found, best := "", 0
	for id, name := range to {
		if _, ok := from[id]; !ok && (best == 0 || id < best) {
			found, best = name, id
		}
	}
	return found, best != 0
}

// describeScopeEntered completes "goto enters ..." and "case label enters ...".
func describeScopeEntered(name string) string {
	switch {
	case len(name) > 0 && name[0] == scopeMarkCleanup[0]:
		return fmt.Sprintf("scope of object %q with a cleanup attribute", name[1:])
	case len(name) > 0 && name[0] == scopeMarkStmtExpr[0]:
		return "a statement expression"
	case len(name) > 0 && name[0] == scopeMarkDefer[0]:
		return fmt.Sprintf("scope of the defer statement on line %s", name[1:])
	}
	return fmt.Sprintf("scope of variably modified identifier %q", name)
}
