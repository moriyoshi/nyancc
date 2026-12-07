package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"os"
	"strings"
)

// The two compile-time guards of docs/DESIGN-unwind.md 2.3 that need to know
// what the program does with its functions:
//
//   - a warning for a try statement that nothing can unwind into;
//   - an error for an unconditional raise in a function that is certainly
//     entered from outside the chain, with no try around it.
//
// Both are advisory in what they claim: they say something only when it is
// proven, and every case they cannot prove is left to the run-time guards
// (the boundary record and phase one of the unwinder). The exact rules are in
// docs/DESIGN-unwind.md 2.3, "Compile-time guards, as built".

// neverRaisingNames are functions of the C library (and of POSIX) that cannot
// raise through a nyancc chain and cannot call back into the program: a call to
// one of them, with no definition in the program, is no way into a try.
// Anything not on the list (qsort, bsearch, call_once, thrd_create, the
// longjmp and context families, raise, atexit, every function the program or
// another library declares and nobody defines) may raise as far as the
// compiler knows.
var neverRaisingNames = func() map[string]bool {
	set := make(map[string]bool)
	add := func(group string) {
		for _, name := range strings.Fields(group) {
			set[name] = true
		}
	}
	add(`memcpy memmove memset memcmp memchr memccpy strcpy strncpy strcat strncat strcmp strncmp strcoll strxfrm
		strchr strrchr strspn strcspn strpbrk strstr strtok strlen strnlen strerror strdup strndup stpcpy stpncpy
		memset_explicit strcasecmp strncasecmp memalignment`)
	add(`isalnum isalpha isblank iscntrl isdigit isgraph islower isprint ispunct isspace isupper isxdigit tolower toupper
		iswalnum iswalpha iswblank iswcntrl iswdigit iswgraph iswlower iswprint iswpunct iswspace iswupper iswxdigit towlower towupper`)
	add(`malloc calloc realloc free aligned_alloc posix_memalign free_sized free_aligned_sized abs labs llabs div ldiv lldiv
		atoi atol atoll atof strtol strtoll strtoul strtoull strtod strtof strtold getenv exit _Exit abort quick_exit
		rand srand mblen mbtowc wctomb mbstowcs wcstombs`)
	add(`printf fprintf sprintf snprintf vprintf vfprintf vsprintf vsnprintf scanf fscanf sscanf puts fputs putchar fputc putc
		fgets fgetc getc getchar ungetc fopen fclose fflush fread fwrite fseek ftell rewind fgetpos fsetpos feof ferror
		clearerr perror remove rename tmpfile tmpnam setbuf setvbuf fdopen fileno`)
	add(`time clock difftime mktime gmtime localtime strftime asctime ctime timespec_get clock_gettime nanosleep
		gmtime_r localtime_r timegm`)
	// <math.h>: each name with the f and l suffixes.
	for _, base := range strings.Fields(`sin cos tan asin acos atan atan2 sinh cosh tanh asinh acosh atanh exp exp2 expm1 log
		log10 log2 log1p pow sqrt cbrt hypot fabs ceil floor trunc round lround llround rint lrint llrint nearbyint fmod
		remainder remquo fmin fmax fdim fma copysign nan frexp ldexp modf scalbn ilogb logb nextafter erf erfc tgamma lgamma`) {
		set[base], set[base+"f"], set[base+"l"] = true, true, true
	}
	// POSIX calls that are plain system calls: the async-signal-safe table,
	// minus what leaves a handler or sends one.
	for name := range asyncSignalSafeNames {
		set[name] = true
	}
	for _, name := range []string{"siglongjmp", "__nyancc_sigsetjmp", "raise", "kill", "pthread_kill", "alarm", "sigsuspend", "pause", "sigqueue", "signal", "sigaction", "fork", "sigpause", "sigset"} {
		delete(set, name)
	}
	set["__errno_location"] = true
	set["__nyancc_unwind_head"] = true
	return set
}()

