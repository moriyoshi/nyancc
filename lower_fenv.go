package nyancc

import (
	"fmt"
	"sort"
	"strings"

	"github.com/moriyoshi/nyanjit"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/moriyoshi/nyanjit/ir"
	"github.com/nyanjit/nyancc/internal/frontend"
)

type fenvOperation struct {
	operator string
	from, to frontend.CType
}

func (l *intLowerer) usesFloatingEnvironment() bool {
	return l.fenvAccess || l.fenvRound != frontend.FenvDynamic
}

func (l *intLowerer) beginFenvRound() nyanjit.Value {
	if l.fenvRound == frontend.FenvDynamic {
		return nyanjit.Value{}
	}
	l.reject386("rounding-mode pragmas")
	// Select the platform fenv.h value for the statically specified direction.
	var down, up uintptr = 0x400, 0x800
	if l.architecture == "arm64" {
		down, up = 0x800000, 0x400000
	}
	var mode uintptr
	switch l.fenvRound {
	case frontend.FenvDown:
		mode = down
	case frontend.FenvUp:
		mode = up
	case frontend.FenvTowardZero:
		mode = down | up
	}
	l.fenvRoundUsed = true
	l.calls = true
	b := l.b
	previous := b.CallC(callSlot(b, frontend.FenvGetRoundSymbol))
	b.CallC(callSlot(b, frontend.FenvSetRoundSymbol), b.ConstNative(uint64(mode)))
	return previous
}

func (l *intLowerer) endFenvRound(previous nyanjit.Value) {
	if l.fenvRound != frontend.FenvDynamic {
		// Restore only rounding so the operation's exception flags survive.
		b := l.b
		b.CallC(callSlot(b, frontend.FenvSetRoundSymbol), previous)
	}
}

func bindFenvRound(library *complexMathLibrary, arch string, functions map[string]uintptr) error {
	get, err := library.resolveFenv(&frontend.IntFunctionDecl{Name: "fegetround", Result: frontend.TargetIntType}, arch)
	if err != nil {
		return err
	}
	set, err := library.resolveFenv(&frontend.IntFunctionDecl{Name: "fesetround", Result: frontend.TargetIntType, Params: []frontend.CType{frontend.TargetIntType}}, arch)
	if err != nil {
		return err
	}
	if get == 0 || set == 0 {
		return fmt.Errorf("constant floating-point rounding is unsupported on %s", arch)
	}
	functions[frontend.FenvGetRoundSymbol] = get
	functions[frontend.FenvSetRoundSymbol] = set
	return nil
}

// N3220 Table 7.1 lists the library calls affected by constant rounding when
// invoked by name. Indirect and parenthesized calls retain dynamic rounding.
func roundedLibraryFunction(decl *frontend.IntFunctionDecl) bool {
	if decl == nil || decl.Internal {
		return false
	}
	name := decl.Name
	switch name {
	case "atof", "strtod", "strtof", "strtold", "strfromd", "strfromf", "strfroml", "wcstod", "wcstof", "wcstold",
		"printf", "fprintf", "snprintf", "sprintf", "vprintf", "vfprintf", "vsnprintf", "vsprintf",
		"scanf", "fscanf", "sscanf", "vscanf", "vfscanf", "vsscanf",
		"wprintf", "fwprintf", "swprintf", "vwprintf", "vfwprintf", "vswprintf",
		"wscanf", "fwscanf", "swscanf", "vwscanf", "vfwscanf", "vswscanf":
		return true
	}
	return roundedMathFamily(name) || roundedMathFamily(strings.TrimSuffix(name, "f")) || roundedMathFamily(strings.TrimSuffix(name, "l"))
}

func roundedMathFamily(name string) bool {
	switch name {
	case "acos", "acospi", "asin", "asinpi", "atan", "atan2", "atan2pi", "atanpi",
		"cos", "cospi", "sin", "sinpi", "tan", "tanpi", "acosh", "asinh", "atanh", "cosh", "sinh", "tanh",
		"exp", "exp10", "exp10m1", "exp2", "exp2m1", "expm1",
		"log", "log10", "log10p1", "log1p", "log2", "log2p1", "logp1", "scalbn", "scalbln", "ldexp",
		"cbrt", "compoundn", "hypot", "pow", "pown", "powr", "rootn", "rsqrt", "sqrt", "erf", "erfc", "lgamma", "tgamma",
		"rint", "nearbyint", "lrint", "llrint", "fdim", "fma", "fadd", "dadd", "fsub", "dsub",
		"fmul", "dmul", "fdiv", "ddiv", "ffma", "dfma", "fsqrt", "dsqrt":
		return true
	}
	return false
}

func (l *intLowerer) callRoundedC(target nyanjit.Value, floats callFloats, rounded bool, args ...nyanjit.Value) nyanjit.Value {
	if rounded {
		defer l.endFenvRound(l.beginFenvRound())
	}
	return l.b.Call(abi.C, target, floats.signature(args), args...)[0]
}

func fenvType(typ frontend.CType) frontend.CType {
	if typ.IsBool() {
		return frontend.TargetBool
	}
	if typ.Enum != nil {
		typ = typ.Enum.Base
	}
	return frontend.CType{Kind: typ.Kind, Width: typ.Width, Rank: typ.Rank, Unsigned: typ.Unsigned, BitPrecise: typ.BitPrecise}
}

