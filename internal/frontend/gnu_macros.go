package frontend

import "strconv"

// gnuBuiltinMacros are the macros of -std=gnu23 that spell GNU built-ins the
// parser need not know: the atomic constants and feature macros, and the
// floating-point classification and comparison built-ins, written as
// statement expressions (so each argument is evaluated once). They are
// defined before the command line macros, so -U removes them.
func gnuBuiltinMacros(target Target) []MacroOption {
	var m []MacroOption
	def := func(text string) { m = append(m, MacroOption{Text: text}) }
	for i, name := range []string{"RELAXED", "CONSUME", "ACQUIRE", "RELEASE", "ACQ_REL", "SEQ_CST"} {
		def("__ATOMIC_" + name + "=" + strconv.Itoa(i))
	}
	for _, name := range []string{"BOOL", "CHAR", "SHORT", "INT", "LONG", "LLONG", "POINTER"} {
		def("__GCC_ATOMIC_" + name + "_LOCK_FREE=2")
	}
	for _, n := range []string{"1", "2", "4", "8"} {
		def("__GCC_HAVE_SYNC_COMPARE_AND_SWAP_" + n + "=1")
	}

	const t = "__nyancc_t"
	decl := "__typeof__(x) " + t + " = (x); "
	abs := "__typeof__(x) __nyancc_a = " + t + " < 0 ? -" + t + " : " + t + "; "
	min := "_Generic(" + t + ", float: 1.17549435e-38F, long double: 3.36210314311209350626e-4932L, default: 2.2250738585072014e-308)"
	longDoubleSign := "(int)(__nyancc_u.u[1] >> 63)"
	if target.LongDouble == LongDoubleX87 {
		longDoubleSign = "(int)((__nyancc_u.u[1] >> 15) & 1)"
	}
	signbit := "({ " + decl + "_Generic(" + t + ", " +
		"float: (int)(((union { float f; unsigned int u; }){ " + t + " }).u >> 31), " +
		"long double: ({ union { long double f; unsigned long u[2]; } __nyancc_u = { " + t + " }; " + longDoubleSign + "; }), " +
		"default: (int)(((union { double f; unsigned long u; }){ " + t + " }).u >> 63)); })"
	def("__builtin_isnan(x)=({ " + decl + t + " != " + t + "; })")
	def("__builtin_isinf(x)=({ " + decl + t + " == __builtin_huge_val() || " + t + " == -__builtin_huge_val(); })")
	def("__builtin_isinf_sign(x)=({ " + decl + t + " == __builtin_huge_val() ? 1 : " + t + " == -__builtin_huge_val() ? -1 : 0; })")
	def("__builtin_isfinite(x)=({ " + decl + t + " - " + t + " == 0; })")
	def("__builtin_isnormal(x)=({ " + decl + abs + "__nyancc_a >= " + min + " && __nyancc_a < __builtin_huge_val(); })")
	def("__builtin_signbit(x)=" + signbit)
	def("__builtin_signbitf(x)=" + signbit)
	def("__builtin_signbitl(x)=" + signbit)
	def("__builtin_fpclassify(n, i, m, s, z, x)=({ " + decl + abs + t + " != " + t + " ? (n) : __nyancc_a == __builtin_huge_val() ? (i) : " +
		t + " == 0 ? (z) : __nyancc_a < " + min + " ? (s) : (m); })")
	def("__builtin_isgreater(x, y)=((x) > (y))")
	def("__builtin_isgreaterequal(x, y)=((x) >= (y))")
	def("__builtin_isless(x, y)=((x) < (y))")
	def("__builtin_islessequal(x, y)=((x) <= (y))")
	def("__builtin_islessgreater(x, y)=({ __typeof__(x) __nyancc_a = (x); __typeof__(y) __nyancc_b = (y); __nyancc_a < __nyancc_b || __nyancc_a > __nyancc_b; })")
	def("__builtin_isunordered(x, y)=({ __typeof__(x) __nyancc_a = (x); __typeof__(y) __nyancc_b = (y); __nyancc_a != __nyancc_a || __nyancc_b != __nyancc_b; })")
	return m
}