// neverRaises reports whether a call to a function the program does not
// define cannot raise.
func neverRaises(name string) bool {
	switch {
	case neverRaisingNames[name]:
		return true
	case strings.HasPrefix(name, "__nyancc_try_"):
		return true // the machinery of try itself
	case strings.HasPrefix(name, "stdc_") && isStdbitFunction(name):
		return true
	case stdatomicLibrary.accepts(name):
		return true
	case strings.HasPrefix(name, "__builtin_") && name != "__builtin_longjmp" && name != "__builtin_setjmp":
		return true
	}
	return false
}

// leavesWithoutReturning names functions that never return to the caller
// (or return twice), so a statement after a call of one is not certain to run.
var leavesWithoutReturning = map[string]bool{
	"exit": true, "_Exit": true, "_exit": true, "abort": true, "quick_exit": true, "thrd_exit": true, "pthread_exit": true,
	"longjmp": true, "_longjmp": true, "siglongjmp": true, "__longjmp_chk": true, "setcontext": true, "swapcontext": true,
	"setjmp": true, "_setjmp": true, "sigsetjmp": true, "__nyancc_sigsetjmp": true, "getcontext": true,
	"execl": true, "execle": true, "execlp": true, "execv": true, "execve": true, "execvp": true, "fexecve": true,
}

type unwindChecker struct {
	sig *signalAnalysis
	// mayRaise: the functions of the program that can raise or whose callees
	// can, computed once when a try needs it.
	mayRaise    map[*signalFunction]bool
	mayRaiseSet bool
	// notReturning: functions that contain (transitively) a call that does
	// not return.
	notReturning map[*signalFunction]bool
	// whole: every unit of the program is in the list and the host and the
	// native code are the only outside callers (a JIT Program).
	whole bool
}

// checkUnwindGuards runs both guards over the units of a compile. It writes
// warnings through the sinks of the units; the error is the first error found.
func checkUnwindGuards(a *signalAnalysis, whole bool) error {
	c := &unwindChecker{sig: a, whole: whole}
	c.warnUselessTries()
	return c.checkBoundaryRaises()
}

// scanAll makes sure every function's calls are recorded.
func (c *unwindChecker) scanAll() {
	for _, f := range c.sig.order {
		c.sig.scan(f)
	}
}

// directlyRaises reports facts of one function that make it a way into a try
// by themselves.
func (c *unwindChecker) callMayRaise(call signalCall) bool {
	callee := call.callee
	if callee == nil {
		return true
	}
	switch callee.Name {
	case "__nyancc_raise", "__nyancc_reraise":
		return true
	}
	if def := c.sig.definition(callee); def != nil {
		return def.fn.GoABI || c.mayRaise[def]
	}
	if callee.GoABI || callee.GoEntry {
		return true
	}
	return !neverRaises(callee.Name)
}

func (c *unwindChecker) computeMayRaise() {
	if c.mayRaiseSet {
		return
	}
	c.mayRaiseSet = true
	c.scanAll()
	c.mayRaise = make(map[*signalFunction]bool)
	callers := make(map[*signalFunction][]*signalFunction)
	var work []*signalFunction
	mark := func(f *signalFunction) {
		if !c.mayRaise[f] {
			c.mayRaise[f] = true
			work = append(work, f)
		}
	}
	for _, f := range c.sig.order {
		if len(f.indirect) != 0 {
			mark(f)
		}
		for _, call := range f.calls {
			def := c.sig.definition(call.callee)
			switch {
			case def != nil:
				callers[def] = append(callers[def], f)
				if def.fn.GoABI {
					mark(f)
				}
			case c.callMayRaise(call):
				mark(f)
			}
		}
	}
	for len(work) != 0 {
		f := work[len(work)-1]
		work = work[:len(work)-1]
		for _, caller := range callers[f] {
			mark(caller)
		}
	}
}