func (op fenvOperation) symbol() string {
	return "c:fenv:" + op.operator + ":" + fenvTypeSymbol(op.from) + ":" + fenvTypeSymbol(op.to)
}

func fenvTypeSymbol(typ frontend.CType) string {
	return fmt.Sprintf("%d:%d:%d:%t:%t:%t", typ.Kind, typ.Width, typ.Rank, typ.Unsigned, typ.BitPrecise, typ.IsBool())
}

// NyanJIT treats scalar floating-point instructions as pure. Keep them in
// separate helpers when their exception flags or current rounding mode are
// observable. The opaque calls preserve their placement and side effects.
func (l *intLowerer) callFenv(operator string, from, to frontend.CType, args ...nyanjit.Value) nyanjit.Value {
	l.reject386("floating-point environment access (FENV_ACCESS and rounding pragmas)")
	op := fenvOperation{operator: operator, from: fenvType(from), to: fenvType(to)}
	if l.fenvOps == nil {
		l.fenvOps = make(map[fenvOperation]struct{})
	}
	l.fenvOps[op] = struct{}{}
	l.calls = true
	b := l.b
	switch operator {
	case "+", "-", "*", "/", "cast":
		defer l.endFenvRound(l.beginFenvRound())
	}
	result := b.CallC(callSlot(b, op.symbol()), args...)
	return b.CastUnsigned(result, uint8(to.MachineBits()))
}

func fenvTemplates(target compile.Target, operations map[fenvOperation]struct{}, context compile.Context) ([]intNativeTemplate, error) {
	var templates []intNativeTemplate
	for op := range operations {
		if op.operator == frontend.FltRoundsOperation {
			stub, err := fltRoundsTemplate(target.Architecture(), context, op.symbol())
			if err != nil {
				return nil, err
			}
			templates = append(templates, stub)
			continue
		}
		b := nyanjit.NewBuilder()
		x := b.ParamBits(uint8(op.from.MachineBits()))
		var result nyanjit.Value
		if op.operator == "cast" {
			result = convertValue(b, x, op.from, op.to)
		} else {
			y := b.ParamBits(uint8(op.from.MachineBits()))
			switch op.operator {
			case "+":
				result = b.FAdd(x, y)
			case "-":
				result = b.FSub(x, y)
			case "*":
				result = b.FMul(x, y)
			case "/":
				result = b.FDiv(x, y)
			default:
				comparison, ok := floatComparison(op.operator)
				if !ok {
					return nil, fmt.Errorf("unsupported floating environment operator %q", op.operator)
				}
				result = b.PredicateValue(b.FComparePredicate(x, comparison, y), uint8(op.to.MachineBits()))
			}
		}
		b.Return(result)
		body, err := b.Finish()
		if err != nil {
			return nil, err
		}
		config := compile.Func{
			ABI: abi.C, Context: context,
			Stack: compile.StackPolicy{Practice: abi.StackPlatform, BytesAvailable: 4096},
		}
		stub, err := compileIntTemplate(target, loweredIntFunction{program: body}, config, op.symbol())
		if err != nil {
			return nil, fmt.Errorf("generate floating environment operation %q: %w", op.operator, err)
		}
		templates = append(templates, stub)
	}
	sort.Slice(templates, func(i, j int) bool { return templates[i].name < templates[j].name })
	return templates, nil
}

func (l *intLowerer) zeroPredicate(value nyanjit.Value, typ frontend.CType) nyanjit.Predicate {
	b := l.b
	if l.fenvAccess {
		if typ.IsComplex() {
			component := typ.ComplexComponent()
			real := l.complexPart(value, component, false)
			imag := l.complexPart(value, component, true)
			realZero := b.PredicateValue(l.zeroPredicate(real, component), 8)
			imagZero := b.PredicateValue(l.zeroPredicate(imag, component), 8)
			return b.IsZero(b.And(realZero, imagZero)).Not()
		}
		if typ.IsFloating() && !typ.IsLongDouble() {
			zero := b.ConstBits(uint8(typ.MachineBits()), 0)
			return b.IsZero(l.callFenv("==", typ, frontend.TargetBool, value, zero)).Not()
		}
		if typ.IsLongDouble() {
			equal := l.compareLongDouble("==", frontend.TargetBool, value, l.zeroReal(typ))
			return b.IsZero(equal).Not()
		}
	}
	return zeroPredicate(b, value, typ)
}

func (l *intLowerer) raiseInvalidIf(condition nyanjit.Value) {
	b := l.b
	done := b.NewLabel()
	b.Branch(b.IsZero(condition), done)
	zero := b.ConstBits(64, 0)
	// Floating 0/0 raises invalid without changing the rounding mode.
	l.callFenv("/", frontend.TargetDouble, frontend.TargetDouble, zero, zero)
	b.Jump(done)
	b.Bind(done)
}

func realNaN(b *nyanjit.Builder, value nyanjit.Value, typ frontend.CType) nyanjit.Value {
	width := uint8(typ.MachineBits())
	magnitude, infinity := uint64(0x7fffffffffffffff), uint64(0x7ff0000000000000)
	if width == 32 {
		magnitude, infinity = 0x7fffffff, 0x7f800000
	}
	abs := b.And(value, b.ConstBits(width, magnitude))
	return b.PredicateValue(b.Compare(abs, ir.BranchAbove, b.ConstBits(width, infinity)), 8)
}
