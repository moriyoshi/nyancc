package frontend

import (
	"math/bits"
	"strings"
)

// GNU compiler built-ins (-std=gnu23 only; docs/IMPLEMENTATION_DEFINED.md,
// "GNU built-ins"). A built-in is recognised where the parser reads a unary
// expression (unary calls gnuBuiltin): in strict C23 the same names are
// ordinary unknown identifiers. Most of them are rewritten here into
// expressions the lowering already knows (casts, literals, assignments, the
// atomic and checked-integer operations); the bit counting, byte swapping and
// frame queries become one "gnu_builtin" expression, lowered by
// lower_gnu_builtin.go. Whatever has constant operands and a constant result
// in gcc (clz, ctz, popcount, bswap, constant_p, choose_expr,
// types_compatible_p, offsetof, inf, nan) is folded here into a literal, so
// it is an integer or arithmetic constant expression.

// gnuBuiltinNames is every name __has_builtin answers 1 for in GNU mode. The
// parser dispatches through the same groups, so the two cannot disagree.
var gnuBuiltinNames = map[string]bool{}

var (
	gnuMiscBuiltins = []string{
		"expect", "expect_with_probability", "unreachable", "trap", "assume_aligned",
		"prefetch", "constant_p", "choose_expr", "types_compatible_p", "offsetof",
		"object_size", "bswap16", "bswap32", "bswap64", "frame_address", "return_address",
		"va_start", "va_arg", "va_end", "va_copy",
		"add_overflow", "sub_overflow", "mul_overflow",
		"add_overflow_p", "sub_overflow_p", "mul_overflow_p",
		"isnan", "isinf", "isfinite", "isnormal", "isinf_sign", "signbit", "signbitf", "signbitl",
		"fpclassify", "isgreater", "isgreaterequal", "isless", "islessequal", "islessgreater", "isunordered",
		"huge_val", "huge_valf", "huge_vall", "inf", "inff", "infl",
		"nan", "nanf", "nanl", "nans", "nansf", "nansl",
	}
	gnuBitBuiltinBases = []string{"clz", "ctz", "popcount", "parity", "ffs", "clrsb"}
	gnuAtomicNames     = []string{
		"load_n", "load", "store_n", "store", "exchange_n", "exchange",
		"compare_exchange_n", "compare_exchange",
		"add_fetch", "sub_fetch", "and_fetch", "or_fetch", "xor_fetch", "nand_fetch",
		"fetch_add", "fetch_sub", "fetch_and", "fetch_or", "fetch_xor", "fetch_nand",
		"test_and_set", "clear", "thread_fence", "signal_fence", "always_lock_free", "is_lock_free",
	}
	gnuSyncNames = []string{
		"fetch_and_add", "fetch_and_sub", "fetch_and_or", "fetch_and_and", "fetch_and_xor", "fetch_and_nand",
		"add_and_fetch", "sub_and_fetch", "or_and_fetch", "and_and_fetch", "xor_and_fetch", "nand_and_fetch",
		"bool_compare_and_swap", "val_compare_and_swap", "lock_test_and_set", "lock_release", "synchronize",
	}
)

func init() {
	for _, n := range gnuMiscBuiltins {
		gnuBuiltinNames["__builtin_"+n] = true
	}
	for _, base := range gnuBitBuiltinBases {
		for _, suffix := range []string{"", "l", "ll"} {
			gnuBuiltinNames["__builtin_"+base+suffix] = true
		}
	}
	for _, kind := range []string{"s", "u"} {
		for _, op := range []string{"add", "sub", "mul"} {
			for _, suffix := range []string{"", "l", "ll"} {
				gnuBuiltinNames["__builtin_"+kind+op+suffix+"_overflow"] = true
			}
		}
	}
	for _, n := range gnuAtomicNames {
		gnuBuiltinNames["__atomic_"+n] = true
	}
	for _, n := range gnuSyncNames {
		gnuBuiltinNames["__sync_"+n] = true
	}
	for name := range gnuLibraryBuiltins {
		gnuBuiltinNames["__builtin_"+name] = true
	}
	gnuBuiltinNames["__builtin_va_list"] = true
}