func (c *unwindChecker) computeNotReturning() {
	if c.notReturning != nil {
		return
	}
	c.scanAll()
	c.notReturning = make(map[*signalFunction]bool)
	callers := make(map[*signalFunction][]*signalFunction)
	var work []*signalFunction
	mark := func(f *signalFunction) {
		if !c.notReturning[f] {
			c.notReturning[f] = true
			work = append(work, f)
		}
	}
	for _, f := range c.sig.order {
		for _, call := range f.calls {
			if def := c.sig.definition(call.callee); def != nil {
				callers[def] = append(callers[def], f)
			} else if leavesWithoutReturning[call.callee.Name] || (call.callee.Noreturn && !isRaiseName(call.callee.Name)) {
				mark(f)
			}
		}
		if f.decl.Noreturn {
			mark(f)
		}
	}
	for len(work) != 0 {
		f := work[len(work)-1]
		work = work[:len(work)-1]
		for _, caller := range callers[f] {
			mark(caller)
		}
	}
}

func isRaiseName(name string) bool { return name == "__nyancc_raise" || name == "__nyancc_reraise" }

// --- the try warning ---

// warn writes a warning through the unit's sink, or to standard error when
// the unit has none (as the attribute warnings do).
func (c *unwindChecker) warn(unit *frontend.IntTranslationUnit, text string) {
	if unit.Warn != nil {
		unit.Warn(text)
	} else {
		fmt.Fprintln(os.Stderr, text)
	}
}

// tryStatements calls visit for every try statement of a function: the if
// statement whose condition is the checkpoint, whose then branch is the body
// of the try.
func tryStatements(fn *frontend.IntFunction, visit func(stmt *frontend.IntStatement, enter *frontend.IntExpression)) {
	var stmt func(*frontend.IntStatement)
	stmt = func(s *frontend.IntStatement) {
		if s == nil || s.Op == "unwindref" {
			return
		}
		if s.Op == "if" {
			var enter *frontend.IntExpression
			frontend.WalkExpression(s.Expr, func(e *frontend.IntExpression) {
				if enter == nil && e.Op == "call" && e.Callee != nil && e.Callee.Name == frontend.TryEnterSymbol {
					enter = e
				}
			})
			if enter != nil {
				visit(s, enter)
			}
		}
		for _, body := range frontend.StatementExpressionBodies(s) {
			stmt(body)
		}
		for _, child := range s.Statements {
			stmt(child)
		}
		stmt(s.ThenBranch)
		stmt(s.ElseBranch)
	}
	for _, s := range fn.Statements {
		stmt(s)
	}
}

// bodyMayRaise reports whether any call in the statement (nested statements,
// handlers of inner try statements and the clean-up calls of its scopes
// included) can raise.
func (c *unwindChecker) bodyMayRaise(body *frontend.IntStatement, pos frontend.SourcePosition) bool {
	found := false
	visit := func(e *frontend.IntExpression) {
		if found || e.Op != "call" {
			return
		}
		if e.Callee == nil && e.Left == nil {
			found = true // cannot be told
			return
		}
		if c.callMayRaise(signalCall{callee: e.Callee, expr: e, pos: pos}) {
			found = true
		}
	}
	var stmt func(*frontend.IntStatement)
	stmt = func(s *frontend.IntStatement) {
		if s == nil || found || s.Op == "unwindref" {
			return
		}
		for _, bound := range s.Bounds {
			frontend.WalkExpression(bound.Expr, visit)
		}
		frontend.WalkExpression(s.Expr, visit)
		frontend.WalkExpression(s.Update, visit)
		for _, elem := range s.ArrayInit {
			frontend.WalkExpression(elem.Expr, visit)
		}
		for _, child := range s.Statements {
			stmt(child)
		}
		stmt(s.ThenBranch)
		stmt(s.ElseBranch)
	}
	stmt(body)
	return found
}

