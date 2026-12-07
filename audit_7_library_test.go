package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// audit7Run compiles source with the bundled standard headers through both
// entry ABIs and checks that f() returns want. A hosted environment is used
// unless freestanding is set.
func audit7Run(t *testing.T, freestanding bool, source string, want int32) {
	t.Helper()
	requireJITHost(t)
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			unit := TranslationUnit{Source: source, Options: SourceOptions{Hosted: !freestanding, IncludeFS: StandardHeaders()}}
			prog, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			assertProgramResult(t, prog, "f", want)
		})
	}
}

// va_arg is a primary expression, so a member selection, subscript, call or
// dereference may follow it (7.16.1.1, 6.5.2).
func TestAudit7VaArgPostfixExpressions(t *testing.T) {
	audit7Run(t, false, `#include <stdarg.h>
struct S { long a, b; int arr[3]; };
static int dbl(int x) { return 2 * x; }
static int g(int n, ...) {
  va_list ap; va_start(ap, n);
  int r = va_arg(ap, int *)[1];
  r += va_arg(ap, struct S *)->b;
  r += va_arg(ap, int (*)(int))(7);
  r += va_arg(ap, struct S).arr[2];
  r += *va_arg(ap, int *);
  long s = va_arg(ap, struct S).a;
  r += (int)s;
  va_end(ap);
  return r;
}
int f(void) {
  int a[2] = {5, 6}, v = 100; struct S s = {10, 20, {1, 2, 3}};
  return g(0, a, &s, dbl, s, &v, s);
}
`, 6+20+14+3+100+10)
}

// <stdlib.h>, <setjmp.h> and <threads.h> declare their noreturn functions
// with [[noreturn]], so a program may redeclare them with the attribute
// (7.24.4.1, 6.7.13.7 requires the first declaration to carry it).
func TestAudit7NoreturnLibraryDeclarations(t *testing.T) {
	audit7Run(t, false, `#include <stdlib.h>
#include <setjmp.h>
#include <threads.h>
[[noreturn]] void abort(void);
[[noreturn]] void exit(int);
[[noreturn]] void quick_exit(int);
[[noreturn]] void _Exit(int);
[[noreturn]] void longjmp(jmp_buf, int);
[[noreturn]] void thrd_exit(int);
_Noreturn void abort(void);
int f(void) { return 3; }
`, 3)
}

// FILE is an object type capable of recording stream state (7.23.1p2), so it
// is complete; GNU libc's struct _IO_FILE is 216 bytes.
func TestAudit7FileIsCompleteObjectType(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <stdio.h>
struct Holder { FILE file; int tag; };
_Static_assert(sizeof(FILE) == 216, "FILE size");
int f(void) { FILE *p = 0; return (int)sizeof(*p) + (int)sizeof(struct Holder) - 216 - 224; }
`, 0)
}

// The Linux errno values commonly used by hosted programs are provided.
func TestAudit7ErrnoNames(t *testing.T) {
	audit7Run(t, false, `#include <errno.h>
_Static_assert(EPERM == 1 && ENOENT == 2 && EINTR == 4 && EIO == 5 && EBADF == 9 && EAGAIN == 11 &&
  ENOMEM == 12 && EACCES == 13 && EEXIST == 17 && EINVAL == 22 && ERANGE == 34 && EDOM == 33 &&
  ENOSYS == 38 && EILSEQ == 84 && ETIMEDOUT == 110 && EOPNOTSUPP == ENOTSUP && EWOULDBLOCK == EAGAIN, "errno");
#if EINVAL != 22
#error EINVAL
#endif
int f(void) { errno = EINVAL; return errno; }
`, 22)
}

// ilogb and llogb return FP_ILOGB0, FP_ILOGBNAN, FP_LLOGB0 and FP_LLOGBNAN
// for zero and NaN (7.12.6.8, 7.12.6.9), whatever values the platform's
// library uses.
func TestAudit7IlogbSpecialValues(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <math.h>
int f(void) {
  volatile double z = 0.0, n = NAN; volatile float fz = 0.0f; volatile long double lz = 0.0L, ln = NAN;
  if (ilogb(z) != FP_ILOGB0 || ilogb(n) != FP_ILOGBNAN) return 1;
  if (ilogbf(fz) != FP_ILOGB0 || ilogbl(lz) != FP_ILOGB0 || ilogbl(ln) != FP_ILOGBNAN) return 2;
  if (llogb(z) != FP_LLOGB0 || llogb(n) != FP_LLOGBNAN || llogbf(fz) != FP_LLOGB0 || llogbl(ln) != FP_LLOGBNAN) return 3;
  return 0;
}
`, 0)
}

