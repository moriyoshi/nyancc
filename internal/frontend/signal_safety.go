package frontend

import (
	"fmt"
)

func PosString(p SourcePosition) string {
	if p.Name != "" {
		return fmt.Sprintf("%s:%d:%d", p.Name, p.Line, p.column)
	}
	return fmt.Sprintf("%d:%d", p.Line, p.column)
}