func (c *unwindChecker) warnUselessTries() {
	any := false
	for _, f := range c.sig.order {
		any = any || f.fn.HasTry && !f.fn.Library && !f.fn.GoABI
	}
	if !any {
		return
	}
	c.computeMayRaise()
	for _, f := range c.sig.order {
		if f.fn.Library || f.fn.GoABI || !f.fn.HasTry {
			continue
		}
		tryStatements(f.fn, func(s *frontend.IntStatement, enter *frontend.IntExpression) {
			if c.bodyMayRaise(s.ThenBranch, s.Pos) {
				return
			}
			pos := enter.Site.Position()
			if pos == (frontend.SourcePosition{}) {
				pos = s.Pos
			}
			c.warn(f.unit, pos.Errorf("warning: nothing in the body of this try can raise (no raise, no call of a function that can), so no catch clause can ever run%s", enter.Site.Note()).Error())
		})
	}
}

// --- the boundary error ---

// raiseCall returns the raise at the start of a statement, or nil.
func raiseCall(s *frontend.IntStatement) *frontend.IntExpression {
	if s.Op != "expr" || s.Expr == nil {
		return nil
	}
	e := s.Expr
	for e != nil && e.Op == "cast" {
		e = e.Left
	}
	if e != nil && e.Op == "call" && e.Callee != nil && e.Callee.Name == "__nyancc_raise" {
		return e
	}
	return nil
}

// straightLineRaise finds a raise that the function certainly executes if it
// is entered: a statement of the function's top level (or of plain blocks and
// the do { } while (0) of the raise macro, which run once), reached through
// statements that cannot jump and whose calls return. The scan stops at the
// first statement that could leave the straight line (if, loops, switch,
// goto, labels, return, break, try) and at the first call that may not
// return or go through a pointer.
func (c *unwindChecker) straightLineRaise(fn *frontend.IntFunction) *frontend.IntExpression {
	var found *frontend.IntExpression
	stopped := false
	var visitStmt func(*frontend.IntStatement)
	exprOK := func(e *frontend.IntExpression) bool {
		ok := true
		frontend.WalkExpression(e, func(x *frontend.IntExpression) {
			if x.Op != "call" {
				return
			}
			switch {
			case x.Callee == nil:
				ok = false
			case isRaiseName(x.Callee.Name):
			case c.sig.definition(x.Callee) != nil:
				c.computeNotReturning()
				if c.notReturning[c.sig.definition(x.Callee)] {
					ok = false
				}
			case leavesWithoutReturning[x.Callee.Name] || x.Callee.Noreturn:
				ok = false
			}
		})
		return ok
	}
	visitStmt = func(s *frontend.IntStatement) {
		if s == nil || found != nil || stopped {
			return
		}
		if len(frontend.StatementExpressionBodies(s)) != 0 {
			stopped = true // not a straight line: a statement expression holds statements
			return
		}
		switch s.Op {
		case "unwindref", "empty", "defer":
		case "decl", "cleanup", "expr":
			if call := raiseCall(s); call != nil {
				found = call
				return
			}
			ok := exprOK(s.Expr)
			for _, elem := range s.ArrayInit {
				ok = ok && exprOK(elem.Expr)
			}
			for _, bound := range s.Bounds {
				ok = ok && exprOK(bound.Expr)
			}
			if !ok {
				stopped = true
			}
		case "block":
			for _, child := range s.Statements {
				visitStmt(child)
			}
		case "do":
			// do { ... } while (0): the body runs once; the body must not
			// hold a break or a continue (the raise macro's does not).
			if s.Expr != nil && s.Expr.Op == "literal" && s.Expr.Literal == 0 && s.ThenBranch != nil && s.ThenBranch.Op == "block" {
				for _, child := range s.ThenBranch.Statements {
					visitStmt(child)
				}
				return
			}
			stopped = true
		default:
			stopped = true
		}
	}
	for _, s := range fn.Statements {
		visitStmt(s)
	}
	return found
}

