package nyancc

import (
	"runtime"
	"testing"
)

// Found by the round-5 layout fuzzer. gcc ignores the rule that a bit-field
// cannot cross the storage unit of its declared type while #pragma pack is in
// effect (whatever the pack value), and a zero-width bit-field aligns by its
// full type alignment, not the pack limit (AAPCS64 lets it set the record's
// alignment).
func TestAuditFuzzR5PackBitFieldLayout(t *testing.T) {
	skipOnILP32Host(t)
	// the expected images are gcc's on aarch64 and x86-64
	fz5Run(t, `#include <string.h>
#include <stddef.h>
#pragma pack(push, 4)
struct A { char a, b, c; int e : 23; char z; };
struct B { int a; char b; long long e : 40; };
struct C { char a, b, c; short e : 9; };
#pragma pack(pop)
#pragma pack(push, 8)
struct D { int a; char b; long long e : 40; };
struct E { char a, b, c; int e : 23; };
#pragma pack(pop)
#pragma pack(push, 2)
struct F { short a; char b; int e : 23; };
#pragma pack(pop)
struct G { char a, b, c; int e : 23; };
static int where(void *p, unsigned long n, int first) {
  unsigned char *c = p; int lo = -1;
  for (unsigned long i = 0; i < n; i++) if (c[i] == 0xff && lo < 0) lo = (int)i;
  return lo == first;
}
int f(void) {
  int bad = 0;
  { struct A x; memset(&x, 0, sizeof x); x.e = -1; if (!where(&x, sizeof x, 3) || sizeof x != 8 || _Alignof(struct A) != 4) bad |= 1; }
  { struct B x; memset(&x, 0, sizeof x); x.e = -1; if (!where(&x, sizeof x, 5) || sizeof x != 12 || _Alignof(struct B) != 4) bad |= 2; }
  { struct C x; memset(&x, 0, sizeof x); x.e = -1; if (!where(&x, sizeof x, 3) || sizeof x != 6 || _Alignof(struct C) != 2) bad |= 4; }
  { struct D x; memset(&x, 0, sizeof x); x.e = -1; if (!where(&x, sizeof x, 5) || sizeof x != 16 || _Alignof(struct D) != 8) bad |= 8; }
  { struct E x; memset(&x, 0, sizeof x); x.e = -1; if (!where(&x, sizeof x, 3) || sizeof x != 8) bad |= 16; }
  { struct F x; memset(&x, 0, sizeof x); x.e = -1; if (!where(&x, sizeof x, 3) || sizeof x != 6) bad |= 32; }
  { struct G x; memset(&x, 0, sizeof x); x.e = -1; if (!where(&x, sizeof x, 4) || sizeof x != 8) bad |= 64; } // no pack: the field moves to the next unit
  return bad;
}
`, 0)
}

func TestAuditFuzzR5PackZeroWidthBitFieldAlignment(t *testing.T) {
	if runtime.GOARCH != "arm64" {
		t.Skip("an unnamed bit-field does not set the record alignment on SysV AMD64")
	}
	fz5Run(t, `#pragma pack(push, 1)
struct A { char a; unsigned short : 0; };
union U { int m; long : 0; };
struct B { char a; short : 0; char b; };
#pragma pack(pop)
int f(void) {
  int bad = 0;
  if (_Alignof(struct A) != 2) bad |= 1;
  if (_Alignof(union U) != 8) bad |= 2;
  if (sizeof(struct B) != 4 || _Alignof(struct B) != 2) bad |= 4;
  return bad;
}
`, 0)
}
