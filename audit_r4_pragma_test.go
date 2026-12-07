package nyancc

import (
	"testing"
)

// pack applies at the struct or union keyword; sizes and offsets match gcc.
func TestAuditR4PragmaPack(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <stddef.h>
#pragma pack(push, 1)
struct A { char c; int i; double d; short s; };
union UA { char c; int i; double d; };
#pragma pack(pop)
struct N { char c; int i; double d; };
#pragma pack(2)
struct B { char c; int i; double d; char e; };
#pragma pack()
#pragma pack(push, x, 1)
#pragma pack(push, y, 8)
struct E { char c; long l; };
#pragma pack(pop, x)
struct F { char c; long l; };
#pragma pack(1)
struct H { char c; _Alignas(8) int i; struct N n; unsigned f:3; unsigned g:30; char z; };
#pragma pack(push)
#pragma pack(4)
struct I { char c; long l; };
#pragma pack(pop)
struct J { char c; long l; };
#pragma pack(pop)
struct K { char c; long l; };
static int ok(void) {
    return sizeof(struct A) == 15 && _Alignof(struct A) == 1 && offsetof(struct A, d) == 5 &&
        sizeof(union UA) == 8 && _Alignof(union UA) == 1 &&
        sizeof(struct N) == 16 && _Alignof(struct N) == 8 &&
        sizeof(struct B) == 16 && offsetof(struct B, e) == 14 && _Alignof(struct B) == 2 &&
        sizeof(struct E) == 16 && sizeof(struct F) == 16 &&
        sizeof(struct H) == 27 && offsetof(struct H, i) == 1 && offsetof(struct H, z) == 26 &&
        sizeof(struct I) == 12 && _Alignof(struct I) == 4 && sizeof(struct J) == 9 && sizeof(struct K) == 9;
}
int f(void) {
    struct A a = {1, 2, 3.5, 4};
    int *pi = &a.i;
    (*pi)++; a.d *= 2; a.s += 1;
    return ok() && a.i == 3 && a.d == 7.0 && a.s == 5 && a.c == 1 ? 1 : 0;
}
`, 1)
}