// isNativeConsumer reports whether a function that the program calls hands
// its callback arguments to native code: no definition in the program, not
// provided by nyancc's bundled libraries (the unwind-safe qsort, bsearch and
// call_once, the signal wrappers, the contexts and the exit handlers are
// not native), not a name of nyancc's own.
func (c *unwindChecker) isNativeConsumer(callee *frontend.IntFunctionDecl) bool {
	if callee == nil || callee.Internal || c.sig.definition(callee) != nil || callee.GoABI {
		return false
	}
	name := callee.Name
	if strings.HasPrefix(name, "__nyancc") || strings.HasPrefix(name, "__builtin_") {
		return false
	}
	switch name {
	case "signal", "sigaction", "atexit", "at_quick_exit", "on_exit", frontend.SetjmpSymbol, "longjmp", "_longjmp", "siglongjmp", "sigsetjmp":
		return false
	}
	for _, library := range standardLibraryDefinitions(c.sig.arch, true) {
		if library.accepts(name) {
			return false
		}
	}
	for _, fallback := range c23LibcFallbacks {
		if fallback.accepts(name) {
			return false
		}
	}
	if frontend.IsUnwindRuntimeName(name) {
		return false
	}
	// In a JIT Program every function the units do not define is native code
	// (or another Program's). In object output it may be another nyancc object of
	// the same link, whose code the chain recognises, so only the C library's
	// functions that call back are certain.
	return c.whole || nativeCallbackTakers[name]
}

// nativeCallbackTakers are C and POSIX library functions that call a function
// they are given, from the library's own code.
var nativeCallbackTakers = map[string]bool{
	"qsort": true, "qsort_r": true, "bsearch": true, "call_once": true, "thrd_create": true, "pthread_create": true,
	"pthread_once": true, "tsearch": true, "tfind": true, "tdelete": true, "twalk": true, "lfind": true, "lsearch": true,
	"ftw": true, "nftw": true, "pthread_atfork": true, "pthread_key_create": true, "tss_create": true, "hsearch_r": true,
}

// functionUses says how the program uses a function.
type functionUse struct {
	called   bool                    // a direct call, or any call whose callee is it
	other    bool                    // its address is used in a way other than as an argument to a native function
	native   int                     // times its address is an argument of a native function
	firstUse frontend.SourcePosition // where the first native use is
	firstTo  string                  // the native function
}

func (c *unwindChecker) collectUses() map[*frontend.IntFunction]*functionUse {
	uses := make(map[*frontend.IntFunction]*functionUse)
	use := func(decl *frontend.IntFunctionDecl) *functionUse {
		def := c.sig.definition(decl)
		if def == nil {
			return nil
		}
		u := uses[def.fn]
		if u == nil {
			u = &functionUse{}
			uses[def.fn] = u
		}
		return u
	}
	var stmt func(*frontend.IntStatement, frontend.SourcePosition)
	var expr func(e *frontend.IntExpression, pos frontend.SourcePosition)
	expr = func(e *frontend.IntExpression, pos frontend.SourcePosition) {
		if e == nil {
			return
		}
		switch e.Op {
		case "function":
			if u := use(e.Callee); u != nil {
				u.other = true
			}
		case "call":
			if u := use(e.Callee); u != nil {
				u.called = true
			}
			native := c.isNativeConsumer(e.Callee)
			if e.Left != nil && !(e.Left.Op == "function" && e.Callee != nil) {
				expr(e.Left, pos)
			}
			for _, bound := range e.Bounds {
				expr(bound.Expr, pos)
			}
			expr(e.Right, pos)
			expr(e.Otherwise, pos)
			for _, arg := range e.Arguments {
				if native {
					if h := handlerOperand(arg); h != nil {
						if u := use(h); u != nil {
							if u.native == 0 {
								u.firstUse, u.firstTo = e.Site.Position(), e.Callee.Name
								if u.firstUse == (frontend.SourcePosition{}) {
									u.firstUse = pos
								}
							}
							u.native++
						}
						continue
					}
				}
				expr(arg, pos)
			}
			for _, elem := range e.CompoundInit {
				expr(elem.Expr, pos)
			}
			return
		}
		for _, bound := range e.Bounds {
			expr(bound.Expr, pos)
		}
		expr(e.Left, pos)
		expr(e.Right, pos)
		expr(e.Otherwise, pos)
		for _, arg := range e.Arguments {
			expr(arg, pos)
		}
		for _, elem := range e.CompoundInit {
			expr(elem.Expr, pos)
		}
		stmt(e.Body, pos)
	}
	stmt = func(s *frontend.IntStatement, pos frontend.SourcePosition) {
		if s == nil || s.Op == "unwindref" {
			return
		}
		if s.Pos != (frontend.SourcePosition{}) {
			pos = s.Pos
		}
		for _, bound := range s.Bounds {
			expr(bound.Expr, pos)
		}
		expr(s.Expr, pos)
		expr(s.Update, pos)
		for _, elem := range s.ArrayInit {
			expr(elem.Expr, pos)
		}
		for _, child := range s.Statements {
			stmt(child, pos)
		}
		stmt(s.ThenBranch, pos)
		stmt(s.ElseBranch, pos)
	}
	for _, f := range c.sig.order {
		for _, param := range f.fn.Params {
			for _, bound := range param.Bounds {
				expr(bound.Expr, f.decl.Pos)
			}
		}
		expr(f.fn.Body, f.decl.Pos)
		for _, s := range f.fn.Statements {
			stmt(s, f.decl.Pos)
		}
	}
	for _, unit := range c.sig.units {
		for _, obj := range unit.Objects {
			expr(obj.Initializer, obj.Pos)
			for _, elem := range obj.ArrayInit {
				expr(elem.Expr, obj.Pos)
			}
		}
	}
	return uses
}