// HasBuiltin reports what __has_builtin answers for name: the GNU built-ins
// exist only under -std=gnu23, plus alloca whose built-in spellings are GNU
// too.
func hasBuiltin(name string, gnu bool) bool {
	if !gnu {
		return false
	}
	if gnuBuiltinNames[name] {
		return true
	}
	switch name {
	case "__builtin_alloca", "__builtin_alloca_with_align", "__builtin_alloca_with_align_and_max":
		return true
	}
	return false
}

// gnuTokenAlias maps the built-in spellings that are the very same construct
// as an internal token, so the existing parsing handles them unchanged.
var gnuTokenAlias = map[string]string{
	"__builtin_va_list": "__nyancc_va_list", "__builtin_va_start": "__nyancc_va_start",
	"__builtin_va_arg": "__nyancc_va_arg", "__builtin_va_end": "__nyancc_va_end",
	"__builtin_va_copy": "__nyancc_va_copy", "__builtin_offsetof": "__nyancc_offsetof",
	"__builtin_huge_val": "__nyancc_inf", "__builtin_huge_valf": "__nyancc_inff", "__builtin_huge_vall": "__nyancc_infl",
	"__builtin_inf": "__nyancc_inf", "__builtin_inff": "__nyancc_inff", "__builtin_infl": "__nyancc_infl",
}

// gnuLibraryBuiltins maps the built-ins that are the library function of the
// same name to its prototype: result, ':', parameters ('...' last for a
// variadic one). Letters: v void, i int, l long, L long long, z size_t,
// d double, f float, p void *, P const void *, s char *, S const char *.
var gnuLibraryBuiltins = map[string]string{
	"memcpy": "p:pPz", "memmove": "p:pPz", "memset": "p:piz", "memcmp": "i:PPz", "memchr": "p:Piz",
	"strlen": "z:S", "strcmp": "i:SS", "strncmp": "i:SSz", "strcpy": "s:sS", "strncpy": "s:sSz",
	"strcat": "s:sS", "strncat": "s:sSz", "strchr": "s:Si", "strrchr": "s:Si", "strstr": "s:SS",
	"abort": "v:", "exit": "v:i", "_exit": "v:i", "printf": "i:S...", "puts": "i:S", "putchar": "i:i",
	"malloc": "p:z", "free": "v:p", "calloc": "p:zz", "realloc": "p:pz",
	"abs": "i:i", "labs": "l:l", "llabs": "L:L",
	"fabs": "d:d", "fabsf": "f:f", "sqrt": "d:d", "sqrtf": "f:f", "floor": "d:d", "floorf": "f:f",
	"ceil": "d:d", "ceilf": "f:f", "trunc": "d:d", "truncf": "f:f", "round": "d:d", "roundf": "f:f",
	"sin": "d:d", "sinf": "f:f", "cos": "d:d", "cosf": "f:f", "exp": "d:d", "expf": "f:f",
	"log": "d:d", "logf": "f:f", "pow": "d:dd", "powf": "f:ff", "fmod": "d:dd", "fmodf": "f:ff",
	"copysign": "d:dd", "copysignf": "f:ff", "fmin": "d:dd", "fmax": "d:dd",
}

func (p *intParser) libraryBuiltinType(c byte) CType {
	switch c {
	case 'v':
		return TargetVoid
	case 'i':
		return TargetIntType
	case 'l':
		return p.target.Long()
	case 'L':
		return p.target.LongLong()
	case 'z':
		return p.target.SizeType()
	case 'd':
		return p.target.Double()
	case 'f':
		return TargetFloat
	case 'p':
		return p.target.PointerTo(TargetVoid)
	case 'P':
		void := TargetVoid
		void.Qual = CConst
		return p.target.PointerTo(void)
	case 's':
		return p.target.PointerTo(TargetPlainChar(p.target))
	case 'S':
		char := TargetPlainChar(p.target)
		char.Qual = CConst
		return p.target.PointerTo(char)
	}
	panic("bad built-in prototype letter")
}

