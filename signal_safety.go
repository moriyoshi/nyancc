package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"strings"
)

// Compile-time half of the async-signal-safety guard (docs/DESIGN-unwind.md
// 2.4). A function is a signal handler when it is passed to signal or
// sigaction (stored in sa_handler or sa_sigaction) or carries
// [[nyancc::signal_handler]]. Every call reachable from a handler through direct
// calls (clean-up functions and defer bodies of the scopes of a reachable
// function included) must be to a function on the allowed list, to a function
// the program defines that passes the same test, or to a function declared
// [[nyancc::async_signal_safe]]. Anything else is an error that names the chain
// of calls from the handler.
//
// What the compiler cannot prove (a call through a pointer, a function that
// is only reachable from a handler through one) is left to the run-time
// guard (signal_runtime.go, library/signal.c).

const (
	signalSymbol          = "signal"
	nyanccSignalSymbol    = "__nyancc_signal"
	sigactionSymbol       = "sigaction"
	nyanccSigactionSymbol = "__nyancc_sigaction"
	asuCheckSymbol        = "__nyancc_asu_check"
	asuTargetSymbol       = "__nyancc_asu_target"
)

// asyncSignalSafeNames is the allowed set: the union of what C (7.14.1.1p5:
// abort, _Exit, quick_exit, signal, lock-free atomics) and POSIX.1-2017
// ("Signal Concepts", the table of async-signal-safe functions) allow, plus
// the string and memory functions that POSIX.1-2024 added to the table
// (a decision recorded in docs/DESIGN-unwind.md 2.4), the errno accessor
// (errno is accessible: the entry thunk saves and restores it), and the
// functions nyancc needs for handlers to be expressible (sigsetjmp and
// siglongjmp: the one sanctioned way out of a handler, __errno_location).
var asyncSignalSafeNames = func() map[string]bool {
	set := make(map[string]bool)
	for _, group := range []string{
		// C 7.14.1.1p5 and 7.17.
		`abort _Exit quick_exit signal atomic_flag_test_and_set atomic_flag_test_and_set_explicit
		 atomic_flag_clear atomic_flag_clear_explicit atomic_signal_fence atomic_thread_fence`,
		// POSIX.1-2017, Signal Concepts.
		`_exit accept access aio_error aio_return aio_suspend alarm bind cfgetispeed cfgetospeed
		 cfsetispeed cfsetospeed chdir chmod chown clock_gettime close connect creat dup dup2 execl execle
		 execv execve faccessat fchmod fchmodat fchown fchownat fcntl fdatasync fexecve ffs fork fstat
		 fstatat fsync ftruncate futimens getegid geteuid getgid getgroups getpeername getpgrp getpid
		 getppid getsockname getsockopt getuid htonl htons kill link linkat listen lseek lstat mkdir
		 mkdirat mkfifo mkfifoat mknod mknodat ntohl ntohs open openat pause pipe poll posix_trace_event
		 pselect pthread_kill pthread_self pthread_sigmask raise read readlink readlinkat recv recvfrom
		 recvmsg rename renameat rmdir select sem_post send sendmsg sendto setgid setpgid setsid
		 setsockopt setuid shutdown sigaction sigaddset sigdelset sigemptyset sigfillset sigismember
		 sigpause sigpending sigprocmask sigqueue sigset sigsuspend sleep sockatmark socket socketpair
		 stat symlink symlinkat tcdrain tcflow tcflush tcgetattr tcgetpgrp tcsendbreak tcsetattr
		 tcsetpgrp time timer_getoverrun timer_gettime timer_settime times umask uname unlink unlinkat
		 utime utimensat utimes wait waitpid write`,
		// POSIX.1-2024 additions to the table: string and memory functions.
		`memccpy memchr memcmp memcpy memmove memset stpcpy stpncpy strcat strchr strcmp strcpy strcspn
		 strlen strncat strncmp strncpy strnlen strpbrk strrchr strspn strstr`,
		// nyancc: errno access, the sanctioned way out of a handler, the checks.
		`__errno_location __nyancc_sigsetjmp siglongjmp __nyancc_signal __nyancc_sigaction memalignment`,
	} {
		for _, name := range strings.Fields(group) {
			set[name] = true
		}
	}
	return set
}()