// tagName reads the spelling of the tag of a raise from its second argument.
func tagName(call *frontend.IntExpression) string {
	if len(call.Arguments) < 2 {
		return ""
	}
	var name string
	frontend.WalkExpression(call.Arguments[1], func(e *frontend.IntExpression) {
		if name != "" {
			return
		}
		var units []uint64
		switch {
		case e.Op == "string":
			units = e.StringUnits
		case e.Op == "object" && e.Object != nil:
			for _, elem := range e.Object.ArrayInit {
				if elem.Expr != nil && elem.Expr.Op == "literal" {
					units = append(units, elem.Expr.Literal)
				}
			}
		}
		var b strings.Builder
		for _, u := range units {
			if u != 0 {
				b.WriteRune(rune(u))
			}
		}
		name = b.String()
	})
	return name
}

func (c *unwindChecker) checkBoundaryRaises() error {
	var uses map[*frontend.IntFunction]*functionUse
	for _, f := range c.sig.order {
		fn := f.fn
		if fn.Library || fn.GoABI || strings.HasPrefix(f.decl.Name, "__nyancc") {
			continue
		}
		raise := c.straightLineRaise(fn)
		if raise == nil {
			continue
		}
		if uses == nil {
			uses = c.collectUses()
		}
		u := uses[fn]
		if u == nil {
			u = &functionUse{}
		}
		if u.called || u.other {
			continue
		}
		var why string
		switch {
		case u.native > 0 && (f.decl.Internal || c.whole) && !frontend.IsChainRoot(f.decl.Name):
			why = fmt.Sprintf("it is entered only from native code: its address is passed to %q at %s and it is used nowhere else", u.firstTo, frontend.PosString(u.firstUse))
		case f.decl.GoEntry:
			why = `it is an extern "Go" entry, called from Go code (the program never calls it)`
		default:
			continue
		}
		pos := raise.Site.Position()
		if pos == (frontend.SourcePosition{}) {
			pos = f.decl.Pos
		}
		tag := tagName(raise)
		if tag == "" {
			tag = "a tag"
		} else {
			tag = "tag " + tag
		}
		return pos.Errorf("raise of %s in %q is unconditional and has no try around it, but %s; the raise would reach a boundary and stop the program (docs/DESIGN-unwind.md 2.3)%s", tag, f.decl.Name, why, raise.Site.Note())
	}
	return nil
}
