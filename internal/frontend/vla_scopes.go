package frontend

// VlaCleanupPlan records the scope actions that run at each control-flow edge:
// releasing an automatic VLA, calling a cleanup function, running a deferred
// statement. Entries are ordered from newest to oldest, which is the order in
// which they run.
//
// An entry that is not negative is the index of a VLA local whose storage is
// released. A negative entry -1-k stands for cleanups[k], a statement with op
// "cleanup" (call fn(&object)) or "defer" (lower the deferred statement
// inline). A function that has neither still gets an empty plan.
type VlaCleanupPlan struct {
	Before   map[*IntStatement][]int
	After    map[*IntStatement][]int
	AtEnd    []int
	cleanups []*IntStatement
	// States for functions that register an unwind record: every action has
	// a node number (1-based, in order of declaration) and the node of the
	// action active just outside it (0 for none). The record's state word
	// holds the node of the innermost active action; running an action sets
	// it to the action's parent first. ids maps a cleanup or defer statement
	// to its action id.
	Node   map[int]int
	Parent []int
	Ids    map[*IntStatement]int
}

func (plan VlaCleanupPlan) Action(id int) *IntStatement { return plan.cleanups[-1-id] }

type vlaJump struct {
	stmt   *IntStatement
	active []int
}

// PlanVLACleanups tracks lexical scope at each declaration and label. Goto
// targets are resolved after the walk, including jumps to earlier labels in
// the same block that leave the scope of a later declaration.
func PlanVLACleanups(statements []*IntStatement) VlaCleanupPlan {
	plan := VlaCleanupPlan{Before: make(map[*IntStatement][]int), After: make(map[*IntStatement][]int), Node: make(map[int]int), Ids: make(map[*IntStatement]int)}
	// declare adds an action to the active list and numbers its state node.
	declare := func(active []int, id int) []int {
		parent := 0
		if len(active) != 0 {
			parent = plan.Node[active[len(active)-1]]
		}
		plan.Parent = append(plan.Parent, parent)
		plan.Node[id] = len(plan.Parent)
		return append(append([]int(nil), active...), id)
	}
	labels := make(map[string][]int)
	var jumps []vlaJump
	var breakTargets, continueTargets [][]int

	copyActive := func(active []int) []int { return append([]int(nil), active...) }
	leaving := func(active, target []int) []int {
		retained := make(map[int]bool, len(target))
		for _, local := range target {
			retained[local] = true
		}
		var result []int
		for i := len(active) - 1; i >= 0; i-- {
			if !retained[active[i]] {
				result = append(result, active[i])
			}
		}
		return result
	}
	var walk func(*IntStatement, []int) []int
	var sequence func([]*IntStatement, []int) []int
	sequence = func(statements []*IntStatement, active []int) []int {
		for _, stmt := range statements {
			active = walk(stmt, active)
		}
		return active
	}
	walk = func(stmt *IntStatement, active []int) []int {
		if stmt == nil {
			return active
		}
		// Statement expressions in the statement's own expressions run
		// before its own declarations and jumps take effect; a for statement
		// evaluates its condition inside the scope of its init clause.
		if stmt.Op != "for" {
			for _, body := range StatementExpressionBodies(stmt) {
				walk(body, active)
			}
		}
		switch stmt.Op {
		case "decl":
			if stmt.Typ.IsVLA() || stmt.AllocaList {
				return declare(active, stmt.Local)
			}
		case "cleanup":
			plan.cleanups = append(plan.cleanups, stmt)
			plan.Ids[stmt] = -len(plan.cleanups)
			return declare(active, -len(plan.cleanups))
		case "defer":
			plan.cleanups = append(plan.cleanups, stmt)
			id := -len(plan.cleanups)
			// The deferred statement is lowered at every exit edge; its own
			// scopes are planned relative to the point of the defer.
			plan.Ids[stmt] = id
			walk(stmt.ThenBranch, active)
			return declare(active, id)
		case "label":
			labels[stmt.Label] = copyActive(active)
			return walk(stmt.ThenBranch, active)
		case "case", "default":
			return walk(stmt.ThenBranch, active)
		case "block":
			end := sequence(stmt.Statements, active)
			plan.After[stmt] = leaving(end, active)
		case "for":
			loopActive := sequence(stmt.Statements, active)
			for _, body := range StatementExpressionBodies(stmt) {
				walk(body, loopActive)
			}
			if stmt.ScopeOnly {
				// break and continue pass through to the enclosing targets and
				// leave this for's declarations on their way.
				walk(stmt.ThenBranch, loopActive)
				plan.After[stmt] = leaving(loopActive, active)
				return active
			}
			breakTargets = append(breakTargets, copyActive(loopActive))
			continueTargets = append(continueTargets, copyActive(loopActive))
			walk(stmt.ThenBranch, loopActive)
			breakTargets = breakTargets[:len(breakTargets)-1]
			continueTargets = continueTargets[:len(continueTargets)-1]
			plan.After[stmt] = leaving(loopActive, active)
		case "while", "do":
			breakTargets = append(breakTargets, copyActive(active))
			continueTargets = append(continueTargets, copyActive(active))
			walk(stmt.ThenBranch, active)
			breakTargets = breakTargets[:len(breakTargets)-1]
			continueTargets = continueTargets[:len(continueTargets)-1]
		case "switch":
			breakTargets = append(breakTargets, copyActive(active))
			walk(stmt.ThenBranch, active)
			breakTargets = breakTargets[:len(breakTargets)-1]
		case "if":
			walk(stmt.ThenBranch, active)
			walk(stmt.ElseBranch, active)
		case "return":
			plan.Before[stmt] = leaving(active, nil)
		case "goto":
			jumps = append(jumps, vlaJump{stmt, copyActive(active)})
		case "break":
			if len(breakTargets) != 0 {
				plan.Before[stmt] = leaving(active, breakTargets[len(breakTargets)-1])
			}
		case "continue":
			if len(continueTargets) != 0 {
				plan.Before[stmt] = leaving(active, continueTargets[len(continueTargets)-1])
			}
		}
		return active
	}
	end := sequence(statements, nil)
	plan.AtEnd = leaving(end, nil)
	for _, jump := range jumps {
		plan.Before[jump.stmt] = leaving(jump.active, labels[jump.stmt.Label])
	}
	return plan
}