// asyncSignalSafeName reports whether a function that the program does not
// define is on the allowed list.
func asyncSignalSafeName(name string) bool {
	if asyncSignalSafeNames[name] {
		return true
	}
	if strings.HasPrefix(name, "stdc_") && isStdbitFunction(name) {
		return true // pure bit utilities
	}
	if strings.HasPrefix(name, "__nyanccsafe_") {
		return false // the bundled qsort, bsearch and call_once
	}
	if strings.HasPrefix(name, "__nyancc_") {
		switch name {
		case "__nyancc_getcontext_enter", "__nyancc_context_switch", "__nyancc_checkpoint_start", "__nyancc_thread_guard":
			return false
		}
		// The compiler's and the bundled libraries' own helpers (unwind
		// records, try frames, the entry thunk and its checks) are written to
		// be called from a handler.
		return true
	}
	return false
}

// signalFunction is what the analysis knows of one function the program
// defines.
type signalFunction struct {
	fn    *frontend.IntFunction
	decl  *frontend.IntFunctionDecl
	unit  *frontend.IntTranslationUnit
	calls []signalCall
	// indirect lists the calls through a pointer, addrs the functions whose
	// address the body takes.
	indirect []signalCall
	addrs    []*frontend.IntFunctionDecl
	scanned  bool
}

type signalCall struct {
	callee *frontend.IntFunctionDecl // nil for a call through a pointer
	expr   *frontend.IntExpression
	pos    frontend.SourcePosition // of the statement the call is in
}

func (c signalCall) Position() frontend.SourcePosition {
	if p := c.expr.Site.Position(); p != (frontend.SourcePosition{}) {
		return p
	}
	return c.pos
}

func (c signalCall) Note() string { return c.expr.Site.Note() }

type signalHandler struct {
	fn  *signalFunction
	how string // "passed to signal at f.c:3:5"
}

type signalAnalysis struct {
	units    []*frontend.IntTranslationUnit
	defs     map[*frontend.IntFunction]*signalFunction
	external map[string]*signalFunction // external definitions by name
	attrs    map[string]frontend.SignalAttributes
	handlers []signalHandler
	handled  map[*signalFunction]bool
	order    []*signalFunction        // every defined function in unit order
	reach    map[*signalFunction]bool // reached from a handler by direct calls
	arch     string
	uses     bool // the program mentions signal or sigaction, or marks a handler
}

func newSignalAnalysis(units []*frontend.IntTranslationUnit, arch string) (*signalAnalysis, error) {
	a := &signalAnalysis{
		arch:     arch,
		reach:    make(map[*signalFunction]bool),
		units:    units,
		defs:     make(map[*frontend.IntFunction]*signalFunction),
		external: make(map[string]*signalFunction),
		attrs:    make(map[string]frontend.SignalAttributes),
		handled:  make(map[*signalFunction]bool),
	}
	for _, unit := range units {
		for _, decl := range unit.Declarations {
			if decl.Name == signalSymbol || decl.Name == sigactionSymbol || decl.Name == nyanccSignalSymbol || decl.Name == nyanccSigactionSymbol {
				a.uses = true
			}
			if decl.Signal.Handler != nil {
				a.uses = true
			}
			if !decl.Internal && decl.Signal.Any() {
				merged := a.attrs[decl.Name]
				if decl.Signal.Safe != nil {
					merged.Safe = decl.Signal.Safe
				}
				if decl.Signal.Unsafe != nil {
					merged.Unsafe = decl.Signal.Unsafe
				}
				if decl.Signal.Handler != nil {
					merged.Handler = decl.Signal.Handler
				}
				if merged.Safe != nil && merged.Unsafe != nil {
					tok := *merged.Unsafe
					return nil, tok.Pos.Errorf("%q is declared both nyancc::async_signal_safe and nyancc::async_signal_unsafe%s", decl.Name, tok.ExpansionNote())
				}
				a.attrs[decl.Name] = merged
			}
			if decl.Definition == nil || decl.Definition.Library {
				continue
			}
			if _, ok := a.defs[decl.Definition]; ok {
				continue
			}
			f := &signalFunction{fn: decl.Definition, decl: decl, unit: unit}
			a.defs[decl.Definition] = f
			a.order = append(a.order, f)
			if !decl.Internal && !decl.InlineDefinition {
				a.external[decl.Name] = f
			}
		}
	}
	return a, nil
}