// libraryBuiltin declares the library function name on first use and returns
// it (nil when it has no built-in prototype).
func (p *intParser) libraryBuiltin(name string, pos SourcePosition) *IntFunctionDecl {
	if decl := p.functions[name]; decl != nil {
		return decl
	}
	proto, ok := gnuLibraryBuiltins[name]
	if !ok {
		return nil
	}
	result, params, _ := strings.Cut(proto, ":")
	decl := &IntFunctionDecl{Name: name, Pos: pos, Result: p.libraryBuiltinType(result[0]), Noreturn: name == "abort" || name == "exit" || name == "_exit"}
	if strings.HasSuffix(params, "...") {
		decl.Variadic = true
		params = strings.TrimSuffix(params, "...")
	}
	for i := 0; i < len(params); i++ {
		decl.Params = append(decl.Params, p.libraryBuiltinType(params[i]))
	}
	p.functions[name] = decl
	p.linkedFunctions[name] = decl
	p.blockFunctions = append(p.blockFunctions, decl)
	return decl
}

func isGNUBuiltinPrefix(name string) bool {
	return strings.HasPrefix(name, "__builtin_") || strings.HasPrefix(name, "__atomic_") || strings.HasPrefix(name, "__sync_")
}

func intLiteralExpr(typ CType, value uint64) *IntExpression {
	return &IntExpression{Op: "literal", Typ: typ, Literal: value & IntMask(typ.Width)}
}

func castExpr(typ CType, e *IntExpression) *IntExpression {
	return &IntExpression{Op: "cast", Typ: typ, Left: e}
}

