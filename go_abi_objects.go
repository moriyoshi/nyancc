package nyancc

// Automatic objects in go_abi bodies (docs/STUDY-go-abi.md section 5, nyanjit
// R1). A go_abi frame lives on the goroutine stack, which the runtime moves, so
// nyanjit lets the address of a stack object feed loads, stores, arithmetic and
// pointer-width C call arguments, but never be live across a call, held in a
// variable, stored, returned or given to a Go function. A C callee gets a copy
// of the frame's areas for the duration of the call, so it must not keep the
// address (documented).
//
// What this file does is the nyancc half: it orders evaluation so that no address
// is formed before a call that the same expression still has to make. C leaves
// the order of operands and call arguments unspecified, so an operand that only
// needs a stack address is evaluated after the operands that call.

import (
	"fmt"

	"github.com/moriyoshi/nyanjit"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// mayCall reports whether evaluating expr can call a function: a call, an
// operation that the lowering turns into a runtime helper (long double,
// complex, atomic and thread-local access, floating-point environment rounding).
func (l *intLowerer) mayCall(expr *frontend.IntExpression) bool {
	if expr == nil {
		return false
	}
	found := false
	frontend.WalkExpression(expr, func(e *frontend.IntExpression) {
		switch {
		case found:
		case e.Op == "call", e.Op == "atomic_builtin", e.Op == "checked_integer" && e.Typ.IsMemoryValue():
			found = true
		case e.Typ.IsLongDouble(), e.Typ.IsComplex(), e.Typ.AtomicUsesRuntime(), e.Op == "va_start", e.Op == "va_arg", e.Op == "va_copy":
			found = true
		case e.Op == "object" && e.Object != nil && e.Object.ThreadLocal:
			found = true
		case e.Typ.IsFloating() && l.usesFloatingEnvironment():
			found = true
		case e.Op == "compound_literal" && l.mayCallInitializer(e):
			found = true
		}
	})
	return found
}

func (l *intLowerer) mayCallInitializer(e *frontend.IntExpression) bool {
	for _, elem := range e.CompoundInit {
		if l.mayCall(elem.Expr) {
			return true
		}
	}
	return false
}

// mentionsStack reports whether expr names an automatic object whose storage is
// a stack area (so that its address is a stack-derived value).
func (l *intLowerer) mentionsStack(expr *frontend.IntExpression) bool {
	found := false
	frontend.WalkExpression(expr, func(e *frontend.IntExpression) {
		switch e.Op {
		case "local":
			if slot := l.locals[e.Local]; slot.memory && slot.vlaAlign == 0 {
				found = true
			}
		case "parameter":
			if slot := l.params[e.Parameter]; slot.memory {
				found = true
			}
		case "compound_literal", "volatile_record":
			found = true
		}
	})
	return found
}

// addressLate: in a go_abi body, an expression that forms a stack address but
// makes no call can be evaluated after the sibling operands that do.
func (l *intLowerer) addressLate(expr *frontend.IntExpression) bool {
	return l.goABI && !l.mayCall(expr) && l.mentionsStack(expr)
}

// evaluationOrder returns the order in which to evaluate the arguments of a
// call: those that call first, in written order, then the address-forming ones.
// Outside go_abi bodies it is the written order.
func (l *intLowerer) evaluationOrder(args []*frontend.IntExpression) []int {
	order := make([]int, 0, len(args))
	if !l.goABI {
		for i := range args {
			order = append(order, i)
		}
		return order
	}
	var late []int
	anyCall := false
	for _, arg := range args {
		anyCall = anyCall || l.mayCall(arg)
	}
	for i, arg := range args {
		if anyCall && l.addressLate(arg) {
			late = append(late, i)
		} else {
			order = append(order, i)
		}
	}
	return append(order, late...)
}

// operands evaluates the two operands of a binary operation, the one that only
// forms a stack address last when the other calls.
func (l *intLowerer) operands(left, right *frontend.IntExpression) (lv, rv nyanjit.Value, err error) {
	if l.addressLate(left) && l.mayCall(right) {
		rv, err = l.expression(right)
		if err != nil {
			return lv, rv, err
		}
		lv, err = l.expression(left)
		return lv, rv, err
	}
	lv, err = l.expression(left)
	if err != nil {
		return lv, rv, err
	}
	rv, err = l.expression(right)
	return lv, rv, err
}

// How the value of an expression is consumed, for the escape pass.
type stackUse int

const (
	useBenign   stackUse = iota // compared, subtracted, discarded, or the address of a load or store
	useCArg                     // an argument of a C call: valid for the duration of that call
	useStored                   // assigned, initialised, stored into memory
	useReturned                 // returned
	useGoCall                   // passed to a go_abi function or a Go call-out
)

// checkStackEscapes refuses a go_abi body in which the address of a frame
// object would be held in a variable, stored, returned or given to Go code: the
// goroutine stack may move while such an address is alive, and nyanjit refuses
// it too, but with a message about IR values. The rule is syntactic, so it
// names the object and the construct. Anything it lets through that nyanjit
// still refuses (an address live across a call by a path this pass does not
// follow) is reported with nyanjit's reason.
func (l *intLowerer) checkStackEscapes(fn *frontend.IntFunction) error {
	var failure error
	var stmt *frontend.IntStatement
	fail := func(e *frontend.IntExpression, use stackUse, object string) {
		if failure != nil {
			return
		}
		pos, note := frontend.GoABIPosition(stmt, e)
		var what string
		switch use {
		case useStored:
			what = "is stored in a variable or in memory"
		case useReturned:
			what = "is returned"
		default:
			what = "is passed to a Go function"
		}
		failure = frontend.GoABIErrorf(pos, note, fn, "the address of %s %s: the Go stack can move, so a Go-ABI function may use the address of its own objects only to read or write them and as an argument of a C call, within one expression (and the C function must not keep it); keep the data in C memory (calloc, a static object, __nyancc_alloca, a C function's own storage) or pass the object's value; the element pointers of <nyancc/go.h> operations must point to such memory", object, what)
	}
	var expr func(e *frontend.IntExpression, use stackUse)
	expr = func(e *frontend.IntExpression, use stackUse) {
		if e == nil || failure != nil {
			return
		}
		for _, bound := range e.Bounds {
			expr(bound.Expr, useBenign)
		}
		switch e.Op {
		case "addr", "decay":
			if object, ok := l.stackRoot(e.Left, fn); ok && use != useBenign && use != useCArg {
				fail(e, use, object)
			} else if ok && use == useCArg && l.overAligned(e.Left, fn) && failure == nil {
				pos, note := frontend.GoABIPosition(stmt, e)
				failure = frontend.GoABIErrorf(pos, note, fn, "the address of %s is passed to a C function, but the object is aligned to more than 16 bytes: the callee works on a copy of the frame that is aligned to 16, so it would not see the alignment; allocate it with aligned_alloc or posix_memalign", object)
			}
			expr(e.Left, useBenign)
		case "compound_literal":
			// A record compound literal used as a value is copied; an array one
			// reaches here only through decay or addr, which are checked above.
			for _, elem := range e.CompoundInit {
				expr(elem.Expr, useStored)
			}
		case "deref":
			expr(e.Left, useBenign)
		case "member":
			expr(e.Left, useBenign)
		case "cast", "ptradd", "ptrsub", "+", "-", "~":
			expr(e.Left, use)
			if e.Op == "ptradd" || e.Op == "ptrsub" {
				expr(e.Right, useBenign)
			} else {
				expr(e.Right, use)
			}
		case "&":
			// An address ANDed with a constant below 16 is a plain integer
			// (alignment tests), which nyanjit allows to flow anywhere.
			if (e.Right != nil && e.Right.Op == "literal" && e.Right.Literal < 16) || (e.Left != nil && e.Left.Op == "literal" && e.Left.Literal < 16) {
				expr(e.Left, useBenign)
				expr(e.Right, useBenign)
			} else {
				expr(e.Left, use)
				expr(e.Right, use)
			}
		case "ptrdiff", "<", "<=", ">", ">=", "==", "!=", "!", "&&", "||":
			expr(e.Left, useBenign)
			expr(e.Right, useBenign)
		case ",":
			expr(e.Left, useBenign)
			expr(e.Right, use)
		case "?:":
			expr(e.Left, useBenign)
			expr(e.Right, use)
			expr(e.Otherwise, use)
		case "=":
			expr(e.Left, useBenign)
			expr(e.Right, useStored)
		case "compound", "postupdate":
			expr(e.Left, useBenign)
			expr(e.Right, useBenign)
		case "call":
			callUse := useCArg
			if e.Callee != nil && (e.Callee.GoABI || e.Callee.GoCallout != nil) {
				callUse = useGoCall
			}
			if e.DirectCall {
				// The callee name is not a value use.
			} else {
				expr(e.Left, useBenign)
			}
			for _, arg := range e.Arguments {
				expr(arg, callUse)
			}
		default:
			expr(e.Left, use)
			expr(e.Right, use)
			expr(e.Otherwise, use)
			for _, arg := range e.Arguments {
				expr(arg, useBenign)
			}
		}
		if e.Op != "compound_literal" {
			for _, elem := range e.CompoundInit {
				expr(elem.Expr, useStored)
			}
		}
	}
	var statement func(s *frontend.IntStatement)
	statement = func(s *frontend.IntStatement) {
		if s == nil || failure != nil {
			return
		}
		saved := stmt
		stmt = s
		for _, bound := range s.Bounds {
			expr(bound.Expr, useBenign)
		}
		switch s.Op {
		case "return":
			expr(s.Expr, useReturned)
		case "decl":
			expr(s.Expr, useStored)
		default:
			expr(s.Expr, useBenign)
		}
		expr(s.Update, useBenign)
		for _, elem := range s.ArrayInit {
			expr(elem.Expr, useStored)
		}
		for _, body := range frontend.StatementExpressionBodies(s) {
			statement(body)
		}
		for _, child := range s.Statements {
			statement(child)
		}
		statement(s.ThenBranch)
		statement(s.ElseBranch)
		stmt = saved
	}
	for _, s := range fn.Statements {
		statement(s)
	}
	return failure
}

// stackRoot names the automatic object in a stack area that an lvalue is part
// of, if any.
func (l *intLowerer) stackRoot(e *frontend.IntExpression, fn *frontend.IntFunction) (string, bool) {
	for e != nil {
		switch e.Op {
		case "local":
			if slot := l.locals[e.Local]; slot.memory && slot.vlaAlign == 0 {
				return fmt.Sprintf("local object %q", fn.Locals[e.Local].Name), true
			}
			return "", false
		case "parameter":
			if l.params[e.Parameter].memory {
				return fmt.Sprintf("parameter %q", fn.Params[e.Parameter].Name), true
			}
			return "", false
		case "compound_literal":
			return "a compound literal", true
		case "member":
			e = e.Left
		case "deref":
			// An access through a pointer: the pointee is wherever the pointer
			// points, and the pointer itself is checked where it is formed.
			return "", false
		default:
			return "", false
		}
	}
	return "", false
}

// checkGoABIOutbound refuses the calls whose outbound block holds absolute
// addresses of other frame objects: a record that the C ABI passes by
// reference, and a record result. nyanjit copies the frame's areas for the
// callee and translates the address arguments, not addresses stored inside the
// block, so the callee would read the old stack. (nyanjit R1 rule 4 asks for
// offsets inside the one block, with the adapter adding its base; that is
// nyancc-side work that is not done.)
func (l *intLowerer) checkGoABIOutbound(expr *frontend.IntExpression, plan *abiCallPlan) error {
	reason := ""
	switch {
	case expr.Typ.IsMemoryValue():
		reason = "returns a record, complex or long double value"
	default:
		for _, arg := range plan.args {
			if arg.indirect {
				reason = "passes a record by reference to a caller's copy (it is larger than the registers allow)"
				break
			}
		}
	}
	if reason == "" {
		return nil
	}
	name := "an indirect call"
	if expr.Callee != nil {
		name = fmt.Sprintf("%q", expr.Callee.Name)
	}
	pos, note := frontend.GoABIPosition(nil, expr)
	return frontend.GoABIErrorf(pos, note, l.function, "call of %s %s: not yet supported in Go-ABI functions, whose frame addresses may not be stored in the argument block; pass a pointer to the record, or call through a C function", name, reason)
}

// overAligned reports whether the frame object under an lvalue asks for more
// than the 16 bytes that the callee's copy of the frame keeps.
func (l *intLowerer) overAligned(e *frontend.IntExpression, fn *frontend.IntFunction) bool {
	for e != nil {
		switch e.Op {
		case "local":
			return max(fn.Locals[e.Local].Alignment, fn.Locals[e.Local].Typ.Align()) > 16
		case "parameter":
			return max(fn.Params[e.Parameter].Alignment, fn.Params[e.Parameter].Typ.Align()) > 16
		case "compound_literal":
			return e.Typ.Align() > 16
		case "member":
			e = e.Left
		default:
			return false
		}
	}
	return false
}
