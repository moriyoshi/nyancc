package nyancc

import "github.com/nyanjit/nyancc/internal/frontend"

// statementsContainReturn reports whether any statement under stmts is a
// return statement. A function body that neither falls off its end nor
// contains a return (for example "for (;;);") still needs one unreachable
// return so the generated program is well formed.
func statementsContainReturn(stmts []*frontend.IntStatement) bool {
	for _, stmt := range stmts {
		if stmt == nil {
			continue
		}
		if stmt.Op == "return" ||
			statementsContainReturn(stmt.Statements) ||
			statementsContainReturn(frontend.StatementExpressionBodies(stmt)) ||
			statementsContainReturn([]*frontend.IntStatement{stmt.ThenBranch, stmt.ElseBranch}) {
			return true
		}
	}
	return false
}
