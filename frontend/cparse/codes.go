package cparse

import "regexp"

// A Code is the stable identifier of a class of diagnostics ("E0301"). The
// text of a message changes between releases; its code does not. Codes are
// assigned by the table below: the first rule whose pattern matches the
// message text wins, and a message no rule matches gets CodeUnclassified (for
// an error) or CodeUnclassifiedWarning. Rules are added over time, never
// renumbered; a new rule may take messages from the generic code.
//
// The number is structured: E01xx lexical, E02xx preprocessor, E03xx
// declarations, E04xx types, E05xx expressions, E06xx statements, E07xx
// constant expressions and initializers, E08xx attributes and extensions,
// E09xx limits, E0Fxx internal errors; W warnings follow the -W names.
const (
	CodeUnclassified        = "E0001"
	CodeUnclassifiedWarning = "W0001"
	CodeInternalError       = "E0F01"
)

// CodeRule maps messages to a code.
type CodeRule struct {
	Code string
	// Name is a short slug for the class ("redefinition").
	Name string
	// Pattern is a regular expression (Go syntax) matched against the
	// message text without its position and without the "integer function: "
	// prefix some messages carry.
	Pattern string
	// Example is a real message that the rule must classify (tested).
	Example string
	re      *regexp.Regexp
}

var errorRules = []CodeRule{
	{"E0101", "unterminated-construct", `^unterminated (literal|block comment|comment|string|character|attribute|macro parameter list|__VA_OPT__)`, "unterminated block comment", nil},
	{"E0102", "invalid-source-character", `invalid UTF-8|unsupported source character|invalid universal character|not in NFC|form feed or vertical tab|backslash`, "invalid UTF-8 source character", nil},
	{"E0103", "invalid-literal", `^invalid (string literal|floating constant|or out of range|long double constant|character)|floating constant is|integer constant is out of range|invalid .* literal|character constant|literal`, "invalid floating constant", nil},
	{"E0201", "include", `#include|include file|include search|include depth|source path|header name|in included file`, `include file "x.h" not found`, nil},
	{"E0204", "error-directive", `^#error`, "#error stop", nil},
	{"E0205", "embed", `embed|^resource|resource path|resource query`, `embed resource "x" not found`, nil},
	{"E0206", "pragma", `pragma|_Pragma|STDC`, "invalid STDC pragma", nil},
	{"E0203", "conditional-directive", `conditional group|#else|#endif|#elif|preprocessing expression|expected a macro name after defined|defined is|defined cannot|__has_include|#if`, "unterminated conditional group", nil},
	{"E0202", "macro", `macro|__VA_|'##'|object-like|unterminated invocation|expected operands for|stringif`, `macro "F" expects 2 arguments, got 1`, nil},
	{"E0207", "directive", `preprocessing directive|#line|#undef|#define|#include_next|directive`, "unsupported preprocessing directive #foo", nil},
	{"E0901", "nesting-too-deep", `nesting is too deep|too many derived types`, "nesting is too deep (more than 10000 levels)", nil},
	{"E0902", "limit-exceeded", `too large|larger than|too many preprocessing tokens|exceeds target limits|static storage is too large|more than \d+`, "too many preprocessing tokens (more than 10)", nil},
	{"E0703", "static-assertion", `static assertion|static_assert`, "static assertion failed: boom", nil},
	{"E0704", "constexpr", `constexpr`, "constexpr requires a complete object type", nil},
	{"E0802", "go-abi", `go_abi|extern "Go"|Go call|Go-ABI|Go function`, `extern "Go" requires a function declaration`, nil},
	{"E0803", "unwind-or-jump", `setjmp|longjmp|unwind|cleanup|defer|returns twice|raise|async-signal|signal`, "cleanup argument: x", nil},
	{"E0801", "attribute", `attribute|nodiscard|noreturn|deprecated`, "unknown standard attribute \"x\"", nil},
	{"E0301", "conflicting-declaration", `^conflicting |previously declared as|redeclaration|declared with a different|has a different kind|incompatible redeclaration|different members`, `conflicting declaration of "x"`, nil},
	{"E0302", "redefinition", `^duplicate (definition|local|parameter|enumerator|record member|label|macro|case|default)|duplicate definition`, `duplicate definition of function "f"`, nil},
	{"E0404", "invalid-enum", `enum`, `unknown enum tag "E"`, nil},
	{"E0303", "undeclared-entity", `^undefined |unknown identifier|unresolved|^unknown |record has no member|goto to undefined|is not visible`, `undefined function "f"`, nil},
	{"E0304", "invalid-specifiers", `specifier|storage class|type specifiers|^duplicate (auto|signed|unsigned|thread_local|constexpr|static)`, "multiple storage classes", nil},
	{"E0306", "definition-or-linkage", `tentative|inline|linkage|must be defined|storage duration|thread_local|thread-local`, `internal tentative object "x" has incomplete type`, nil},
	{"E0401", "incomplete-type", `incomplete|requires a complete`, "static object has incomplete type", nil},
	{"E0402", "invalid-array", `array|bound|variable length|variably modified|VLA`, "expected positive integer array bound", nil},
	{"E0403", "invalid-record", `record|member|bit-field|flexible|offsetof|union`, `invalid bit-field "x"`, nil},
	{"E0406", "alignment", `alignment|aligned`, "unsupported alignment", nil},
	{"E0405", "unsupported-type", `unsupported .*type|long double|_BitInt|_Atomic|atomic type|complex|decimal float|va_list is unsupported|nullptr`, "decimal floating types are unsupported", nil},
	{"E0505", "generic-selection", `generic`, "no generic association matches controlling type", nil},
	{"E0506", "builtin", `built-in|__builtin|va_arg|va_start|va_list|variadic|checked arithmetic|memory order|atomic`, "va_start requires a variadic function", nil},
	{"E0502", "call", `argument|function expects|expects .* arguments|too many arguments`, "function expects 2 arguments, got 1", nil},
	{"E0602", "return", `return`, "void function cannot return a value", nil},
	{"E0601", "jump", `break|continue|goto|fallthrough|switch|case |default|label`, "continue outside a loop", nil},
	{"E0603", "condition", `condition must|scalar condition`, "if condition must have scalar type", nil},
	{"E0701", "constant-expression", `constant expression|constant is|division by zero|constant shift|overflow|outside the range|static address|static initializer|constant record`, "expected an integer constant expression", nil},
	{"E0702", "initializer", `initializer|string literal too long|excess|designator`, "excess aggregate initializer elements", nil},
	{"E0305", "invalid-declarator", `declarator|declaration requires|typedef|void parameter|parameter|object cannot have void|function definition|function specifier`, "declaration requires a declarator", nil},
	{"E0501", "invalid-operands", `operator|operand|requires (a |an )?(scalar|integer|arithmetic|pointer|modifiable|real)|incompatible|invalid cast|conversion|arithmetic|dereference|subscript|lvalue|logical|update|invalid value`, "operator + requires arithmetic operands", nil},
	{"E0504", "syntax-error", `^expected |^unexpected |expected$`, `expected ";", got "}"`, nil},
}