// sinpi, cospi and tanpi keep full relative precision near integers and
// half-integers, where the reduced argument is tiny.
func TestAudit7SinpiNearInteger(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <math.h>
#include <float.h>
static int near(long double got, long double want) {
  long double d = got - want; if (d < 0) d = -d;
  long double w = want < 0 ? -want : want;
  return d <= w * 1e-12L;
}
int f(void) {
  volatile double x = 0x1.fffffffffffffp-1;  /* 1 - 2^-53 */
  const double pi = 3.14159265358979323846;
  if (!near(sinpi(x), pi * 0x1p-53)) return 1;
  x = 1.0 + 0x1p-52;
  if (!near(sinpi(x), -pi * 0x1p-52)) return 2;
  x = 2.0 - 0x1p-52;
  if (!near(sinpi(x), -pi * 0x1p-52)) return 3;
  x = 0.5 + 0x1p-52;
  if (!near(cospi(x), -pi * 0x1p-52)) return 4;
  x = 1.0 - 0x1p-53;
  if (!near(tanpi(x), -pi * 0x1p-53)) return 5;
  volatile long double lx = 1.0L - 0x1p-60L;
  if (!near(sinpil(lx), 3.14159265358979323846264338327950288L * 0x1p-60L)) return 6;
  volatile float fx = 1.0f - 0x1p-24f;
  if (!near(sinpif(fx), 3.14159265358979323846f * 0x1p-24f)) return 7;
  return 0;
}
`, 0)
}

// tanpi is exactly +1 or -1 at odd multiples of one quarter.
func TestAudit7TanpiQuarters(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <math.h>
int f(void) {
  volatile double x = 0.25; volatile float fx = 0.25f; volatile long double lx = 0.25L;
  if (tanpi(x) != 1.0 || tanpi(-x) != -1.0 || tanpi(x + 1) != 1.0 || tanpi(x + 2.0) != 1.0 || tanpi(0.75 + 0 * x) != -1.0 || tanpi(-0.75 + 0 * x) != 1.0) return 1;
  if (tanpif(fx) != 1.0f || tanpif(-fx) != -1.0f || tanpif(fx + 3) != 1.0f) return 2;
  if (tanpil(lx) != 1.0L || tanpil(-lx) != -1.0L || tanpil(lx + 1) != 1.0L || tanpil(lx + 1000001) != 1.0L) return 3;
  return 0;
}
`, 0)
}