// builtinArguments parses the parenthesised, comma separated assignment
// expressions of a built-in call; the name has been consumed.
func (p *intParser) builtinArguments(name string, pos SourcePosition) ([]*IntExpression, error) {
	if p.peek() != "(" {
		return nil, pos.Errorf("%s is a built-in; its address cannot be taken", name)
	}
	p.at++
	var args []*IntExpression
	if p.peek() != ")" {
		for {
			arg, err := p.expression(1)
			if err != nil {
				return nil, err
			}
			args = append(args, p.decay(arg))
			if p.peek() != "," {
				break
			}
			p.at++
		}
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	return args, nil
}

// gnuBuiltin parses a GNU built-in at the current identifier. ok is false
// when the identifier is not one (the caller goes on with an ordinary
// identifier).
func (p *intParser) gnuBuiltin() (e *IntExpression, ok bool, err error) {
	if p.at >= len(p.tokens) || p.tokens[p.at].Kind != ppIdentifier {
		return nil, false, nil
	}
	name := p.tokens[p.at].Text
	pos := p.Position()
	if alias, found := gnuTokenAlias[name]; found {
		p.tokens[p.at].Text = alias
		return nil, false, nil
	}
	if strings.HasPrefix(name, "__atomic_") || strings.HasPrefix(name, "__sync_") {
		if !gnuBuiltinNames[name] {
			return nil, false, nil
		}
		p.at++
		e, err = p.gnuAtomicBuiltin(name, pos)
		if err != nil {
			return nil, true, err
		}
		e, err = p.postfixTail(e)
		return e, true, err
	}
	if !strings.HasPrefix(name, "__builtin_") {
		return nil, false, nil
	}
	short := strings.TrimPrefix(name, "__builtin_")
	switch short {
	case "types_compatible_p":
		p.at++
		e, err = p.typesCompatible(name, pos)
	case "nan", "nanf", "nanl", "nans", "nansf", "nansl":
		p.at++
		e, err = p.nanBuiltin(name, short, pos)
	case "alloca", "alloca_with_align", "alloca_with_align_and_max":
		return nil, false, nil
	default:
		if !gnuBuiltinNames[name] {
			return nil, false, nil
		}
		if _, library := gnuLibraryBuiltins[short]; library {
			// The library function itself: declare it on demand, then parse
			// the call as usual.
			decl := p.libraryBuiltin(short, pos)
			if decl == nil {
				return nil, false, nil
			}
			p.tokens[p.at].Text = short
			return nil, false, nil
		}
		p.at++
		var args []*IntExpression
		args, err = p.builtinArguments(name, pos)
		if err != nil {
			return nil, true, err
		}
		e, err = p.gnuPlainBuiltin(name, short, args, pos)
	}
	if err != nil {
		return nil, true, err
	}
	e, err = p.postfixTail(e)
	return e, true, err
}

// typesCompatible is __builtin_types_compatible_p(type1, type2): top-level
// qualifiers are ignored; the result is the integer constant 1 or 0.
func (p *intParser) typesCompatible(name string, pos SourcePosition) (*IntExpression, error) {
	if err := p.expect("("); err != nil {
		return nil, err
	}
	var types [2]CType
	for i := range types {
		if i > 0 {
			if err := p.expect(","); err != nil {
				return nil, err
			}
		}
		base, err := p.objectType()
		if err != nil {
			return nil, err
		}
		declared, _, typ, err := p.declarator(base, true)
		if err != nil {
			return nil, err
		}
		if declared != "" {
			return nil, pos.Errorf("%s requires type names", name)
		}
		types[i] = typ.Unqualified()
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	same := uint64(0)
	if CompatibleCType(types[0], types[1]) {
		same = 1
	}
	return intLiteralExpr(TargetIntType, same), nil
}

// nanBuiltin is __builtin_nan("") and relatives; a nonempty payload string is
// accepted but the canonical quiet or signaling NaN is produced (documented).
func (p *intParser) nanBuiltin(name, short string, pos SourcePosition) (*IntExpression, error) {
	if err := p.expect("("); err != nil {
		return nil, err
	}
	arg, err := p.expression(1)
	if err != nil {
		return nil, err
	}
	if err := p.expect(")"); err != nil {
		return nil, err
	}
	if arg = p.decay(arg); !arg.Typ.IsPointer() {
		return nil, pos.Errorf("%s requires a string argument", name)
	}
	typ, kind := p.target.Double(), floatingQuietNaN
	if strings.HasPrefix(short, "nans") {
		kind = floatingSignalingNaN
	}
	switch short[len(short)-1] {
	case 'f':
		typ = TargetFloat
	case 'l':
		if _, err := targetLongDoublePrecision(p.target); err != nil {
			return nil, pos.Errorf("%v", err)
		}
		typ = LongDoubleType(p.target)
	}
	return scalarConstantExpr(wideArithmeticValue{typ: typ, bits: specialFloatBits(typ, kind)}), nil
}

// constantInt folds an integer constant operand; ok is false when it is not
// constant.
func constantInt(e *IntExpression) (uint64, bool) {
	if e == nil || !e.Typ.IsInteger() {
		return 0, false
	}
	value, err := EvaluateIntConstant(e)
	return value, err == nil
}

// bitBuiltinSuffix splits "clzll" into ("clz", "ll").
func bitBuiltinSplit(short string) (base, suffix string, ok bool) {
	for _, b := range gnuBitBuiltinBases {
		if rest, found := strings.CutPrefix(short, b); found && (rest == "" || rest == "l" || rest == "ll") {
			return b, rest, true
		}
	}
	return "", "", false
}

// foldBitBuiltin computes a bit counting built-in on the width-bit value v
// (gcc leaves clz and ctz of 0 undefined; here they are the width).
func foldBitBuiltin(base string, v uint64, width int) uint64 {
	v &= IntMask(width)
	switch base {
	case "clz":
		return uint64(width - bits.Len64(v))
	case "ctz":
		if v == 0 {
			return uint64(width)
		}
		return uint64(bits.TrailingZeros64(v))
	case "popcount":
		return uint64(bits.OnesCount64(v))
	case "parity":
		return uint64(bits.OnesCount64(v) & 1)
	case "ffs":
		if v == 0 {
			return 0
		}
		return uint64(bits.TrailingZeros64(v)) + 1
	case "clrsb":
		sign := (v >> (width - 1)) & 1
		if sign != 0 {
			v = ^v & IntMask(width)
		}
		return uint64(width-bits.Len64(v)) - 1
	}
	panic("bad bit builtin")
}

func (p *intParser) wantArgs(name string, args []*IntExpression, pos SourcePosition, counts ...int) error {
	for _, n := range counts {
		if len(args) == n {
			return nil
		}
	}
	return pos.Errorf("%s: wrong number of arguments (%d)", name, len(args))
}

func (p *intParser) wantInteger(name string, arg *IntExpression, pos SourcePosition) error {
	if !arg.Typ.IsInteger() {
		return pos.Errorf("%s requires an integer argument", name)
	}
	return nil
}

// gnuPlainBuiltin implements the built-ins whose arguments are ordinary
// expressions.
func (p *intParser) gnuPlainBuiltin(name, short string, args []*IntExpression, pos SourcePosition) (*IntExpression, error) {
	if base, suffix, ok := bitBuiltinSplit(short); ok {
		if err := p.wantArgs(name, args, pos, 1); err != nil {
			return nil, err
		}
		if err := p.wantInteger(name, args[0], pos); err != nil {
			return nil, err
		}
		argType := map[string]CType{"": TargetUInt, "l": p.target.ULong(), "ll": p.target.ULongLong()}[suffix]
		if base == "ffs" || base == "clrsb" {
			argType = map[string]CType{"": TargetIntType, "l": p.target.Long(), "ll": p.target.LongLong()}[suffix]
		}
		arg := castExpr(argType, args[0])
		if value, ok := constantInt(arg); ok {
			return intLiteralExpr(TargetIntType, foldBitBuiltin(base, value, argType.Width)), nil
		}
		return &IntExpression{Op: "gnu_builtin", Operation: base, Typ: TargetIntType, Left: arg}, nil
	}
	switch short {
	case "bswap16", "bswap32", "bswap64":
		if err := p.wantArgs(name, args, pos, 1); err != nil {
			return nil, err
		}
		if err := p.wantInteger(name, args[0], pos); err != nil {
			return nil, err
		}
		typ := map[string]CType{"bswap16": TargetUShort, "bswap32": TargetUInt, "bswap64": p.target.UInt64Type()}[short]
		arg := castExpr(typ, args[0])
		if value, ok := constantInt(arg); ok {
			switch typ.Width {
			case 16:
				value = uint64(bits.ReverseBytes16(uint16(value)))
			case 32:
				value = uint64(bits.ReverseBytes32(uint32(value)))
			default:
				value = bits.ReverseBytes64(value)
			}
			return intLiteralExpr(typ, value), nil
		}
		return &IntExpression{Op: "gnu_builtin", Operation: "bswap", Typ: typ, Left: arg}, nil
	case "expect", "expect_with_probability":
		want := 2
		if short != "expect" {
			want = 3
		}
		if err := p.wantArgs(name, args, pos, want); err != nil {
			return nil, err
		}
		if !args[0].Typ.IsInteger() && !args[0].Typ.IsPointer() {
			return nil, pos.Errorf("%s requires an integer or pointer argument", name)
		}
		value := castExpr(p.target.Long(), args[0])
		// The hint has no effect; it is still evaluated unless it is constant.
		if _, constant := constantInt(args[1]); !constant && args[1].Typ.IsInteger() {
			return &IntExpression{Op: ",", Typ: p.target.Long(), Left: castExpr(TargetVoid, args[1]), Right: value}, nil
		}
		return value, nil
	case "unreachable", "trap":
		if err := p.wantArgs(name, args, pos, 0); err != nil {
			return nil, err
		}
		return p.trapExpression(short == "unreachable", pos), nil
	case "assume_aligned":
		if len(args) < 2 || len(args) > 3 || !args[0].Typ.IsPointer() {
			return nil, pos.Errorf("%s requires a pointer and an alignment", name)
		}
		for _, arg := range args[1:] {
			if err := p.wantInteger(name, arg, pos); err != nil {
				return nil, err
			}
		}
		return castExpr(p.target.PointerTo(TargetVoid), args[0]), nil
	case "prefetch":
		if len(args) < 1 || len(args) > 3 || !args[0].Typ.IsPointer() && !args[0].Typ.IsInteger() {
			return nil, pos.Errorf("%s requires an address", name)
		}
		return castExpr(TargetVoid, args[0]), nil
	case "constant_p":
		if err := p.wantArgs(name, args, pos, 1); err != nil {
			return nil, err
		}
		constant := uint64(0)
		arg := args[0]
		switch {
		case arg.Op == "decay" && arg.Left != nil && arg.Left.Op == "string":
			constant = 1
		case arg.Typ.IsInteger():
			if _, ok := constantInt(arg); ok {
				constant = 1
			}
		case arg.Typ.IsFloating():
			if _, err := EvaluateArithmeticConstant(arg); err == nil {
				constant = 1
			}
		}
		return intLiteralExpr(TargetIntType, constant), nil
	case "choose_expr":
		if err := p.wantArgs(name, args, pos, 3); err != nil {
			return nil, err
		}
		condition, ok := constantInt(args[0])
		if !ok {
			return nil, pos.Errorf("%s requires an integer constant expression as its first argument", name)
		}
		if condition != 0 {
			return args[1], nil
		}
		return args[2], nil
	case "object_size":
		if err := p.wantArgs(name, args, pos, 2); err != nil {
			return nil, err
		}
		kind, ok := constantInt(args[1])
		if !ok || kind > 3 || !args[0].Typ.IsPointer() {
			return nil, pos.Errorf("%s requires a pointer and a constant type 0 to 3", name)
		}
		// The size of the pointed-to object is not tracked: gcc's answer for
		// an unknown object, (size_t)-1 for types 0 and 1, 0 for 2 and 3.
		if kind >= 2 {
			return intLiteralExpr(p.target.ULong(), 0), nil
		}
		return intLiteralExpr(p.target.ULong(), ^uint64(0)), nil
	case "frame_address", "return_address":
		if err := p.wantArgs(name, args, pos, 1); err != nil {
			return nil, err
		}
		level, ok := constantInt(args[0])
		if !ok {
			return nil, pos.Errorf("%s requires a constant level", name)
		}
		voidPointer := p.target.PointerTo(TargetVoid)
		if level != 0 {
			// Only the current frame is known; outer frames read as null.
			return castExpr(voidPointer, intLiteralExpr(p.target.ULong(), 0)), nil
		}
		return &IntExpression{Op: "gnu_builtin", Operation: short, Typ: voidPointer}, nil
	case "add_overflow", "sub_overflow", "mul_overflow", "add_overflow_p", "sub_overflow_p", "mul_overflow_p":
		return p.overflowBuiltin(name, short, args, pos)
	}
	if kind, op, typ, ok := typedOverflowName(short, p.target); ok {
		_ = kind
		if err := p.wantArgs(name, args, pos, 3); err != nil {
			return nil, err
		}
		for i := 0; i < 2; i++ {
			if err := p.wantInteger(name, args[i], pos); err != nil {
				return nil, err
			}
			args[i] = castExpr(typ, args[i])
		}
		if !args[2].Typ.IsPointer() || !CompatibleCType(args[2].Typ.Elem.Unqualified(), typ) {
			return nil, pos.Errorf("%s requires a pointer to %s as its last argument", name, typ.Name)
		}
		return p.overflowBuiltin(name, op+"_overflow", args, pos)
	}
	return p.floatBuiltin(name, short, args, pos)
}

// typedOverflowName parses __builtin_saddl_overflow and relatives.
func typedOverflowName(short string, target Target) (kind, op string, typ CType, ok bool) {
	rest, found := strings.CutSuffix(short, "_overflow")
	if !found || len(rest) < 4 {
		return
	}
	kind = rest[:1]
	if kind != "s" && kind != "u" {
		return
	}
	op, suffix := rest[1:4], rest[4:]
	if op != "add" && op != "sub" && op != "mul" {
		return
	}
	signed := map[string]CType{"": TargetIntType, "l": target.Long(), "ll": target.LongLong()}
	unsigned := map[string]CType{"": TargetUInt, "l": target.ULong(), "ll": target.ULongLong()}
	table := signed
	if kind == "u" {
		table = unsigned
	}
	typ, ok = table[suffix]
	return
}

// overflowBuiltin is __builtin_add_overflow(a, b, *res) and the _p form
// (a, b, value of the result type). The result is the checked_integer
// expression of <stdckdint.h> with gcc's operand order and, for any integer
// types including char, bool and enumerations.
func (p *intParser) overflowBuiltin(name, short string, args []*IntExpression, pos SourcePosition) (*IntExpression, error) {
	if err := p.wantArgs(name, args, pos, 3); err != nil {
		return nil, err
	}
	op := map[string]string{"add": "+", "sub": "-", "mul": "*"}[short[:3]]
	for i := 0; i < 2; i++ {
		if err := p.wantInteger(name, args[i], pos); err != nil {
			return nil, err
		}
	}
	if strings.HasSuffix(short, "_p") {
		if err := p.wantInteger(name, args[2], pos); err != nil {
			return nil, err
		}
		typ := args[2].Typ.Unqualified()
		if typ.IsBool() || typ.Enum != nil {
			return nil, pos.Errorf("%s: the result type must be an integer type other than bool or an enumeration", name)
		}
		// No store: Literal 1 marks the form; the destination only carries
		// the result type.
		null := castExpr(p.target.PointerTo(typ), intLiteralExpr(p.target.ULong(), 0))
		return &IntExpression{Op: "checked_integer", Operation: op, Typ: TargetBool, Literal: 1,
			Left: null, Right: args[0], Otherwise: args[1]}, nil
	}
	if !args[2].Typ.IsPointer() || !args[2].Typ.Elem.IsInteger() || args[2].Typ.Elem.IsBool() || !args[2].Typ.Elem.isModifiable() {
		return nil, pos.Errorf("%s requires a pointer to a modifiable integer object other than bool as its last argument", name)
	}
	return &IntExpression{Op: "checked_integer", Operation: op, Typ: TargetBool,
		Left: args[2], Right: args[0], Otherwise: args[1]}, nil
}

// trapExpression is __builtin_trap and __builtin_unreachable. A hosted
// program calls abort (SIGABRT rather than gcc's SIGILL); otherwise trap
// stores through a null volatile pointer, and reaching an unreachable point
// (undefined) does nothing.
func (p *intParser) trapExpression(unreachable bool, pos SourcePosition) *IntExpression {
	if p.hosted {
		if decl := p.libraryBuiltin("abort", pos); decl != nil {
			return &IntExpression{Op: "call", Typ: TargetVoid, Callee: decl, DirectCall: true}
		}
	}
	if unreachable {
		return castExpr(TargetVoid, intLiteralExpr(TargetIntType, 0))
	}
	volatileInt := TargetIntType
	volatileInt.Qual = CVolatile
	target := &IntExpression{Op: "deref", Typ: volatileInt, Left: castExpr(p.target.PointerTo(volatileInt), intLiteralExpr(p.target.ULong(), 0))}
	return castExpr(TargetVoid, &IntExpression{Op: "=", Typ: TargetIntType, Left: target, Right: intLiteralExpr(TargetIntType, 0)})
}

// floatBuiltin reports an unknown built-in of the table (the float
// classification built-ins are macros of the predefined set, so only
// undefined names get here).
func (p *intParser) floatBuiltin(name, short string, args []*IntExpression, pos SourcePosition) (*IntExpression, error) {
	return nil, pos.Errorf("built-in %s is not supported", name)
}