// definition finds the definition of a callee, or nil when the program does
// not define it.
func (a *signalAnalysis) definition(decl *frontend.IntFunctionDecl) *signalFunction {
	if decl == nil {
		return nil
	}
	if decl.Definition != nil {
		return a.defs[decl.Definition]
	}
	if !decl.Internal {
		return a.external[decl.Name]
	}
	return nil
}

// attributesOf merges the attributes of the declaration at hand with those of
// every declaration of the same external name.
func (a *signalAnalysis) attributesOf(decl *frontend.IntFunctionDecl) frontend.SignalAttributes {
	s := decl.Signal
	if !decl.Internal {
		g := a.attrs[decl.Name]
		if g.Safe != nil {
			s.Safe = g.Safe
		}
		if g.Unsafe != nil {
			s.Unsafe = g.Unsafe
		}
		if g.Handler != nil {
			s.Handler = g.Handler
		}
	}
	return s
}

// scan records the calls of a function once.
func (a *signalAnalysis) scan(f *signalFunction) {
	if f.scanned {
		return
	}
	f.scanned = true
	fn := f.fn
	pos := f.decl.Pos
	var stmt func(*frontend.IntStatement)
	var expr func(*frontend.IntExpression, frontend.SourcePosition)
	expr = func(e *frontend.IntExpression, pos frontend.SourcePosition) {
		if e == nil {
			return
		}
		switch e.Op {
		case "call":
			c := signalCall{callee: e.Callee, expr: e, pos: pos}
			if e.Callee != nil {
				f.calls = append(f.calls, c)
			} else {
				f.indirect = append(f.indirect, c)
			}
		case "function":
			if e.Callee != nil {
				f.addrs = append(f.addrs, e.Callee)
			}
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
		stmt(e.Body)
	}
	stmt = func(s *frontend.IntStatement) {
		if s == nil || s.Op == "unwindref" {
			return
		}
		pos := s.Pos
		if pos == (frontend.SourcePosition{}) {
			pos = f.decl.Pos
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
			stmt(child)
		}
		stmt(s.ThenBranch)
		stmt(s.ElseBranch)
	}
	for _, param := range fn.Params {
		for _, bound := range param.Bounds {
			expr(bound.Expr, pos)
		}
	}
	expr(fn.Body, pos)
	for _, s := range fn.Statements {
		stmt(s)
	}
}

// handlerOperand returns the function an expression designates after the
// conversions a function pointer goes through, or nil.
func handlerOperand(e *frontend.IntExpression) *frontend.IntFunctionDecl {
	for e != nil {
		switch e.Op {
		case "function":
			return e.Callee
		case "cast", "funcaddr", "decay", "addr":
			e = e.Left
		default:
			return nil
		}
	}
	return nil
}

func isSigactionRecord(t frontend.CType) bool {
	for t.IsArray() && t.Elem != nil {
		t = *t.Elem
	}
	return t.IsRecord() && t.Record != nil && t.Record.Tag == "sigaction"
}

func isSignalHandlerMember(name string) bool { return name == "sa_handler" || name == "sa_sigaction" }

// findHandlers collects the functions the program installs or marks as signal
// handlers.
func (a *signalAnalysis) findHandlers() {
	add := func(decl *frontend.IntFunctionDecl, pos frontend.SourcePosition, how string) {
		f := a.definition(decl)
		if f == nil || a.handled[f] {
			return
		}
		a.handled[f] = true
		a.handlers = append(a.handlers, signalHandler{fn: f, how: fmt.Sprintf("%s at %s", how, frontend.PosString(pos))})
	}
	for _, f := range a.order {
		if a.attributesOf(f.decl).Handler != nil || f.decl.Signal.Handler != nil {
			add(f.decl, f.decl.Pos, "marked [[nyancc::signal_handler]]")
		}
	}
	for _, f := range a.order {
		fn := f.fn
		var stmt func(*frontend.IntStatement)
		var expr func(*frontend.IntExpression, frontend.SourcePosition)
		expr = func(e *frontend.IntExpression, pos frontend.SourcePosition) {
			if e == nil {
				return
			}
			if p := e.Site.Position(); p != (frontend.SourcePosition{}) {
				pos = p
			}
			switch {
			case e.Op == "call" && e.Callee != nil && (e.Callee.Name == signalSymbol || e.Callee.Name == nyanccSignalSymbol) && len(e.Arguments) == 2:
				if h := handlerOperand(e.Arguments[1]); h != nil {
					add(h, pos, "passed to signal")
				}
			case e.Op == "=" && e.Left != nil && e.Left.Op == "member" && e.Left.Member != nil && isSignalHandlerMember(e.Left.Member.Name):
				if h := handlerOperand(e.Right); h != nil {
					add(h, pos, "assigned to "+e.Left.Member.Name)
				}
			case e.Op == "compound_literal" && isSigactionRecord(e.Typ):
				for _, elem := range e.CompoundInit {
					if h := handlerOperand(elem.Expr); h != nil && e.Typ.Size() != 0 && elem.Offset%max(e.Typ.Size(), 1) == 0 {
						add(h, pos, "stored in a struct sigaction")
					}
				}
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
			stmt(e.Body)
		}
		stmt = func(s *frontend.IntStatement) {
			if s == nil || s.Op == "unwindref" {
				return
			}
			pos := s.Pos
			for _, bound := range s.Bounds {
				expr(bound.Expr, pos)
			}
			expr(s.Expr, pos)
			expr(s.Update, pos)
			if s.Op == "decl" && s.Local >= 0 && s.Local < len(fn.Locals) && isSigactionRecord(fn.Locals[s.Local].Typ) {
				a.initializerHandlers(s.ArrayInit, fn.Locals[s.Local].Typ, pos, add)
			}
			for _, elem := range s.ArrayInit {
				expr(elem.Expr, pos)
			}
			for _, child := range s.Statements {
				stmt(child)
			}
			stmt(s.ThenBranch)
			stmt(s.ElseBranch)
		}
		expr(fn.Body, f.decl.Pos)
		for _, s := range fn.Statements {
			stmt(s)
		}
	}
	for _, unit := range a.units {
		for _, obj := range unit.Objects {
			if obj.Initializer != nil || len(obj.ArrayInit) != 0 {
				a.objectHandlers(obj, add)
			}
		}
	}
}

// initializerHandlers finds the handler of the elements of a brace
// initializer of a struct sigaction (or an array of them): the handler is the
// first member, so its offset is a multiple of the record's size.
func (a *signalAnalysis) initializerHandlers(init []frontend.CInitElement, typ frontend.CType, pos frontend.SourcePosition, add func(*frontend.IntFunctionDecl, frontend.SourcePosition, string)) {
	elem := typ
	for elem.IsArray() && elem.Elem != nil {
		elem = *elem.Elem
	}
	size := elem.Size()
	if size <= 0 {
		return
	}
	for _, e := range init {
		if h := handlerOperand(e.Expr); h != nil && e.Offset%size == 0 {
			add(h, pos, "stored in a struct sigaction")
		}
	}
}

func (a *signalAnalysis) objectHandlers(obj *frontend.IntObjectDecl, add func(*frontend.IntFunctionDecl, frontend.SourcePosition, string)) {
	if !isSigactionRecord(obj.Typ) {
		return
	}
	a.initializerHandlers(obj.ArrayInit, obj.Typ, obj.Pos, add)
	if h := handlerOperand(obj.Initializer); h != nil {
		add(h, obj.Pos, "stored in a struct sigaction")
	}
}

// signalVerdict says what a call from a handler-reachable function does.
type signalVerdict int

const (
	signalDescend signalVerdict = iota // defined by the program: check its body
	signalOK
	signalUnsafe
)

// classify decides a callee. The reason is set for an unsafe verdict.
func (a *signalAnalysis) classify(callee *frontend.IntFunctionDecl) (signalVerdict, string) {
	attrs := a.attributesOf(callee)
	if attrs.Unsafe != nil {
		return signalUnsafe, "it is declared [[nyancc::async_signal_unsafe]]" + attrs.Unsafe.ExpansionNote()
	}
	if attrs.Safe != nil {
		return signalOK, ""
	}
	if a.definition(callee) != nil {
		return signalDescend, ""
	}
	name := callee.Name
	switch name {
	case "longjmp", "_longjmp":
		return signalUnsafe, "longjmp out of a signal handler is only allowed with siglongjmp and a buffer made by sigsetjmp"
	case frontend.SetjmpSymbol:
		return signalUnsafe, "setjmp is not async-signal-safe; a handler may use sigsetjmp"
	case "__nyancc_raise", "__nyancc_reraise":
		return signalOK, ""
	}
	if asyncSignalSafeName(name) {
		return signalOK, ""
	}
	if base, ok := strings.CutPrefix(name, "__nyanccsafe_"); ok {
		name = base
	}
	if isKnownLibraryName(name) {
		return signalUnsafe, "it is not on the list of async-signal-safe functions (C 7.14.1.1p5, POSIX.1 Signal Concepts)"
	}
	return signalUnsafe, "it is not known to be async-signal-safe (declare it [[nyancc::async_signal_safe]] if it is)"
}

// isKnownLibraryName reports whether the name is a function of nyancc's headers
// or of a bundled library: used only to word the message.
func isKnownLibraryName(name string) bool {
	switch name {
	case "printf", "fprintf", "sprintf", "snprintf", "vprintf", "vfprintf", "vsprintf", "vsnprintf", "puts", "fputs", "putchar", "fputc",
		"putc", "fflush", "fopen", "fclose", "fread", "fwrite", "fgets", "scanf", "sscanf", "fscanf", "malloc", "calloc", "realloc",
		"free", "aligned_alloc", "posix_memalign", "exit", "atexit", "at_quick_exit", "getenv", "setenv", "strerror", "localtime", "gmtime",
		"mktime", "strftime", "ctime", "asctime", "qsort", "bsearch", "call_once", "setlocale", "rand", "srand", "system", "strtok",
		"perror", "mtx_lock", "mtx_unlock", "thrd_create", "setjmp", "longjmp", "getcontext", "setcontext", "swapcontext", "makecontext":
		return true
	}
	return false
}

// raiseOK reports whether a raise reached through a chain of functions can be
// proven to have no matching try: no function of the chain has a try at all.
func chainHasTry(chain []*signalFunction) bool {
	for _, f := range chain {
		if f.fn.HasTry {
			return true
		}
	}
	return false
}

type signalStep struct {
	fn     *signalFunction
	parent *signalStep
	call   signalCall // the call that reached fn from parent
}

// chainOf lists the functions from the handler to the step.
func (s *signalStep) chain() []*signalStep {
	var steps []*signalStep
	for t := s; t != nil; t = t.parent {
		steps = append(steps, t)
	}
	for i, j := 0, len(steps)-1; i < j; i, j = i+1, j-1 {
		steps[i], steps[j] = steps[j], steps[i]
	}
	return steps
}

func (a *signalAnalysis) report(h signalHandler, at *signalStep, offending signalCall, name, reason string) error {
	name = strings.TrimPrefix(name, "__nyanccsafe_")
	var b strings.Builder
	pos := offending.Position()
	fmt.Fprintf(&b, "%s: call to %q in a signal handler: %s", frontend.PosString(pos), name, reason)
	b.WriteString(offending.Note())
	b.WriteString("\n\tcall chain from signal handler ")
	steps := at.chain()
	fmt.Fprintf(&b, "%q (%s):", steps[0].fn.decl.Name, h.how)
	for i, s := range steps {
		if i == 0 {
			fmt.Fprintf(&b, "\n\t\t%s", s.fn.decl.Name)
			continue
		}
		fmt.Fprintf(&b, "\n\t\t-> %s (called at %s)", s.fn.decl.Name, frontend.PosString(s.call.Position()))
	}
	fmt.Fprintf(&b, "\n\t\t-> %s (called at %s)", name, frontend.PosString(pos))
	return fmt.Errorf("%s", b.String())
}

// check runs the compile-time guard over every handler.
func (a *signalAnalysis) check() error {
	visited := a.reach
	for _, h := range a.handlers {
		queue := []*signalStep{{fn: h.fn}}
		visited[h.fn] = true
		for len(queue) > 0 {
			step := queue[0]
			queue = queue[1:]
			a.scan(step.fn)
			chain := step.chain()
			fns := make([]*signalFunction, len(chain))
			for i, s := range chain {
				fns[i] = s.fn
			}
			for _, call := range step.fn.calls {
				callee := call.callee
				if callee.Name == "__nyancc_raise" || callee.Name == "__nyancc_reraise" {
					if !chainHasTry(fns) {
						return a.report(h, step, call, "raise", "no try statement is active between the signal handler and the raise, so nothing can catch it (a raise in a handler needs a matching try inside the handler; docs/DESIGN-unwind.md 2.4)")
					}
					continue
				}
				verdict, reason := a.classify(callee)
				switch verdict {
				case signalUnsafe:
					return a.report(h, step, call, callee.Name, reason)
				case signalDescend:
					f := a.definition(callee)
					if !visited[f] {
						visited[f] = true
						queue = append(queue, &signalStep{fn: f, parent: step, call: call})
					}
				}
			}
		}
	}
	return nil
}

// checkAsyncSignalSafety is the compile-time guard, followed by the insertion
// of the run-time checks (signal_runtime.go). It runs on the translation units
// of a program, before any bundled library is added, so a function that is
// not defined by the program is a library function. It changes the units in
// place and returns them.
func checkAsyncSignalSafety(units []*frontend.IntTranslationUnit, arch string) ([]*frontend.IntTranslationUnit, error) {
	return checkAsyncSignalSafetyMode(units, arch, false)
}

// checkAsyncSignalSafetyMode is checkAsyncSignalSafety that also runs the
// unwind guards of unwind_checks.go; whole says that the units are all the
// code of the program (a JIT Program), so an exported function nobody calls is
// entered from outside.
func checkAsyncSignalSafetyMode(units []*frontend.IntTranslationUnit, arch string, whole bool) ([]*frontend.IntTranslationUnit, error) {
	a, err := newSignalAnalysis(units, arch)
	if err != nil {
		return nil, err
	}
	if a.uses {
		a.findHandlers()
		if err := a.check(); err != nil {
			return nil, err
		}
	}
	if err := checkUnwindGuards(a, whole); err != nil {
		return nil, err
	}
	if !a.uses {
		return units, nil
	}
	a.instrument()
	return units, nil
}