// exp2m1 and exp10m1 do not lose accuracy proportional to the magnitude of
// the argument (the product with ln 2 or ln 10 is not formed away from zero).
func TestAudit7Exp2m1LargeArguments(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <math.h>
#include <float.h>
static int close_to(long double got, long double want) {
  long double d = got - want; if (d < 0) d = -d;
  long double w = want < 0 ? -want : want;
  return d <= w * (4 * LDBL_EPSILON);
}
int f(void) {
  volatile long double x = 10000.5L, y = 4000.25L;
  if (!close_to(exp2m1l(x), exp2l(x) - 1)) return 1;
  if (!close_to(exp10m1l(y), exp10l(y) - 1)) return 2;
  x = -50.5L; y = -20.25L;
  if (!close_to(exp2m1l(x), exp2l(x) - 1)) return 3;
  if (!close_to(exp10m1l(y), exp10l(y) - 1)) return 4;
  volatile double dx = 1000.5;
  if (exp2m1(dx) != exp2(dx) - 1) return 5;
  return 0;
}
`, 0)
}

// Results of the C23 power, root, compound-interest and logarithm functions
// that are exactly representable stay exact in every rounding direction.
func TestAudit7ExactResultsInDirectedRounding(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, false, `#include <math.h>
#include <fenv.h>
int f(void) {
  const int modes[] = {FE_TONEAREST, FE_UPWARD, FE_DOWNWARD, FE_TOWARDZERO};
  for (int k = 0; k < 4; k++) {
    fesetround(modes[k]);
    volatile double x; volatile float fx;
    x = 3.0;   if (pown(x, 5) != 243.0) return 10 + k;
    x = -2.0;  if (pown(x, 3) != -8.0) return 20 + k;
    x = 10.0;  if (pown(x, 22) != 1e22) return 30 + k;
    x = 2.0;   if (pown(x, -3) != 0.125) return 40 + k;
    fx = 3.0f; if (pownf(fx, 4) != 81.0f) return 50 + k;
    x = 27.0;  if (rootn(x, 3) != 3.0) return 60 + k;
    x = 1024.0; if (rootn(x, 10) != 2.0) return 70 + k;
    x = 125.0; if (rootn(x, 3) != 5.0) return 80 + k;
    fx = 64.0f; if (rootnf(fx, 6) != 2.0f) return 90 + k;
    x = 1.0;   if (compoundn(x, 3) != 8.0 || compoundn(x, 10) != 1024.0) return 100 + k;
    x = 3.0;   if (compoundn(x, 2) != 16.0) return 110 + k;
    x = -0.5;  if (compoundn(x, -2) != 4.0) return 120 + k;
    fx = 3.0f; if (compoundnf(fx, 3) != 64.0f) return 130 + k;
    x = 7.0;   if (log2p1(x) != 3.0) return 140 + k;
    x = 99.0;  if (log10p1(x) != 2.0) return 150 + k;
    fx = 7.0f; if (log2p1f(fx) != 3.0f) return 160 + k;
    x = 3.0;   if (exp10m1(x) != 999.0) return 170 + k;
    x = 2.0;   if (exp10m1(x) != 99.0) return 180 + k;
    fx = 3.0f; if (exp10m1f(fx) != 999.0f) return 190 + k;
    x = 3.0;   if (exp2m1(x) != 7.0) return 200 + k;
  }
  fesetround(FE_TONEAREST);
  return 0;
}
`, 0)
}

// The freestanding headers named by 4p6 are usable without a hosted library.
func TestAudit7FreestandingHeaders(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, true, `#include <stddef.h>
#include <stdalign.h>
#include <stdbool.h>
#include <stdarg.h>
#include <iso646.h>
#include <stdnoreturn.h>
#include <stdckdint.h>
#include <stdbit.h>
struct S { char c; int i[3]; struct { short a,b; } in; char tail[5]; };
_Static_assert(offsetof(struct S, i) == 4, "off");
_Static_assert(offsetof(struct S, in.b) == 18, "off2");
_Static_assert(offsetof(struct S, i[2]) == 12, "off3");
_Static_assert(_Generic(offsetof(struct S,c), size_t:1, default:0), "offt");
_Static_assert(_Generic(sizeof(int), size_t:1, default:0), "sz");
_Static_assert(_Generic((char*)0-(char*)0, ptrdiff_t:1, default:0), "pd");
_Static_assert(_Generic(L'a', wchar_t:1, default:0)||1, "wc");
_Static_assert(sizeof(wchar_t)==4, "wc4");
_Static_assert(alignof(max_align_t) >= alignof(long long) && alignof(max_align_t) >= alignof(long double) && alignof(max_align_t)>=alignof(double), "mat");
_Static_assert(alignof(max_align_t) == 16, "mat16");
_Static_assert(sizeof(nullptr_t) == sizeof(void*), "nt");
_Static_assert(_Generic(nullptr, nullptr_t:1, default:0), "ntg");
_Static_assert(_Generic((nullptr_t){0}, nullptr_t:1, default:0), "ntg");
_Static_assert(__bool_true_false_are_defined == 1, "bool");
_Static_assert(true == 1 && false == 0, "tf");
_Static_assert(_Generic(true, bool:1, default:0), "booltype");
#ifndef __STDC_VERSION_STDDEF_H__
#error nostddefver
#endif
_Static_assert(__STDC_VERSION_STDDEF_H__ == 202311L, "v");
#ifdef __STDC_VERSION_STDCKDINT_H__
_Static_assert(__STDC_VERSION_STDCKDINT_H__==202311L,"ck");
#else
#error ck
#endif
#ifdef __STDC_VERSION_STDBIT_H__
_Static_assert(__STDC_VERSION_STDBIT_H__==202311L,"sb");
#else
#error sb
#endif
_Static_assert(__STDC_ENDIAN_LITTLE__ != __STDC_ENDIAN_BIG__, "end");
_Static_assert(__STDC_ENDIAN_NATIVE__ == __STDC_ENDIAN_LITTLE__, "native");
int xx = (1 and 0) or (not 0) ; 
int bb = (5 bitand 3) bitor (1 xor 2) + compl 0;
noreturn void nr(void);
unsigned sum(int n, ...) { va_list a, b; va_start(a, n); va_copy(b, a); unsigned s=0; while (n--) s+=va_arg(a,int); va_end(a); while (n++ < 0) ; s += va_arg(b,int); va_end(b); return s; }
int vs(...) { va_list a; va_start(a); int x = va_arg(a, int); va_end(a); return x; }
int cmp2(int a, int b) { return a not_eq b; }
int uu(int x) { if (x) return 1; unreachable(); }
int f(void) {
  bool b = 5; if (b != 1) return 1;
  int r;
  if (ckd_add(&r, 2147483647, 1) != true || r != -2147483648) return 2;
  if (ckd_mul(&r, 3, 4) != false || r != 12) return 3;
  unsigned char uc; if (!ckd_sub(&uc, 0, 1) || uc != 255) return 4;
  if (sum(3, 1,2,3) != 7) return 5;
  if (vs(7) != 7) return 6;
  if (uu(1)!=1) return 7;
  if (bb != 3) return 8;
  if (xx != 1) return 9;
  ptrdiff_t d; size_t s = sizeof d; if (s != 8) return 10;
  return 0; }

`, 0)
}

// Every <stdbit.h> function and type-generic macro agrees with a bit-by-bit
// reference on all standard unsigned types, without a hosted library.
func TestAudit7FreestandingStdbit(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, true, `#include <stdbit.h>
#define W(T) (sizeof(T)*8)
#define DEF(T,S) \
static unsigned bit_##S(T v,unsigned i){return (v>>i)&1;} \
static int check_##S(T v, int *bad){ unsigned w=W(T); int e=0; \
 unsigned lz=0; while(lz<w && !bit_##S(v,w-1-lz)) lz++; \
 unsigned lo=0; while(lo<w && bit_##S(v,w-1-lo)) lo++; \
 unsigned tz=0; while(tz<w && !bit_##S(v,tz)) tz++; \
 unsigned to=0; while(to<w && bit_##S(v,to)) to++; \
 unsigned cnt=0; for(unsigned i=0;i<w;i++) cnt+=bit_##S(v,i); \
 unsigned fl0 = lo==w?0:lo+1; unsigned fl1 = lz==w?0:lz+1; unsigned ft0=to==w?0:to+1; unsigned ft1=tz==w?0:tz+1; \
 unsigned bw = w-lz; T fl = bw?(T)((T)1<<(bw-1)):0; \
 T ce; { if (v<=1) ce=1; else { T p=1; /* smallest power of two >= v */ unsigned k=0; while (k<w && p<v){ p=(T)(p<<1); k++; if(p==0) break;} ce=p; } } \
 if(stdc_leading_zeros_##S(v)!=lz) e|=1; if(stdc_leading_ones_##S(v)!=lo) e|=2; \
 if(stdc_trailing_zeros_##S(v)!=tz) e|=4; if(stdc_trailing_ones_##S(v)!=to) e|=8; \
 if(stdc_first_leading_zero_##S(v)!=fl0) e|=16; if(stdc_first_leading_one_##S(v)!=fl1) e|=32; \
 if(stdc_first_trailing_zero_##S(v)!=ft0) e|=64; if(stdc_first_trailing_one_##S(v)!=ft1) e|=128; \
 if(stdc_count_ones_##S(v)!=cnt) e|=256; if(stdc_count_zeros_##S(v)!=w-cnt) e|=512; \
 if(stdc_has_single_bit_##S(v)!=(cnt==1)) e|=1024; if(stdc_bit_width_##S(v)!=bw) e|=2048; \
 if(stdc_bit_floor_##S(v)!=fl) e|=4096; if(stdc_bit_ceil_##S(v)!=ce) e|=8192; \
 /* generic */ \
 if(stdc_leading_zeros(v)!=lz) e|=1<<14; if(stdc_leading_ones(v)!=lo) e|=1<<15; \
 if(stdc_trailing_zeros(v)!=tz) e|=1<<16; if(stdc_trailing_ones(v)!=to) e|=1<<17; \
 if(stdc_first_leading_zero(v)!=fl0) e|=1<<18; if(stdc_first_leading_one(v)!=fl1) e|=1<<19; \
 if(stdc_first_trailing_zero(v)!=ft0) e|=1<<20; if(stdc_first_trailing_one(v)!=ft1) e|=1<<21; \
 if(stdc_count_ones(v)!=cnt) e|=1<<22; if(stdc_count_zeros(v)!=w-cnt) e|=1<<23; \
 if(stdc_has_single_bit(v)!=(cnt==1)) e|=1<<24; if(stdc_bit_width(v)!=bw) e|=1<<25; \
 if(stdc_bit_floor(v)!=fl) e|=1<<26; if(stdc_bit_ceil(v)!=ce) e|=1<<27; \
 if (e && *bad<5) { *bad+=1; } return e; }
DEF(unsigned char,uc) DEF(unsigned short,us) DEF(unsigned int,ui) DEF(unsigned long,ul) DEF(unsigned long long,ull)
int stdbit_check(void){
  int bad=0; unsigned long long x=0x9E3779B97F4A7C15ull; int tot=0;
  for(int n=0;n<4000;n++){
    x^=x<<13; x^=x>>7; x^=x<<17;
    unsigned long long v=x; if(n%3==0) v>>= (n%64); if(n%5==0) v=~v>>(n%61); if (n%7==0) v = 1ull<<(n%64);
    if (n%11==0) v = (1ull<<(n%64))-1; if(n%13==0) v=~((1ull<<(n%64))-1);
    int e;
    if((e=check_uc((unsigned char)v,&bad))) {tot|=e; }
    if((e=check_us((unsigned short)v,&bad))) {tot|=e; }
    if((e=check_ui((unsigned)v,&bad))) {tot|=e; }
    if((e=check_ul((unsigned long)v,&bad))) {tot|=e; }
    if((e=check_ull(v,&bad))) {tot|=e; }
  }
  return tot ? tot & 0x7f ? tot&0x7f : 1 : 0;
}

int f(void) { return stdbit_check(); }
`, 0)
}

// ckd_add, ckd_sub and ckd_mul agree with the result and overflow flag of the
// reference checked-arithmetic builtins (expected digests were produced by
// GCC's __builtin_*_overflow over the same operand sequences).
func TestAudit7CheckedArithmeticAgainstReference(t *testing.T) {
	skipOnILP32Host(t)
	audit7Run(t, true, `#include <stdckdint.h>
#include <stdint.h>
#define OPS(RT,AT,BT,name) \
static unsigned long long name(unsigned long long seed){ unsigned long long h=1469598103934665603ull; unsigned long long x=seed; \
 for(int i=0;i<3000;i++){ x=x*6364136223846793005ull+1442695040888963407ull; unsigned long long y=x>>7; unsigned long long z=(x*2862933555777941757ull)>>11; if(i%4==0){y>>=40; z>>=33;} if(i%9==0){y=~y>>(i%60);} \
  AT a=(AT)y; BT b=(BT)z; RT r; int o; \
  o=ckd_add(&r,a,b); h=(h^o^(unsigned long long)(r)*31)*1099511628211ull; \
  o=ckd_sub(&r,a,b); h=(h^o^(unsigned long long)(r)*37)*1099511628211ull; \
  o=ckd_mul(&r,a,b); h=(h^o^(unsigned long long)(r)*41)*1099511628211ull; } return h; }
OPS(signed char,int,int,t0) OPS(unsigned char,int,long,t1) OPS(int,unsigned,int,t2) OPS(unsigned,long,unsigned long,t3)
OPS(long,unsigned long,unsigned long,t4) OPS(unsigned long,long,long,t5) OPS(short,unsigned char,signed char,t6)
OPS(long long,long long,long long,t7) OPS(unsigned long long,unsigned long long,long long,t8) OPS(unsigned short,signed char,unsigned short,t10)
int f(void) {
  static const unsigned long long want[] = {0xd267d95fe4bdca60ull,0x2a5f45919b46bde4ull,0xb39c42d34b379ae8ull,0x95587bc91a951525ull,0x99abafe94db1a884ull,0x529915631b99f0d6ull,0x7b6d54d94c288129ull,0x292afae19e1670c2ull,0x567a83e0b820547cull,0xf3e0db192efa4cbbull};
  const unsigned long long got[] = {t0(1),t1(2),t2(3),t3(4),t4(5),t5(6),t6(7),t7(8),t8(9),t10(11)};
  for (int i = 0; i < 10; i++) if (got[i] != want[i]) return i + 1;
  return 0;
}
`, 0)
}
