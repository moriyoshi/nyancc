package nyancc

import "testing"

// Found by the expression fuzzer (seed 30121, function f1) and reduced; it is
// locally minimal (deleting any statement makes the function correct). On
// arm64 f_ch, which is never written, came back as 20: when a call moved a
// live value out of a clobbered register, baselineEngine.call returned the
// register to the free set even if it was pinned to a Var (here x10, holding
// f_ch), so the constant 20 in `20ull ^ 48` was materialized into it. Fixed
// in nyanjit compile/baseline_lower.go (call).
func TestAuditFuzzPinnedRegisterReusedAsScratch(t *testing.T) {
	auditRun(t, `enum E1 : unsigned char { EA = 1, EB = 7, EC = 200 };
enum E2 { ED = -3, EE = 1000, EF };
static unsigned long long fz_hd(double d) { if (d == 0) d = 0; union { double d; unsigned long long u; } x; x.d = d; return x.u; }
static short cv_short(short x) { return x; }
int f(void) {
  unsigned char f_v0 = 1;
  signed char f_v1 = 1;
  long f_v3 = 1;
  unsigned f_v4 = 75u;
  long long f_v5 = 501917749702070430ll;
  long f_v6 = 1;
  unsigned short f_v7 = 1;
  unsigned short f_v9 = 1;
  enum E1 f_e1 = 11;
  enum E2 f_e2 = (enum E2)(-2-1);
  char f_ch = 1;
  unsigned long long h = 14695981039346656037ull;
  h = h * 1099511628211ull + (unsigned long long)(f_v9 /= (((unsigned long long)1) | (cv_short(ED) & 1)));
  h = h * 1099511628211ull + (unsigned long long)((++f_v1) - (((long)(f_v7 >> (f_v0 & 57))) + ((EC & f_v5) + (20ull ^ 48))));
  h = h * 1099511628211ull + fz_hd((f_v4 / ((((f_ch + 7.875f) >= ((long)f_v0)) || 1) + (0 / ((f_v9 < (8ull & f_v3)) - 1)))));
  for (int it2 = 0; it2 < 1; it2++) {
    h = h * 1099511628211ull + (unsigned long long)(((f_e1 / 1) <= 1) || (f_v0 && ((long long)(f_ch ? f_v4 : 3.625))));
  }
  h = h * 1099511628211ull + (unsigned long long)f_v5;
  h = h * 1099511628211ull + (unsigned long long)f_v6;
  h = h * 1099511628211ull + (unsigned long long)f_e2;
  return f_ch; }
`, 1)
}
