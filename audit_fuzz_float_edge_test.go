package nyancc

import "testing"

// Found by the expression fuzzer. nyanjit's baseline engine hoisted a taken
// edge's moves before a branch whose deferred floating-point compare had
// not yet been emitted; the move into d0 overwrote the compare's operand
// (the negated quotient), so `(-(6.375f / v1)) ? 10 : e1` took the wrong arm.
func TestAuditFuzzFloatCompareEdgeMoves(t *testing.T) {
	auditRun(t, `void sink(double a, unsigned b, long long c) { }
int f(void) {
  unsigned v1 = 4294967295u;
  double v5 = 17.625;
  long long v10 = 0;
  unsigned char e1 = 7;
  unsigned long long h = 0;
  h = (unsigned char)v5;
  v10 = (1 || (v5 + v1));
  sink(v5, v1, v10);
  v5 *= ((-(6.375f / v1)) ? 10 : e1);
  return (int)v5;
}
`, 176)
}
