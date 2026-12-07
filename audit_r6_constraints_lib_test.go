package nyancc

// Constraint matrix data, part 5: clause 7 requirements that a translator can
// diagnose (macros with typed arguments; clause 7 has no Constraints
// subclauses of its own). Clause numbers follow N3220.

var constraintRowsLib = []constraintRow{
	{"7.2", 2, "assert: the expression has scalar type and there is exactly one argument", []probe{
		{src: "#include <assert.h>\nstruct S { int a; };\n" + fn("struct S s = {1}; assert(s); return 1;")},
		{src: "#include <assert.h>\n" + fn("assert(); return 1;")},
		{src: "#include <assert.h>\nunion U { int a; };\n" + fn("union U u = {1}; assert(u); return 1;")},
		{src: "#include <assert.h>\n" + fn("assert((void)0); return 1;")},
	}, []probe{
		{src: "#include <assert.h>\n" + fn("int a = 1; assert(a); assert(1.5); assert(&a); assert(1 == 1); return 1;")},
		{src: "#define NDEBUG\n#include <assert.h>\nstruct S { int a; };\n" + fn("assert(0); assert(); return 1;")},
	}},
	{"7.16.1", 1, "va_start in a variadic function; va_arg names an object type", []probe{
		{src: "#include <stdarg.h>\nint g(int a) { va_list ap; va_start(ap, a); return 1; }\n" + one},
		{src: "#include <stdarg.h>\nint g(int a, ...) { va_list ap; va_start(ap, a); return va_arg(ap, void); }\n" + one},
		{src: "#include <stdarg.h>\nint g(int a, ...) { va_list ap; va_start(ap, a); return va_arg(ap, int(void)); }\n" + one},
		{src: "#include <stdarg.h>\nint g(int a, ...) { va_list ap; va_start(ap, a); return va_arg(ap, int[2]); }\n" + one},
		{src: "#include <stdarg.h>\nint g(int a, ...) { va_list ap; va_start(ap, a); return va_arg(ap); }\n" + one},
		{src: "#include <stdarg.h>\nstruct S;\nint g(int a, ...) { va_list ap; va_start(ap, a); return va_arg(ap, struct S) != 0; }\n" + one},
		{src: "#include <stdarg.h>\nint g(int a, ...) { va_list ap; va_end(ap, 1); return 1; }\n" + one},
		{src: "#include <stdarg.h>\nint g(void) { va_list ap; va_start(ap); return 1; }\n" + one},
	}, []probe{
		{src: "#include <stdarg.h>\nint g(int a, ...) { va_list ap, bp; va_start(ap, a); va_copy(bp, ap); int r = va_arg(bp, int) + va_arg(ap, int); va_end(bp); va_end(ap); return r; }\nint h(...) { va_list ap; va_start(ap); int r = va_arg(ap, int); va_end(ap); return r; }\n" + fn("return g(0, 1) == 2 && h(5) == 5;")},
		{src: "#include <stdarg.h>\nstruct S { int a, b; };\nint g(int a, ...) { va_list ap; va_start(ap, a); struct S s = va_arg(ap, struct S); double d = va_arg(ap, double); const char *p = va_arg(ap, const char *); va_end(ap); return s.b + (int)d + (p[0] == 'x'); }\n" + fn("return g(0, (struct S){1, 2}, 3.0, \"x\") == 6;")},
	}},
	{"7.17", 1, "atomic generic functions need a pointer to an atomic object (and a suitable operand type)", []probe{
		{src: "#include <stdatomic.h>\n" + fn("int x = 0; return atomic_load(&x);")},
		{src: "#include <stdatomic.h>\n" + fn("_Atomic int x = 0; atomic_store(x, 1); return 1;")},
		{src: "#include <stdatomic.h>\n" + fn("_Atomic double x = 0; return atomic_fetch_or(&x, 1);")},
		{src: "#include <stdatomic.h>\n" + fn("int x = 0; atomic_store(&x, 1); return 1;")},
		{src: "#include <stdatomic.h>\n" + fn("int x = 0; return atomic_exchange(&x, 1);")},
		{src: "#include <stdatomic.h>\n" + fn("int x = 0, e = 0; return atomic_compare_exchange_strong(&x, &e, 1);")},
		{src: "#include <stdatomic.h>\n" + fn("_Atomic int x = 0; return atomic_load();")},
		{src: "#include <stdatomic.h>\n" + fn("_Atomic int x = 0; return atomic_fetch_add(&x);")},
		{src: "#include <stdatomic.h>\n" + fn("_Atomic(int *) p = 0; return atomic_fetch_or(&p, 1) == 0;")},
	}, []probe{
		{src: "#include <stdatomic.h>\n" + fn("_Atomic int x = 0; atomic_store(&x, 3); return atomic_load(&x) == 3 && atomic_fetch_add(&x, 1) == 3 && atomic_exchange(&x, 9) == 4 && x == 9;")},
		{src: "#include <stdatomic.h>\n" + fn("_Atomic(int *) p = 0; int a[2]; atomic_store(&p, a); return atomic_fetch_add(&p, 1) == a && atomic_load(&p) == a + 1;")},
		{src: "#include <stdatomic.h>\n" + fn("atomic_flag fl = ATOMIC_FLAG_INIT; int r = atomic_flag_test_and_set(&fl); atomic_flag_clear(&fl); return r == 0 && atomic_flag_test_and_set(&fl) == 0;")},
		{src: "#include <stdatomic.h>\n" + fn("_Atomic double d = 1.5; return atomic_load(&d) == 1.5 && atomic_exchange(&d, 2.5) == 1.5;")},
	}},
	{"7.18", 1, "stdbit type-generic functions take unsigned integer types other than bool", []probe{
		{src: "#include <stdbit.h>\n" + fn("return stdc_leading_zeros(1);")},
		{src: "#include <stdbit.h>\n" + fn("return stdc_leading_zeros(true);")},
		{src: "#include <stdbit.h>\n" + fn("return stdc_leading_zeros(1.0);")},
		{src: "#include <stdbit.h>\n" + fn("return stdc_count_ones((char)1);")},
		{src: "#include <stdbit.h>\n" + fn("return stdc_bit_width(-1);")},
		{src: "#include <stdbit.h>\n" + fn("int *p = 0; return stdc_first_leading_one(p);")},
		{src: "#include <stdbit.h>\n" + fn("return stdc_has_single_bit(2);")},
		{src: "#include <stdbit.h>\n" + fn("return stdc_leading_zeros(1u, 2);")},
	}, []probe{
		{src: "#include <stdbit.h>\n" + fn("return stdc_leading_zeros(1u) == 31 && stdc_leading_zeros((unsigned char)1) == 7 && stdc_count_ones(7ull) == 3 && stdc_has_single_bit(8u) && stdc_bit_width(5u) == 3 && stdc_first_trailing_one(8u) == 4;")},
		{src: "#include <stdbit.h>\n" + fn("return stdc_leading_zeros((unsigned short)1) == 15 && stdc_trailing_zeros(8ul) == 3 && stdc_bit_floor(10u) == 8 && stdc_bit_ceil(5u) == 8;")},
	}},
	{"7.20", 3, "ckd_add/ckd_sub/ckd_mul operands and result are standard integer types other than char and bool", []probe{
		{src: "#include <stdckdint.h>\n" + fn("bool r; return ckd_add(&r, 1, 2);")},
		{src: "#include <stdckdint.h>\n" + fn("char r; return ckd_add(&r, 1, 2);")},
		{src: "#include <stdckdint.h>\n" + fn("float r; return ckd_add(&r, 1, 2);")},
		{src: "#include <stdckdint.h>\n" + fn("int r; return ckd_add(&r, 1.5, 2);")},
		{src: "#include <stdckdint.h>\n" + fn("int r; return ckd_add(&r, true, 2);")},
		{src: "#include <stdckdint.h>\n" + fn("int r; return ckd_add(&r, (char)1, 2);")},
		{src: "#include <stdckdint.h>\n" + fn("_BitInt(8) r; return ckd_add(&r, 1, 2);")},
		{src: "#include <stdckdint.h>\nenum E { A };\n" + fn("enum E r; return ckd_add(&r, 1, 2);")},
		{src: "#include <stdckdint.h>\n" + fn("int r; return ckd_add(r, 1, 2);")},
		{src: "#include <stdckdint.h>\n" + fn("const int r = 0; return ckd_add(&r, 1, 2);")},
		{src: "#include <stdckdint.h>\n" + fn("int r; return ckd_add(&r, 1);")},
		{src: "#include <stdckdint.h>\n" + fn("int r; int *p = 0; return ckd_mul(&r, p, 2);")},
		{src: "#include <stdckdint.h>\n" + fn("int r; return ckd_sub(&r, 1, (unsigned _BitInt(8))2);")},
	}, []probe{
		{src: "#include <stdckdint.h>\nenum E { A };\n" + fn("int r; return !ckd_add(&r, A, 1);")},
		{src: "#include <stdckdint.h>\n" + fn("int r; long l; unsigned u; unsigned char uc = 3; return !ckd_add(&r, 1, 2) && r == 3 && !ckd_mul(&l, 2, 3) && ckd_sub(&u, 1u, 2u) && u == 4294967295u && !ckd_add(&l, uc, 1u);")},
		{src: "#include <stdckdint.h>\n" + fn("int r; long l; unsigned u; return !ckd_add(&r, 1, 2) && r == 3 && !ckd_mul(&l, 2, 3) && ckd_sub(&u, 1u, 2u) && u == 4294967295u && ckd_add(&r, 2147483647, 1) && r == -2147483647 - 1;")},
		{src: "#include <stdckdint.h>\n" + fn("signed char sc; unsigned char uc; unsigned long long ull; return !ckd_add(&sc, 1, 2) && ckd_add(&sc, 100, 100) && ckd_mul(&uc, 16, 16) && !ckd_add(&ull, 1ull, 2ull);")},
	}},
	{"7.21.2", 3, "offsetof: the member designator names a non-bit-field subobject of the type", []probe{
		{src: "#include <stddef.h>\nstruct S { int a : 3; int b; };\n" + fn("return offsetof(struct S, a);")},
		{src: "#include <stddef.h>\nstruct S { int a; int b; };\n" + fn("return offsetof(struct S, c);")},
		{src: "#include <stddef.h>\nstruct S { int a; };\n" + fn("return offsetof(struct S, a.x);")},
		{src: "#include <stddef.h>\nstruct S;\n" + fn("return offsetof(struct S, a);")},
		{src: "#include <stddef.h>\nstruct S { int a; };\n" + fn("return offsetof(int, a);")},
		{src: "#include <stddef.h>\nstruct S { int a; };\n" + fn("return offsetof(struct S);")},
		{src: "#include <stddef.h>\nstruct S { int a[2]; };\n" + fn("return offsetof(struct S, a[2.0]);")},
		{src: "#include <stddef.h>\nstruct S { int a[2]; };\n" + fn("int n = 1; return offsetof(struct S, a[n]);")},
		{src: "#include <stddef.h>\nstruct S { int a; };\n" + fn("return offsetof(struct S, *a);")},
		{src: "#include <stddef.h>\nstruct S { int *p; };\n" + fn("return offsetof(struct S, p->x);")},
	}, []probe{
		{src: "#include <stddef.h>\nstruct T { int x, y; };\nstruct S { int a[2]; struct T t; int b : 3; int c; union { int u; char v; }; };\n" + fn("return offsetof(struct S, t.y) == 12 && offsetof(struct S, a[1]) == 4 && offsetof(struct S, c) == 20 && offsetof(struct S, v) == 24;")},
		{src: "#include <stddef.h>\nstruct T { int x, y; };\nstruct S { int a[2]; struct T t; int c; union { int u; char v; }; };\n" + fn("return offsetof(struct S, t.y) == 12 && offsetof(struct S, a[1]) == 4 && offsetof(struct S, c) == 16 && offsetof(struct S, v) == 20 && offsetof(struct S, u) == 20;")},
		{src: "#include <stddef.h>\nstruct S { char c; double d; };\nstatic_assert(offsetof(struct S, d) == 8);\nint arr[offsetof(struct S, d)];\n" + fn("return sizeof arr == 32;")},
	}},
	{"7.12.17", 1, "comparison macros take real floating arguments", []probe{
		{src: "#include <math.h>\n" + fn("double _Complex z = 1; return (isless(z, 1.0), 1);"), dev: "accepted: isless and friends are ordinary functions with double parameters, so a complex argument converts to double; the standard asks for real-floating arguments (the same holds for an integer argument, which gcc also accepts)"},
		{src: "#include <math.h>\nstruct S { int a; };\n" + fn("struct S s = {1}; return isless(s, 1.0);")},
		{src: "#include <math.h>\n" + fn("int *p = 0; return isless(p, 1.0);")},
	}, []probe{
		{src: "#include <math.h>\n" + fn("return isless(1.0, 2.0) && isless(1.0f, 2.0) && !isless(2.0L, 1) && isgreater(2, 1.0) && isunordered(0.0 / 0.0 * 1, 1.0);")},
	}},
	{"7.22.4", 2, "INTn_C macros take an unsuffixed integer constant", []probe{
		{src: "#include <stdint.h>\n" + fn("return INT32_C(5u) == 5 && INT32_C(0x5L) == 5 && (INT32_C(1.5) == 1.5 || 1);"), dev: "accepted: INTn_C expand to their argument (with a suffix for wide types) without checking it, as glibc does; a suffixed or floating argument is not diagnosed"},
		{src: "#include <stdint.h>\n" + fn("return INT32_C();")},
	}, []probe{
		{src: "#include <stdint.h>\n" + fn("return INT32_C(5) + UINT64_C(3) + INTMAX_C(2) + INT8_C(0x1) + UINT16_C(010) == 5 + 3 + 2 + 1 + 8 && sizeof(INT64_C(1)) == 8 && sizeof(UINT64_C(1)) == 8;")},
	}},
}