var warningRules = []CodeRule{
	{"W0101", WarnCpp, `#warning`, "#warning careful", nil},
	{"W0102", WarnDeprecated, `is deprecated`, "'f' is deprecated", nil},
	{"W0103", WarnUnusedResult, `attribute nodiscard`, "ignoring return value of 'f', declared with attribute nodiscard", nil},
	{"W0104", WarnBackslashNewlineEOF, `backslash-newline at end of file`, "backslash-newline at end of file", nil},
	{"W0105", WarnPragmas, `#pragma pack|malformed #pragma|pragma`, "malformed #pragma foo", nil},
	{"W0106", WarnNyanccExtension, `is a Nyancc extension`, "x is a Nyancc extension", nil},
	{"W0107", WarnTryUnreachable, `no catch clause can ever run`, "no catch clause can ever run", nil},
	{"W0108", WarnFunctionPointerToVoid, `conversion between a function pointer and 'void \*'`, "conversion between a function pointer and 'void *'", nil},
}

func init() {
	for _, rules := range [][]CodeRule{errorRules, warningRules} {
		for i := range rules {
			rules[i].re = regexp.MustCompile(rules[i].Pattern)
		}
	}
}

// Codes returns the code table: the error rules in the order they are tried,
// then the warning rules. The slice is a copy.
func Codes() []CodeRule {
	out := make([]CodeRule, 0, len(errorRules)+len(warningRules)+3)
	for _, r := range errorRules {
		r.re = nil
		out = append(out, r)
	}
	for _, r := range warningRules {
		r.re = nil
		out = append(out, r)
	}
	out = append(out,
		CodeRule{Code: CodeUnclassified, Name: "unclassified", Pattern: "(any other error)"},
		CodeRule{Code: CodeUnclassifiedWarning, Name: "unclassified-warning", Pattern: "(any other warning)"},
		CodeRule{Code: CodeInternalError, Name: "internal-error", Pattern: "(a panic inside the front end)"})
	return out
}

// CodeOf returns the code for an error message (text only, no position).
func CodeOf(message string) string {
	for _, r := range errorRules {
		if r.re.MatchString(message) {
			return r.Code
		}
	}
	return CodeUnclassified
}

// WarningCodeOf returns the code for a warning message.
func WarningCodeOf(message string) string {
	for _, r := range warningRules {
		if r.re.MatchString(message) {
			return r.Code
		}
	}
	return CodeUnclassifiedWarning
}
